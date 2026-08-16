package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"proxy-reseller/internal/model"
)

func testCache(t *testing.T, total int64) (*model.Store, *Cache, *model.APIKey) {
	t.Helper()
	store, err := model.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	accountID, err := store.CreateAccount(context.Background(), "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	k := model.APIKey{
		AccountID: accountID, APIKey: "sk_test_cache_key_1234567890123456",
		QuotaTotal: total, Status: "active", MaxPerRequest: 50,
	}
	k.ID, err = store.CreateKey(context.Background(), k)
	if err != nil {
		t.Fatal(err)
	}
	redisServer := miniredis.RunT(t)
	c := New(redisServer.Addr(), "", store)
	t.Cleanup(func() { _ = c.Close() })
	if err := c.LoadAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store, c, &k
}

func TestSyncMetaNeverRollsBackUsed(t *testing.T) {
	ctx := context.Background()
	store, c, k := testCache(t, 100)
	d, err := c.Deduct(ctx, k, 30)
	if err != nil || d.Used != 30 {
		t.Fatalf("deduct=%+v err=%v", d, err)
	}
	if _, _, _, err := store.Recharge(ctx, k.ID, 100, "test"); err != nil {
		t.Fatal(err)
	}
	stale, err := store.KeyByID(ctx, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stale.QuotaUsed != 0 {
		t.Fatalf("test requires stale DB used=0, got %d", stale.QuotaUsed)
	}
	if err := c.SyncMeta(ctx, stale); err != nil {
		t.Fatal(err)
	}
	total, used, status, err := c.Quota(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if total != 200 || used != 30 || status != "active" {
		t.Fatalf("total=%d used=%d status=%s", total, used, status)
	}
}

func TestConcurrentDeductNeverOversells(t *testing.T) {
	ctx := context.Background()
	_, c, k := testCache(t, 100)
	var returned atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := c.Deduct(ctx, k, 10)
			if err != nil {
				t.Errorf("deduct: %v", err)
				return
			}
			returned.Add(d.Granted)
		}()
	}
	wg.Wait()
	total, used, status, err := c.Quota(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if returned.Load() != 100 || total != 100 || used != 100 || status != "exhausted" {
		t.Fatalf("returned=%d total=%d used=%d status=%s", returned.Load(), total, used, status)
	}
}
