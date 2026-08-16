package model

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestMigrationAddsSnapshotSourceColumn(t *testing.T) {
	path := t.TempDir() + "/legacy.db"
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE upstream_snapshots (
	 id INTEGER PRIMARY KEY AUTOINCREMENT, balance INTEGER NOT NULL, our_extracted INTEGER NOT NULL,
	 upstream_cost INTEGER DEFAULT 0, usage_rate REAL DEFAULT 0, snapshot_date DATE NOT NULL UNIQUE,
	 created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.DB.Exec(`INSERT INTO upstream_snapshots(balance,our_extracted,snapshot_date) VALUES(100,0,'2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	var source string
	var windowDays int
	if err := store.DB.QueryRow(`SELECT source,window_days FROM upstream_snapshots WHERE snapshot_date='2026-01-01'`).Scan(&source, &windowDays); err != nil {
		t.Fatal(err)
	}
	if source != "estimated" || windowDays != 0 {
		t.Fatalf("source=%q window_days=%d", source, windowDays)
	}
}

func TestEstimatedBalanceSubtractsSuccessfulExtraction(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	accountID, _ := store.CreateAccount(ctx, "test", "", "")
	k := APIKey{AccountID: accountID, APIKey: "sk_balance_test_123456789012345678", QuotaTotal: 100, Status: "active", MaxPerRequest: 50}
	k.ID, err = store.CreateKey(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	baseline := time.Now().UTC().Add(-time.Hour).Format("2006-01-02 15:04:05")
	if err := store.UpdateSettings(ctx, map[string]string{"manual_balance": "100", "manual_balance_updated": baseline}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertExtract(ctx, k.ID, 30, 30, "US", "127.0.0.1", 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.EstimatedBalance(ctx)
	if err != nil || !ok || got != 70 {
		t.Fatalf("balance=%d ok=%v err=%v", got, ok, err)
	}
}

func TestManualReconcileMeasuresRealUsageRate(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	accountID, _ := store.CreateAccount(ctx, "test", "", "")
	k := APIKey{AccountID: accountID, APIKey: "sk_manual_rate_123456789012345678", QuotaTotal: 1000, Status: "active", MaxPerRequest: 50}
	k.ID, err = store.CreateKey(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileManual(ctx, 30000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE upstream_snapshots SET created_at=datetime('now','-30 day') WHERE source='manual'`); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertExtract(ctx, k.ID, 100, 100, "US", "", 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE extract_logs SET created_at=datetime('now','-15 day')`); err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileManual(ctx, 29940); err != nil {
		t.Fatal(err)
	}
	var extracted, cost, windowDays int64
	var rate float64
	var source string
	if err := store.DB.QueryRowContext(ctx, `SELECT our_extracted,upstream_cost,usage_rate,source,window_days
	 FROM upstream_snapshots ORDER BY created_at DESC LIMIT 1`).Scan(&extracted, &cost, &rate, &source, &windowDays); err != nil {
		t.Fatal(err)
	}
	if extracted != 100 || cost != 60 || rate != 0.6 || source != "manual" || windowDays != 30 {
		t.Fatalf("extracted=%d cost=%d rate=%v source=%s window=%d", extracted, cost, rate, source, windowDays)
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	if err := store.ReconcileEstimated(ctx, 20000, loc); err != nil {
		t.Fatal(err)
	}
	var balance int64
	if err := store.DB.QueryRowContext(ctx, `SELECT balance,source FROM upstream_snapshots ORDER BY created_at DESC LIMIT 1`).Scan(&balance, &source); err != nil {
		t.Fatal(err)
	}
	if balance != 29940 || source != "manual" {
		t.Fatalf("estimated snapshot overwrote manual: balance=%d source=%s", balance, source)
	}
	dashboard, err := store.Dashboard(ctx, 29940)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard["usage_rate_7d"].(float64) != 0.6 {
		t.Fatalf("dashboard usage rate=%v", dashboard["usage_rate_7d"])
	}
}

func TestManualReconcileIgnoresBalanceIncrease(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.ReconcileManual(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE upstream_snapshots SET created_at=datetime('now','-1 hour') WHERE source='manual'`); err != nil {
		t.Fatal(err)
	}
	if err := store.ReconcileManual(ctx, 200); err != nil {
		t.Fatal(err)
	}
	var cost int64
	var rate any
	if err := store.DB.QueryRowContext(ctx, `SELECT upstream_cost,usage_rate FROM upstream_snapshots WHERE source='manual'`).Scan(&cost, &rate); err != nil {
		t.Fatal(err)
	}
	if cost != 0 || rate != nil {
		t.Fatalf("cost=%d rate=%v", cost, rate)
	}
}

func TestDashboardTrendUsesBusinessTimezone(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	accountID, _ := store.CreateAccount(ctx, "test", "", "")
	k := APIKey{AccountID: accountID, APIKey: "sk_timezone_123456789012345678901", QuotaTotal: 100, Status: "active", MaxPerRequest: 50}
	k.ID, err = store.CreateKey(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertExtract(ctx, k.ID, 7, 7, "US", "", 0, 1, nil); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Now().In(loc)
	localHalfPastMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 30, 0, 0, loc)
	if _, err := store.DB.ExecContext(ctx, `UPDATE extract_logs SET created_at=?`,
		localHalfPastMidnight.UTC().Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
	dashboard, err := store.Dashboard(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if dashboard["today_extracted"].(int64) != 7 {
		t.Fatalf("today_extracted=%v", dashboard["today_extracted"])
	}
	trend := dashboard["trend"].([]map[string]any)
	last := trend[len(trend)-1]
	if last["date"] != now.Format("2006-01-02") || last["extracted"].(int64) != 7 {
		t.Fatalf("last trend=%v", last)
	}
	if dashboard["balance_staleness_days"].(int) != 30 {
		t.Fatalf("staleness=%v", dashboard["balance_staleness_days"])
	}
}
