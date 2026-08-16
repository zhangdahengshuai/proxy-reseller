package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"proxy-reseller/internal/cache"
	"proxy-reseller/internal/model"
	"proxy-reseller/internal/upstream"
)

func testService(t *testing.T, upstreamHandler http.HandlerFunc, total int64, rate int) (*model.APIKey, *cache.Cache, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	store, err := model.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	accountID, _ := store.CreateAccount(ctx, "test", "", "")
	k := &model.APIKey{
		AccountID: accountID, APIKey: "sk_api_test_1234567890123456789012",
		QuotaTotal: total, Status: "active", MaxPerRequest: 50, RateLimitSec: rate,
	}
	k.ID, err = store.CreateKey(ctx, *k)
	if err != nil {
		t.Fatal(err)
	}
	redisServer := miniredis.RunT(t)
	c := cache.New(redisServer.Addr(), "", store)
	t.Cleanup(func() { _ = c.Close() })
	if err := c.LoadAll(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.SetUpstreamBalance(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	upstreamServer := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstreamServer.Close)
	up := upstream.New(upstreamServer.URL, "secret", 1000, 0)
	app := httptest.NewServer(Router(&Service{Store: store, Cache: c, Upstream: up}))
	t.Cleanup(app.Close)
	return k, c, app
}

func TestUpstreamFailureRefundsEntireGrant(t *testing.T) {
	k, c, app := testService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}, 100, 0)
	resp, err := http.Get(app.URL + "/api/get?key=" + k.APIKey + "&num=10&format=json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 503 || body["code"] != float64(2001) {
		t.Fatalf("status=%d body=%v", resp.StatusCode, body)
	}
	total, used, _, err := c.Quota(context.Background(), k)
	if err != nil || total != 100 || used != 0 {
		t.Fatalf("total=%d used=%d err=%v", total, used, err)
	}
}

func TestConcurrentAPIRequestsNeverOversell(t *testing.T) {
	var call atomic.Int64
	k, c, app := testService(t, func(w http.ResponseWriter, r *http.Request) {
		batch := call.Add(1)
		for i := 1; i <= 10; i++ {
			_, _ = fmt.Fprintf(w, "10.%d.%d.%d:443:user:pass\n", (batch%200)+1, i, (batch+int64(i))%250+1)
		}
	}, 100, 0)
	var wg sync.WaitGroup
	var returned atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(app.URL + "/api/get?key=" + k.APIKey + "&num=10&format=json")
			if err != nil {
				t.Errorf("request: %v", err)
				return
			}
			defer resp.Body.Close()
			var body struct {
				Code     int `json:"code"`
				Returned int `json:"returned"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
				return
			}
			if body.Code == 0 {
				returned.Add(int64(body.Returned))
			}
		}()
	}
	wg.Wait()
	total, used, status, err := c.Quota(context.Background(), k)
	if err != nil {
		t.Fatal(err)
	}
	if returned.Load() != 100 || total != 100 || used != 100 || status != "exhausted" {
		t.Fatalf("returned=%d total=%d used=%d status=%s", returned.Load(), total, used, status)
	}
}

func TestIdempotentRetryBypassesRateLimit(t *testing.T) {
	var calls atomic.Int64
	k, _, app := testService(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("1.2.3.4:443:user:pass"))
	}, 10, 5)
	url := app.URL + "/api/get?key=" + k.APIKey + "&num=1&format=json&req_id=same"
	for i := 0; i < 2; i++ {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			t.Fatalf("retry %d status=%d", i, resp.StatusCode)
		}
		resp.Body.Close()
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls=%d", calls.Load())
	}
}
