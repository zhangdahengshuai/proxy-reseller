package task

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"proxy-reseller/internal/cache"
	"proxy-reseller/internal/model"
)

func TestSyncBalanceCachesAndTripsCircuitBreaker(t *testing.T) {
	ctx := context.Background()
	store, err := model.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	accountID, _ := store.CreateAccount(ctx, "test", "", "")
	k := model.APIKey{AccountID: accountID, APIKey: "sk_task_test_1234567890123456789", QuotaTotal: 1000, Status: "active", MaxPerRequest: 50}
	k.ID, err = store.CreateKey(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	baseline := time.Now().UTC().Add(-time.Hour).Format("2006-01-02 15:04:05")
	if err := store.UpdateSettings(ctx, map[string]string{
		"manual_balance": "900", "manual_balance_updated": baseline,
		"circuit_break_balance": "500", "service_enabled": "true",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertExtract(ctx, k.ID, 500, 500, "US", "", 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	redisServer := miniredis.RunT(t)
	c := cache.New(redisServer.Addr(), "", store)
	defer c.Close()
	r := &Runner{Store: store, Cache: c}
	if err := r.syncBalance(ctx); err != nil {
		t.Fatal(err)
	}
	balance, ok, err := c.UpstreamBalance(ctx)
	if err != nil || !ok || balance != 400 {
		t.Fatalf("balance=%d ok=%v err=%v", balance, ok, err)
	}
	settings, err := store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings["service_enabled"] != "false" {
		t.Fatalf("service_enabled=%q", settings["service_enabled"])
	}
}
