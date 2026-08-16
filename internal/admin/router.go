package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"proxy-reseller/internal/cache"
	"proxy-reseller/internal/model"
)

type Service struct {
	Store     *model.Store
	Cache     *cache.Cache
	JWTSecret []byte
}

func EnsureAdmin(ctx context.Context, store *model.Store, username, password string) error {
	var n int
	if e := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&n); e != nil {
		return e
	}
	if n > 0 {
		return nil
	}
	if password == "" {
		return errors.New("ADMIN_PASSWORD is required for first startup")
	}
	hash, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return e
	}
	_, e = store.DB.ExecContext(ctx, `INSERT INTO admin_users(username,password_hash) VALUES(?,?)`, username, string(hash))
	return e
}
func Router(s *Service, assets fs.FS) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.POST("/admin/login", s.login)
	a := r.Group("/admin")
	a.Use(s.auth())
	a.POST("/change-password", s.changePassword)
	a.GET("/accounts", s.listAccounts)
	a.POST("/accounts", s.createAccount)
	a.PUT("/accounts/:id", s.updateAccount)
	a.DELETE("/accounts/:id", s.deleteAccount)
	a.GET("/keys", s.listKeys)
	a.POST("/keys", s.createKey)
	a.PUT("/keys/:id", s.updateKey)
	a.POST("/keys/:id/recharge", s.recharge)
	a.POST("/keys/:id/status", s.keyStatus)
	a.POST("/keys/:id/reset-key", s.resetKey)
	a.GET("/logs/extract", s.extractLogs)
	a.GET("/logs/detail", s.details)
	a.GET("/logs/quota", s.quotaLogs)
	a.GET("/dashboard", s.dashboard)
	a.GET("/settings", s.settings)
	a.PUT("/settings", s.updateSettings)
	a.POST("/settings/balance", s.syncManualBalance)
	if assets != nil {
		r.NoRoute(func(c *gin.Context) {
			path := strings.TrimPrefix(c.Request.URL.Path, "/")
			if path == "" {
				path = "index.html"
			}
			data, e := fs.ReadFile(assets, path)
			fallback := false
			if e != nil {
				fallback = true
				data, e = fs.ReadFile(assets, "index.html")
				if e != nil {
					c.AbortWithStatus(http.StatusNotFound)
					return
				}
			}
			ct := mime.TypeByExtension(filepath.Ext(path))
			if ct == "" || fallback {
				ct = "text/html; charset=utf-8"
			}
			c.Data(http.StatusOK, ct, data)
		})
	}
	return r
}
func (s *Service) auth() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if h == "" {
			c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
			return
		}
		t, e := jwt.Parse(h, func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != "HS256" {
				return nil, errors.New("invalid algorithm")
			}
			return s.JWTSecret, nil
		})
		if e != nil || !t.Valid {
			c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
			return
		}
		claims, ok := t.Claims.(jwt.MapClaims)
		sub, okSub := claims["sub"].(float64)
		if !ok || !okSub {
			c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
			return
		}
		c.Set("admin_id", int64(sub))
		c.Next()
	}
}
func (s *Service) login(c *gin.Context) {
	ok, e := s.Cache.LoginRateLimit(c, c.ClientIP())
	if e != nil || !ok {
		c.JSON(429, gin.H{"error": "too many attempts"})
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&in) != nil {
		c.JSON(400, gin.H{"error": "invalid request"})
		return
	}
	var id int64
	var hash string
	e = s.Store.DB.QueryRowContext(c, `SELECT id,password_hash FROM admin_users WHERE username=?`, in.Username).Scan(&id, &hash)
	if e != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		c.JSON(401, gin.H{"error": "invalid credentials"})
		return
	}
	now := time.Now()
	claims := jwt.MapClaims{"sub": id, "iat": now.Unix(), "exp": now.Add(24 * time.Hour).Unix()}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, e := t.SignedString(s.JWTSecret)
	if e != nil {
		c.JSON(500, gin.H{"error": "internal error"})
		return
	}
	c.JSON(200, gin.H{"token": signed})
}
func (s *Service) changePassword(c *gin.Context) {
	var in struct {
		Old string `json:"old_password"`
		New string `json:"new_password"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.New) < 10 {
		c.JSON(400, gin.H{"error": "new password must be at least 10 characters"})
		return
	}
	id := c.GetInt64("admin_id")
	var hash string
	if s.Store.DB.QueryRowContext(c, `SELECT password_hash FROM admin_users WHERE id=?`, id).Scan(&hash) != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Old)) != nil {
		c.JSON(403, gin.H{"error": "old password incorrect"})
		return
	}
	h, _ := bcrypt.GenerateFromPassword([]byte(in.New), bcrypt.DefaultCost)
	_, e := s.Store.DB.ExecContext(c, `UPDATE admin_users SET password_hash=? WHERE id=?`, string(h), id)
	if e != nil {
		c.JSON(500, gin.H{"error": "internal error"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
func page(c *gin.Context) (int, int) {
	p, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	z, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	if p < 1 {
		p = 1
	}
	if z < 1 {
		z = 20
	}
	if z > 200 {
		z = 200
	}
	return p, z
}
func idParam(c *gin.Context) (int64, error) { return strconv.ParseInt(c.Param("id"), 10, 64) }
func (s *Service) listAccounts(c *gin.Context) {
	p, z := page(c)
	x, n, e := s.Store.ListAccounts(c, c.Query("keyword"), p, z)
	respondList(c, x, n, e)
}
func (s *Service) createAccount(c *gin.Context) {
	var x model.Account
	if c.ShouldBindJSON(&x) != nil || strings.TrimSpace(x.Name) == "" {
		c.JSON(400, gin.H{"error": "name required"})
		return
	}
	id, e := s.Store.CreateAccount(c, x.Name, x.Contact, x.Note)
	respond(c, gin.H{"id": id}, e)
}
func (s *Service) updateAccount(c *gin.Context) {
	id, e := idParam(c)
	var x model.Account
	if e != nil || c.ShouldBindJSON(&x) != nil || x.Name == "" {
		c.JSON(400, gin.H{"error": "invalid request"})
		return
	}
	respond(c, gin.H{"ok": true}, s.Store.UpdateAccount(c, id, x.Name, x.Contact, x.Note))
}
func (s *Service) deleteAccount(c *gin.Context) {
	id, e := idParam(c)
	if e != nil {
		c.JSON(400, gin.H{"error": "invalid id"})
		return
	}
	e = s.Store.DeleteAccount(c, id)
	if e != nil && e.Error() == "account has keys" {
		c.JSON(409, gin.H{"error": "account has associated keys"})
		return
	}
	respond(c, gin.H{"ok": true}, e)
}
func (s *Service) listKeys(c *gin.Context) {
	p, z := page(c)
	aid, _ := strconv.ParseInt(c.Query("account_id"), 10, 64)
	x, n, e := s.Store.ListKeys(c, aid, c.Query("status"), c.Query("keyword"), p, z)
	respondList(c, x, n, e)
}
func randomKey() (string, error) {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return "sk_" + base64.RawURLEncoding.EncodeToString(b), nil
}
func (s *Service) createKey(c *gin.Context) {
	var x model.APIKey
	if c.ShouldBindJSON(&x) != nil || x.AccountID < 1 || x.QuotaTotal < 0 {
		c.JSON(400, gin.H{"error": "invalid request"})
		return
	}
	settings, e := s.Store.Settings(c)
	if e != nil {
		respond(c, nil, e)
		return
	}
	if x.MaxPerRequest <= 0 {
		x.MaxPerRequest = settingInt(settings, "default_max_per_request", 50)
	}
	if x.RateLimitSec < 0 {
		x.RateLimitSec = settingInt(settings, "default_rate_limit_sec", 5)
	}
	x.APIKey, e = randomKey()
	if e != nil {
		respond(c, nil, e)
		return
	}
	x.Status = "active"
	id, e := s.Store.CreateKey(c, x)
	if e == nil {
		x.ID = id
		_ = s.Cache.SyncMeta(c, &x)
	}
	respond(c, gin.H{"id": id, "api_key": x.APIKey}, e)
}
func settingInt(m map[string]string, k string, d int) int {
	v, e := strconv.Atoi(m[k])
	if e != nil {
		return d
	}
	return v
}
func (s *Service) updateKey(c *gin.Context) {
	id, e := idParam(c)
	var x model.APIKey
	if e != nil || c.ShouldBindJSON(&x) != nil || x.MaxPerRequest < 1 || x.RateLimitSec < 0 {
		c.JSON(400, gin.H{"error": "invalid request"})
		return
	}
	old, e := s.Store.KeyByID(c, id)
	if e != nil {
		respond(c, nil, e)
		return
	}
	x.ID = id
	e = s.Store.UpdateKey(c, x)
	if e == nil {
		fresh, _ := s.Store.KeyByID(c, id)
		_ = s.Cache.SyncMeta(c, fresh)
		_ = s.Cache.MetaDelete(c, old.APIKey)
	}
	respond(c, gin.H{"ok": true}, e)
}
func (s *Service) recharge(c *gin.Context) {
	id, e := idParam(c)
	var in struct {
		Amount int64  `json:"amount"`
		Note   string `json:"note"`
	}
	if e != nil || c.ShouldBindJSON(&in) != nil || in.Amount <= 0 {
		c.JSON(400, gin.H{"error": "positive amount required"})
		return
	}
	beforeStatus := ""
	if existing, lookupErr := s.Store.KeyByID(c, id); lookupErr == nil {
		_, _, beforeStatus, _ = s.Cache.Quota(c, existing)
	}
	before, after, status, e := s.Store.Recharge(c, id, in.Amount, in.Note)
	if e == nil {
		k, _ := s.Store.KeyByID(c, id)
		if e = s.Cache.SyncMeta(c, k); e == nil {
			var used int64
			after, used, status, e = s.Cache.Quota(c, k)
			if e == nil {
				_ = s.Cache.MetaDelete(c, k.APIKey)
				respond(c, gin.H{
					"before_total": before, "after_total": after,
					"used": used, "remaining": maxInt64(0, after-used),
					"status": status, "reactivated": beforeStatus == "exhausted" && status == "active",
				}, nil)
				return
			}
		}
	}
	respond(c, nil, e)
}
func (s *Service) keyStatus(c *gin.Context) {
	id, e := idParam(c)
	var in struct {
		Status string `json:"status"`
	}
	if e != nil || c.ShouldBindJSON(&in) != nil || (in.Status != "active" && in.Status != "disabled") {
		c.JSON(400, gin.H{"error": "invalid status"})
		return
	}
	old, e := s.Store.KeyByID(c, id)
	if e == nil {
		e = s.Store.SetKeyStatus(c, id, in.Status)
	}
	if e == nil {
		old.Status = in.Status
		_ = s.Cache.SyncMeta(c, old)
		_ = s.Cache.MetaDelete(c, old.APIKey)
	}
	respond(c, gin.H{"ok": true}, e)
}
func (s *Service) resetKey(c *gin.Context) {
	id, e := idParam(c)
	if e != nil {
		c.JSON(400, gin.H{"error": "invalid id"})
		return
	}
	old, e := s.Store.KeyByID(c, id)
	if e != nil {
		respond(c, nil, e)
		return
	}
	token, e := randomKey()
	if e == nil {
		e = s.Store.ResetKey(c, id, token)
	}
	if e == nil {
		_ = s.Cache.MetaDelete(c, old.APIKey)
	}
	respond(c, gin.H{"api_key": token}, e)
}
func (s *Service) extractLogs(c *gin.Context) {
	p, z := page(c)
	id, _ := strconv.ParseInt(c.Query("key_id"), 10, 64)
	var code *int
	if v := c.Query("code"); v != "" {
		n, e := strconv.Atoi(v)
		if e == nil {
			code = &n
		}
	}
	x, n, e := s.Store.ListExtractLogs(c, id, c.Query("start"), c.Query("end"), code, p, z)
	respondList(c, x, n, e)
}
func (s *Service) details(c *gin.Context) {
	p, z := page(c)
	id, _ := strconv.ParseInt(c.Query("key_id"), 10, 64)
	x, n, e := s.Store.ListDetails(c, id, c.Query("ip"), c.Query("start"), c.Query("end"), p, z)
	respondList(c, x, n, e)
}
func (s *Service) quotaLogs(c *gin.Context) {
	p, z := page(c)
	id, _ := strconv.ParseInt(c.Query("key_id"), 10, 64)
	where := ""
	args := []any{}
	if id > 0 {
		where = " WHERE api_key_id=?"
		args = append(args, id)
	}
	var n int
	e := s.Store.DB.QueryRowContext(c, `SELECT COUNT(*) FROM quota_records`+where, args...).Scan(&n)
	if e != nil {
		respond(c, nil, e)
		return
	}
	args = append(args, z, (p-1)*z)
	rows, e := s.Store.DB.QueryContext(c, `SELECT id,api_key_id,change_type,amount,before_total,after_total,operator,note,created_at FROM quota_records`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, args...)
	if e != nil {
		respond(c, nil, e)
		return
	}
	defer rows.Close()
	var out []gin.H
	for rows.Next() {
		var id, key, before, after, amount int64
		var typ, op, note, created string
		if e = rows.Scan(&id, &key, &typ, &amount, &before, &after, &op, &note, &created); e != nil {
			break
		}
		out = append(out, gin.H{"id": id, "api_key_id": key, "change_type": typ, "amount": amount, "before_total": before, "after_total": after, "operator": op, "note": note, "created_at": created})
	}
	respondList(c, out, n, e)
}
func (s *Service) dashboard(c *gin.Context) {
	b, known, _ := s.Cache.UpstreamBalance(c)
	x, e := s.Store.Dashboard(c, b)
	if e == nil {
		x["upstream_balance_known"] = known
	}
	respond(c, x, e)
}
func (s *Service) settings(c *gin.Context) { x, e := s.Store.Settings(c); respond(c, x, e) }
func (s *Service) updateSettings(c *gin.Context) {
	var x map[string]string
	if c.ShouldBindJSON(&x) != nil {
		c.JSON(400, gin.H{"error": "invalid request"})
		return
	}
	delete(x, "manual_balance")
	delete(x, "manual_balance_updated")
	if v, ok := x["business_timezone"]; ok {
		if _, e := time.LoadLocation(v); e != nil {
			c.JSON(400, gin.H{"error": "invalid business timezone"})
			return
		}
	}
	if v, ok := x["reconcile_hour"]; ok {
		h, e := strconv.Atoi(v)
		if e != nil || h < 0 || h > 23 {
			c.JSON(400, gin.H{"error": "reconcile hour must be between 0 and 23"})
			return
		}
	}
	if v, ok := x["balance_staleness_days"]; ok {
		days, e := strconv.Atoi(v)
		if e != nil || days < 1 || days > 365 {
			c.JSON(400, gin.H{"error": "balance staleness days must be between 1 and 365"})
			return
		}
	}
	if e := s.Store.UpdateSettings(c, x); e != nil {
		respond(c, nil, e)
		return
	}
	if v, ok := x["business_timezone"]; ok {
		if e := s.Cache.SetTimezone(v); e != nil {
			respond(c, nil, e)
			return
		}
	}
	respond(c, gin.H{"ok": true}, nil)
}

func (s *Service) syncManualBalance(c *gin.Context) {
	var in struct {
		Balance int64 `json:"balance"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Balance < 0 {
		c.JSON(400, gin.H{"error": "invalid manual balance"})
		return
	}
	if e := s.Store.ReconcileManual(c, in.Balance); e != nil {
		log.Printf("manual reconcile failed: %v", e)
		respond(c, nil, e)
		return
	}
	updated := time.Now().UTC().Format("2006-01-02 15:04:05")
	if e := s.Store.UpdateSettings(c, map[string]string{
		"manual_balance": strconv.FormatInt(in.Balance, 10), "manual_balance_updated": updated,
	}); e != nil {
		respond(c, nil, e)
		return
	}
	if e := s.Cache.SetUpstreamBalance(c, in.Balance); e != nil {
		respond(c, nil, e)
		return
	}
	settings, _ := s.Store.Settings(c)
	breakAt, _ := strconv.ParseInt(settings["circuit_break_balance"], 10, 64)
	disabled := false
	if in.Balance < breakAt {
		disabled = true
		_ = s.Store.SetSetting(c, "service_enabled", "false")
	}
	respond(c, gin.H{"balance": in.Balance, "updated_at": updated, "service_disabled": disabled}, nil)
}
func respond(c *gin.Context, v any, e error) {
	if e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			c.JSON(404, gin.H{"error": "not found"})
		} else {
			c.JSON(500, gin.H{"error": "internal error"})
		}
		return
	}
	c.JSON(200, v)
}
func respondList(c *gin.Context, v any, n int, e error) { respond(c, gin.H{"items": v, "total": n}, e) }

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
