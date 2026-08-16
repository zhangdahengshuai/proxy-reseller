package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"proxy-reseller/internal/model"
)

type Cache struct {
	RDB   *redis.Client
	Store *model.Store
	loc   atomic.Value
}

func New(addr, password string, store *model.Store) *Cache {
	c := &Cache{RDB: redis.NewClient(&redis.Options{Addr: addr, Password: password}), Store: store}
	c.loc.Store(time.FixedZone("Asia/Shanghai", 8*60*60))
	return c
}
func (c *Cache) SetTimezone(name string) error {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return err
	}
	c.loc.Store(loc)
	return nil
}
func (c *Cache) Ping(ctx context.Context) error { return c.RDB.Ping(ctx).Err() }
func (c *Cache) Close() error                   { return c.RDB.Close() }

const deductLua = `
local data=redis.call('HMGET',KEYS[1],'total','used','status')
if data[1]==false then return {0,0,0,1} end
if data[3]~='active' then return {0,tonumber(data[2]),tonumber(data[1]),3} end
local total=tonumber(data[1]); local used=tonumber(data[2]); local want=tonumber(ARGV[1]); local avail=total-used
if avail<=0 then redis.call('HSET',KEYS[1],'status','exhausted'); return {0,used,total,2} end
local grant=want; if grant>avail then grant=avail end
redis.call('HINCRBY',KEYS[1],'used',grant); local newUsed=used+grant
if newUsed>=total then redis.call('HSET',KEYS[1],'status','exhausted') end
return {grant,newUsed,total,0}`

const refundLua = `
local data=redis.call('HMGET',KEYS[1],'total','used')
if data[1]==false then return -1 end
local total=tonumber(data[1]); local used=tonumber(data[2]); local back=tonumber(ARGV[1])
if back>used then back=used end
redis.call('HINCRBY',KEYS[1],'used',-back); local newUsed=used-back
if newUsed<total then local st=redis.call('HGET',KEYS[1],'status'); if st=='exhausted' then redis.call('HSET',KEYS[1],'status','active') end end
return newUsed`

const syncMetaLua = `
if redis.call('EXISTS',KEYS[1])==0 then
  redis.call('HSET',KEYS[1],'total',ARGV[1],'used',ARGV[2],'status',ARGV[3])
else
  redis.call('HSET',KEYS[1],'total',ARGV[1],'status',ARGV[3])
end
return 1`

type DeductResult struct {
	Granted, Used, Total int64
	Code                 int
}

func quotaKey(id int64) string { return fmt.Sprintf("quota:%d", id) }
func (c *Cache) LoadQuota(ctx context.Context, k *model.APIKey) error {
	lock := fmt.Sprintf("quota:load:%d", k.ID)
	ok, e := c.RDB.SetNX(ctx, lock, "1", 2*time.Second).Result()
	if e != nil {
		return e
	}
	if ok {
		defer c.RDB.Del(ctx, lock)
	}
	if !ok {
		for i := 0; i < 40; i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
			if c.RDB.Exists(ctx, quotaKey(k.ID)).Val() == 1 {
				return nil
			}
		}
		return fmt.Errorf("quota load lock timeout")
	}
	return c.RDB.HSet(ctx, quotaKey(k.ID), "total", k.QuotaTotal, "used", k.QuotaUsed, "status", k.Status).Err()
}
func (c *Cache) LoadAll(ctx context.Context) error {
	keys, e := c.Store.AllKeys(ctx)
	if e != nil {
		return e
	}
	for i := range keys {
		if e := c.SyncQuota(ctx, &keys[i]); e != nil {
			return e
		}
	}
	return nil
}
func (c *Cache) Deduct(ctx context.Context, k *model.APIKey, want int) (DeductResult, error) {
	run := func() (DeductResult, error) {
		v, e := c.RDB.Eval(ctx, deductLua, []string{quotaKey(k.ID)}, want).Result()
		if e != nil {
			return DeductResult{}, e
		}
		a, ok := v.([]interface{})
		if !ok || len(a) != 4 {
			return DeductResult{}, fmt.Errorf("invalid quota result")
		}
		return DeductResult{toInt(a[0]), toInt(a[1]), toInt(a[2]), int(toInt(a[3]))}, nil
	}
	r, e := run()
	if e != nil {
		return r, e
	}
	if r.Code == 1 {
		if e := c.LoadQuota(ctx, k); e != nil {
			return r, e
		}
		return run()
	}
	return r, nil
}
func toInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}
func (c *Cache) Refund(ctx context.Context, keyID int64, n int) (int64, error) {
	v, e := c.RDB.Eval(ctx, refundLua, []string{quotaKey(keyID)}, n).Int64()
	return v, e
}
func (c *Cache) Quota(ctx context.Context, k *model.APIKey) (total, used int64, status string, err error) {
	v, e := c.RDB.HMGet(ctx, quotaKey(k.ID), "total", "used", "status").Result()
	if e != nil {
		err = e
		return
	}
	if len(v) != 3 || v[0] == nil {
		if e = c.LoadQuota(ctx, k); e != nil {
			err = e
			return
		}
		v, e = c.RDB.HMGet(ctx, quotaKey(k.ID), "total", "used", "status").Result()
		if e != nil {
			err = e
			return
		}
	}
	total = toInt(v[0])
	used = toInt(v[1])
	if v[2] != nil {
		status = fmt.Sprint(v[2])
	}
	return
}

// SyncQuota fully overwrites Redis, including used. It is only safe during
// process startup, when SQLite is the recovery source. Runtime updates must use
// SyncMeta so Redis's authoritative used counter is never rolled back.
func (c *Cache) SyncQuota(ctx context.Context, k *model.APIKey) error {
	return c.RDB.HSet(ctx, quotaKey(k.ID), "total", k.QuotaTotal, "used", k.QuotaUsed, "status", k.Status).Err()
}

// SyncMeta updates total/status without touching used when the hash exists.
// A missing hash is initialized from SQLite for cold-load recovery.
func (c *Cache) SyncMeta(ctx context.Context, k *model.APIKey) error {
	return c.RDB.Eval(ctx, syncMetaLua, []string{quotaKey(k.ID)}, k.QuotaTotal, k.QuotaUsed, k.Status).Err()
}
func (c *Cache) Flush(ctx context.Context) error {
	var cursor uint64
	for {
		keys, next, e := c.RDB.Scan(ctx, cursor, "quota:*", 100).Result()
		if e != nil {
			return e
		}
		for _, key := range keys {
			if strings.Contains(key, "load:") {
				continue
			}
			parts := strings.Split(key, ":")
			if len(parts) != 2 {
				continue
			}
			id, e := strconv.ParseInt(parts[1], 10, 64)
			if e != nil {
				continue
			}
			vals, e := c.RDB.HMGet(ctx, key, "total", "used", "status").Result()
			if e != nil || len(vals) != 3 {
				continue
			}
			if e := c.Store.UpdateKeyUsage(ctx, id, toInt(vals[0]), toInt(vals[1]), fmt.Sprint(vals[2])); e != nil {
				return e
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return nil
}
func (c *Cache) MetaGet(ctx context.Context, token string) (*model.APIKey, bool, error) {
	v, e := c.RDB.Get(ctx, "meta:"+token).Result()
	if e == redis.Nil {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, e
	}
	var k model.APIKey
	if e := json.Unmarshal([]byte(v), &k); e != nil {
		_ = c.RDB.Del(ctx, "meta:"+token).Err()
		return nil, false, nil
	}
	return &k, true, nil
}
func (c *Cache) MetaSet(ctx context.Context, token string, k *model.APIKey) error {
	b, e := json.Marshal(k)
	if e != nil {
		return e
	}
	return c.RDB.Set(ctx, "meta:"+token, b, time.Minute).Err()
}
func (c *Cache) MetaDelete(ctx context.Context, token string) error {
	return c.RDB.Del(ctx, "meta:"+token).Err()
}
func (c *Cache) RateLimit(ctx context.Context, id int64, seconds int) (bool, error) {
	if seconds <= 0 {
		return true, nil
	}
	return c.RDB.SetNX(ctx, fmt.Sprintf("rl:%d", id), "1", time.Duration(seconds)*time.Second).Result()
}
func (c *Cache) LoginRateLimit(ctx context.Context, ip string) (bool, error) {
	key := "admin:login:" + ip
	n, e := c.RDB.Incr(ctx, key).Result()
	if e != nil {
		return false, e
	}
	if n == 1 {
		c.RDB.Expire(ctx, key, time.Minute)
	}
	return n <= 5, nil
}
func (c *Cache) IdemGet(ctx context.Context, id int64, reqID string) (string, bool, error) {
	v, e := c.RDB.Get(ctx, fmt.Sprintf("idem:%d:%s", id, reqID)).Result()
	if e == redis.Nil {
		return "", false, nil
	}
	return v, e == nil, e
}
func (c *Cache) IdemSet(ctx context.Context, id int64, reqID, body string, ttl int) error {
	return c.RDB.Set(ctx, fmt.Sprintf("idem:%d:%s", id, reqID), body, time.Duration(ttl)*time.Second).Err()
}
func (c *Cache) DailyIncr(ctx context.Context, id int64, n int) error {
	loc := c.loc.Load().(*time.Location)
	k := "stat:daily:" + time.Now().In(loc).Format("2006-01-02")
	p := c.RDB.Pipeline()
	p.HIncrBy(ctx, k, strconv.FormatInt(id, 10), int64(n))
	p.Expire(ctx, k, 7*24*time.Hour)
	_, e := p.Exec(ctx)
	return e
}
func (c *Cache) UpstreamBalance(ctx context.Context) (int64, bool, error) {
	v, e := c.RDB.Get(ctx, "upstream:balance").Int64()
	if e == redis.Nil {
		return 0, false, nil
	}
	return v, e == nil, e
}
func (c *Cache) SetUpstreamBalance(ctx context.Context, n int64) error {
	return c.RDB.Set(ctx, "upstream:balance", n, 6*time.Minute).Err()
}

func (c *Cache) ConsumeUpstreamBalance(ctx context.Context, n int) error {
	if n <= 0 {
		return nil
	}
	const consumeLua = `
if redis.call('EXISTS',KEYS[1])==0 then return 0 end
local next=tonumber(redis.call('GET',KEYS[1]))-tonumber(ARGV[1])
if next<0 then next=0 end
redis.call('SET',KEYS[1],next,'KEEPTTL')
return next`
	return c.RDB.Eval(ctx, consumeLua, []string{"upstream:balance"}, n).Err()
}
