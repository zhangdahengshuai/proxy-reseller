package task

import (
	"context"
	"log"
	"strconv"
	"time"

	"proxy-reseller/internal/cache"
	"proxy-reseller/internal/model"
)

type Runner struct {
	Store *model.Store
	Cache *cache.Cache
}

func (r *Runner) Start(ctx context.Context) {
	go r.every(ctx, 30*time.Second, func(c context.Context) error { return r.Cache.Flush(c) })
	go r.every(ctx, 5*time.Minute, r.expire)
	go func() {
		if e := r.syncBalance(ctx); e != nil {
			log.Printf("balance sync failed: %v", e)
		}
		r.every(ctx, 5*time.Minute, r.syncBalance)
	}()
	go r.calendar(ctx)
}
func (r *Runner) every(ctx context.Context, d time.Duration, fn func(context.Context) error) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if e := fn(ctx); e != nil {
				log.Printf("scheduled task failed: %v", e)
			}
		}
	}
}
func (r *Runner) expire(ctx context.Context) error {
	keys, e := r.Store.ExpireKeys(ctx)
	if e != nil {
		return e
	}
	for i := range keys {
		keys[i].Status = "expired"
		if e := r.Store.MarkExpired(ctx, keys[i].ID); e != nil {
			return e
		}
		if e := r.Cache.SyncMeta(ctx, &keys[i]); e != nil {
			return e
		}
		_ = r.Cache.MetaDelete(ctx, keys[i].APIKey)
	}
	return nil
}
func (r *Runner) syncBalance(ctx context.Context) error {
	balance, ok, err := r.Store.EstimatedBalance(ctx)
	if err != nil {
		return err
	}
	if !ok {
		log.Printf("[WARN] upstream balance baseline is not configured; circuit breaker inactive")
		return nil
	}
	if err := r.Cache.SetUpstreamBalance(ctx, balance); err != nil {
		return err
	}
	m, err := r.Store.Settings(ctx)
	if err != nil {
		return err
	}
	alert, _ := strconv.ParseInt(m["low_balance_alert"], 10, 64)
	breakAt, _ := strconv.ParseInt(m["circuit_break_balance"], 10, 64)
	if balance < breakAt {
		log.Printf("[ALERT] estimated upstream balance %d is below circuit threshold %d; service disabled", balance, breakAt)
		return r.Store.SetSetting(ctx, "service_enabled", "false")
	}
	if balance < alert {
		log.Printf("[WARN] estimated upstream balance %d is below warning threshold %d", balance, alert)
	}
	return nil
}
func (r *Runner) calendar(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	lastCleanup, lastReconcile := "", ""
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			settings, err := r.Store.Settings(ctx)
			if err != nil {
				log.Printf("calendar settings failed: %v", err)
				continue
			}
			loc, err := time.LoadLocation(settings["business_timezone"])
			if err != nil {
				log.Printf("invalid business timezone: %v", err)
				continue
			}
			local := now.In(loc)
			day := local.Format("2006-01-02")
			if local.Hour() == 4 && lastCleanup != day {
				if e := r.Store.CleanupDetails(ctx); e != nil {
					log.Printf("detail cleanup failed: %v", e)
				} else {
					lastCleanup = day
				}
			}
			reconcileHour, err := strconv.Atoi(settings["reconcile_hour"])
			if err != nil || reconcileHour < 0 || reconcileHour > 23 {
				reconcileHour = 9
			}
			if local.Hour() == reconcileHour && lastReconcile != day {
				if b, ok, _ := r.Cache.UpstreamBalance(ctx); ok {
					if e := r.Store.ReconcileEstimated(ctx, b, loc); e != nil {
						log.Printf("reconcile failed: %v", e)
					} else {
						lastReconcile = day
					}
				}
			}
		}
	}
}
