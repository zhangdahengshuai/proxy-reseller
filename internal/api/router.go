package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"proxy-reseller/internal/cache"
	"proxy-reseller/internal/model"
	"proxy-reseller/internal/upstream"
)

type Service struct {
	Store    *model.Store
	Cache    *cache.Cache
	Upstream *upstream.Client
}
type jsonProxy struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	Pass string `json:"pass"`
}
type successResponse struct {
	Code      int         `json:"code"`
	Msg       string      `json:"msg"`
	Requested int         `json:"requested"`
	Returned  int         `json:"returned"`
	Used      int64       `json:"used"`
	Remaining int64       `json:"remaining"`
	Data      []jsonProxy `json:"data"`
}
type idempotentResponse struct {
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

func Router(s *Service) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/healthz", func(c *gin.Context) {
		if e := s.Store.Ping(c); e != nil {
			c.JSON(503, gin.H{"status": "unhealthy"})
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	r.GET("/api/get", s.extract)
	r.GET("/api/balance", s.balance)
	return r
}
func writeErr(c *gin.Context, e APIError, extra gin.H) {
	out := gin.H{"code": e.Code, "msg": e.Msg}
	for k, v := range extra {
		out[k] = v
	}
	c.JSON(e.HTTP, out)
}
func (s *Service) authenticate(ctx context.Context, token string) (*model.APIKey, *APIError) {
	if token == "" {
		return nil, &ErrInvalidKey
	}
	cached, ok, e := s.Cache.MetaGet(ctx, token)
	if e != nil {
		return nil, &ErrUnavailable
	}
	k := cached
	if !ok {
		k, e = s.Store.KeyByToken(ctx, token)
		if e != nil {
			if e == sql.ErrNoRows {
				return nil, &ErrInvalidKey
			}
			return nil, &ErrUnavailable
		}
		_ = s.Cache.MetaSet(ctx, token, k)
	}
	if k.ExpireAt != nil {
		t, e := parseTime(*k.ExpireAt)
		if e == nil && time.Now().UTC().After(t) {
			if k.Status != "expired" {
				_ = s.Store.MarkExpired(ctx, k.ID)
				k.Status = "expired"
				_ = s.Cache.SyncMeta(ctx, k)
				_ = s.Cache.MetaDelete(ctx, token)
			}
		}
	}
	switch k.Status {
	case "disabled":
		return nil, &ErrDisabled
	case "expired":
		return nil, &ErrExpired
	case "exhausted":
		return nil, &ErrExhausted
	}
	if k.Status != "active" {
		return nil, &ErrDisabled
	}
	return k, nil
}
func parseTime(v string) (time.Time, error) {
	for _, f := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if t, e := time.Parse(f, v); e == nil {
			return t, e
		}
	}
	return time.Time{}, fmt.Errorf("invalid time")
}
func clientIP(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetHeader("X-Real-IP")); net.ParseIP(v) != nil {
		return v
	}
	if v := strings.Split(c.GetHeader("X-Forwarded-For"), ",")[0]; net.ParseIP(strings.TrimSpace(v)) != nil {
		return strings.TrimSpace(v)
	}
	return c.ClientIP()
}
func atoiSetting(m map[string]string, k string, def int) int {
	v, e := strconv.Atoi(m[k])
	if e != nil {
		return def
	}
	return v
}
func allowedCountry(k *model.APIKey, settings map[string]string, country string) bool {
	list := k.AllowedCountries
	if strings.TrimSpace(list) == "" {
		list = settings["country_whitelist"]
	}
	for _, v := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(v), country) {
			return true
		}
	}
	return false
}
func sanitizeGeo(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if len(v) > 40 {
		return "", false
	}
	for _, r := range v {
		if !unicode.IsLetter(r) && r != ' ' && r != '-' && r != '\'' {
			return "", false
		}
	}
	return v, true
}
func (s *Service) extract(c *gin.Context) {
	token := c.Query("key")
	k, ae := s.authenticate(c, token)
	if ae != nil {
		writeErr(c, *ae, nil)
		return
	}
	num := 1
	if raw := c.Query("num"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 {
			writeErr(c, ErrParams, nil)
			return
		}
		num = n
	}
	if num > k.MaxPerRequest {
		writeErr(c, ErrLimit, nil)
		return
	}
	format := c.DefaultQuery("format", "2")
	if format != "1" && format != "2" && format != "3" && format != "4" && format != "json" {
		writeErr(c, ErrParams, nil)
		return
	}
	country := strings.ToUpper(c.DefaultQuery("country", "US"))
	if len(country) != 2 {
		writeErr(c, ErrParams, nil)
		return
	}
	settings, e := s.Store.Settings(c)
	if e != nil {
		writeErr(c, ErrUnavailable, nil)
		return
	}
	if !allowedCountry(k, settings, country) {
		writeErr(c, ErrCountry, nil)
		return
	}
	if settings["service_enabled"] != "true" {
		writeErr(c, ErrMaintenance, nil)
		return
	}
	if b, ok, err := s.Cache.UpstreamBalance(c); err != nil || !ok {
		log.Printf("[WARN] upstream balance unknown, circuit breaker inactive")
	} else if b < int64(atoiSetting(settings, "circuit_break_balance", 500)) {
		writeErr(c, ErrMaintenance, nil)
		return
	}
	reqID := c.Query("req_id")
	if reqID != "" {
		if len(reqID) > 128 {
			writeErr(c, ErrParams, nil)
			return
		}
		if body, ok, _ := s.Cache.IdemGet(c, k.ID, reqID); ok {
			var cached idempotentResponse
			if json.Unmarshal([]byte(body), &cached) == nil && cached.ContentType != "" {
				c.Data(http.StatusOK, cached.ContentType, []byte(cached.Body))
				return
			}
		}
	}
	allowed, e := s.Cache.RateLimit(c, k.ID, k.RateLimitSec)
	if e != nil {
		writeErr(c, ErrUnavailable, nil)
		return
	}
	if !allowed {
		writeErr(c, ErrRateLimited, nil)
		return
	}
	state, ok := sanitizeGeo(c.Query("state"))
	if !ok {
		writeErr(c, ErrParams, nil)
		return
	}
	city, ok := sanitizeGeo(c.Query("city"))
	if !ok {
		writeErr(c, ErrParams, nil)
		return
	}
	deduct, e := s.Cache.Deduct(c, k, num)
	if e != nil {
		writeErr(c, ErrUnavailable, nil)
		return
	}
	if deduct.Code == 2 {
		writeErr(c, ErrExhausted, gin.H{"used": deduct.Used, "remaining": 0})
		return
	}
	if deduct.Code == 3 {
		fresh, _ := s.Store.KeyByID(c, k.ID)
		if fresh != nil && fresh.Status == "expired" {
			writeErr(c, ErrExpired, nil)
		} else if fresh != nil && fresh.Status == "disabled" {
			writeErr(c, ErrDisabled, nil)
		} else {
			writeErr(c, ErrExhausted, gin.H{"used": deduct.Used, "remaining": max64(0, deduct.Total-deduct.Used)})
		}
		return
	}
	if deduct.Code != 0 || deduct.Granted < 1 {
		writeErr(c, ErrUnavailable, nil)
		return
	}
	granted := int(deduct.Granted)
	refundDue := granted
	defer func() {
		if refundDue > 0 {
			_, _ = s.Cache.Refund(context.Background(), k.ID, refundDue)
		}
	}()
	fetchStart := time.Now()
	proxies, e := s.Upstream.Fetch(c, upstream.FetchParams{Num: granted, Country: country, State: state, City: city})
	latency := time.Since(fetchStart).Milliseconds()
	if e != nil || len(proxies) == 0 {
		_, _ = s.Cache.Refund(c, k.ID, granted)
		refundDue = 0
		go s.Store.InsertExtract(context.Background(), k.ID, num, 0, country, clientIP(c), ErrUnavailable.Code, latency, nil)
		writeErr(c, ErrUnavailable, nil)
		return
	}
	if len(proxies) > granted {
		proxies = proxies[:granted]
	}
	actual := len(proxies)
	refundDue = granted - actual
	if refundDue > 0 {
		if _, e := s.Cache.Refund(c, k.ID, refundDue); e != nil {
			writeErr(c, ErrUnavailable, nil)
			return
		}
	}
	refundDue = 0
	used := deduct.Used - int64(granted-actual)
	remaining := max64(0, deduct.Total-used)
	if e := s.Cache.ConsumeUpstreamBalance(c, actual); e != nil {
		log.Printf("[WARN] failed to decrement estimated upstream balance: %v", e)
	}
	details := make([]model.ProxyDetail, 0, actual)
	data := make([]jsonProxy, 0, actual)
	for _, p := range proxies {
		port, _ := strconv.Atoi(p.Port)
		details = append(details, model.ProxyDetail{IP: p.Host, Port: port, User: p.User})
		data = append(data, jsonProxy{p.Host, port, p.User, p.Pass})
	}
	sourceIP := clientIP(c)
	go func() {
		_ = s.Store.InsertExtract(context.Background(), k.ID, num, actual, country, sourceIP, 0, latency, details)
		_ = s.Cache.DailyIncr(context.Background(), k.ID, actual)
	}()
	if format == "json" {
		resp := successResponse{0, "ok", num, actual, used, remaining, data}
		body, _ := json.Marshal(resp)
		if reqID != "" {
			cached, _ := json.Marshal(idempotentResponse{ContentType: "application/json; charset=utf-8", Body: string(body)})
			_ = s.Cache.IdemSet(c, k.ID, reqID, string(cached), atoiSetting(settings, "idempotent_ttl_sec", 30))
		}
		c.Data(200, "application/json; charset=utf-8", body)
		return
	}
	var lines []string
	for _, p := range proxies {
		switch format {
		case "1":
			lines = append(lines, p.Host+":"+p.Port)
		case "2":
			lines = append(lines, p.Host+":"+p.Port+":"+p.User+":"+p.Pass)
		case "3":
			lines = append(lines, p.User+":"+p.Pass+"@"+p.Host+":"+p.Port)
		case "4":
			lines = append(lines, "http://"+p.User+":"+p.Pass+"@"+p.Host+":"+p.Port)
		}
	}
	body := strings.Join(lines, "\n")
	if reqID != "" {
		cached, _ := json.Marshal(idempotentResponse{ContentType: "text/plain; charset=utf-8", Body: body})
		_ = s.Cache.IdemSet(c, k.ID, reqID, string(cached), atoiSetting(settings, "idempotent_ttl_sec", 30))
	}
	c.Data(200, "text/plain; charset=utf-8", []byte(body))
}
func (s *Service) balance(c *gin.Context) {
	k, e := s.authenticate(c, c.Query("key"))
	if e != nil {
		writeErr(c, *e, nil)
		return
	}
	total, used, status, err := s.Cache.Quota(c, k)
	if err != nil {
		writeErr(c, ErrUnavailable, nil)
		return
	}
	var exp any
	if k.ExpireAt != nil {
		exp = *k.ExpireAt
	}
	c.JSON(200, gin.H{"code": 0, "total": total, "used": used, "remaining": max64(0, total-used), "status": status, "expire_at": exp})
}
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
