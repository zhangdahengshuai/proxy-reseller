package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ DB *sql.DB }

type Account struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Contact   string `json:"contact"`
	Note      string `json:"note"`
	KeyCount  int    `json:"key_count"`
	Total     int64  `json:"quota_total"`
	Used      int64  `json:"quota_used"`
	CreatedAt string `json:"created_at"`
}

type APIKey struct {
	ID               int64   `json:"id"`
	AccountID        int64   `json:"account_id"`
	AccountName      string  `json:"account_name,omitempty"`
	APIKey           string  `json:"api_key"`
	Label            string  `json:"label"`
	QuotaTotal       int64   `json:"quota_total"`
	QuotaUsed        int64   `json:"quota_used"`
	Status           string  `json:"status"`
	ExpireAt         *string `json:"expire_at"`
	MaxPerRequest    int     `json:"max_per_request"`
	RateLimitSec     int     `json:"rate_limit_sec"`
	AllowedCountries string  `json:"allowed_countries"`
	CreatedAt        string  `json:"created_at"`
}

type ExtractLog struct {
	ID          int64  `json:"id"`
	APIKeyID    int64  `json:"api_key_id"`
	MaskedKey   string `json:"api_key"`
	AccountName string `json:"account_name"`
	RequestNum  int    `json:"request_num"`
	ActualNum   int    `json:"actual_num"`
	Country     string `json:"country"`
	ClientIP    string `json:"client_ip"`
	ResultCode  int    `json:"result_code"`
	LatencyMS   int64  `json:"latency_ms"`
	CreatedAt   string `json:"created_at"`
}

type Detail struct {
	ID          int64  `json:"id"`
	APIKeyID    int64  `json:"api_key_id"`
	MaskedKey   string `json:"api_key"`
	AccountName string `json:"account_name"`
	IP          string `json:"ip"`
	Port        int    `json:"port"`
	ProxyUser   string `json:"proxy_user"`
	CreatedAt   string `json:"created_at"`
}

type ProxyDetail struct {
	IP, User string
	Port     int
}

var defaults = map[string]string{
	"default_max_per_request": "50",
	"default_rate_limit_sec":  "5",
	"upstream_timeout_ms":     "8000",
	"upstream_retry":          "1",
	"idempotent_ttl_sec":      "30",
	"low_balance_alert":       "2000",
	"circuit_break_balance":   "100",
	"country_whitelist":       "US,GB,DE,JP,SG,CA,FR,AU",
	"service_enabled":         "true",
	"manual_balance":          "",
	"manual_balance_updated":  "",
	"business_timezone":       "Asia/Shanghai",
	"reconcile_hour":          "9",
	"balance_staleness_days":  "30",
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{DB: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	schema := `
CREATE TABLE IF NOT EXISTS accounts (
 id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, contact TEXT DEFAULT '', note TEXT DEFAULT '',
 created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS api_keys (
 id INTEGER PRIMARY KEY AUTOINCREMENT, account_id INTEGER NOT NULL REFERENCES accounts(id), api_key TEXT NOT NULL UNIQUE,
 label TEXT DEFAULT '', quota_total INTEGER NOT NULL DEFAULT 0, quota_used INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'active', expire_at DATETIME, max_per_request INTEGER NOT NULL DEFAULT 50,
 rate_limit_sec INTEGER NOT NULL DEFAULT 5, allowed_countries TEXT DEFAULT '',
 created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE INDEX IF NOT EXISTS idx_apikeys_account ON api_keys(account_id);
CREATE INDEX IF NOT EXISTS idx_apikeys_status ON api_keys(status);
CREATE TABLE IF NOT EXISTS quota_records (
 id INTEGER PRIMARY KEY AUTOINCREMENT, api_key_id INTEGER NOT NULL REFERENCES api_keys(id), change_type TEXT NOT NULL,
 amount INTEGER NOT NULL, before_total INTEGER NOT NULL, after_total INTEGER NOT NULL, operator TEXT DEFAULT 'admin',
 note TEXT DEFAULT '', created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE INDEX IF NOT EXISTS idx_quota_records_key ON quota_records(api_key_id, created_at);
CREATE TABLE IF NOT EXISTS extract_logs (
 id INTEGER PRIMARY KEY AUTOINCREMENT, api_key_id INTEGER NOT NULL, request_num INTEGER NOT NULL,
 actual_num INTEGER NOT NULL, country TEXT DEFAULT '', client_ip TEXT DEFAULT '', result_code INTEGER NOT NULL,
 latency_ms INTEGER DEFAULT 0, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE INDEX IF NOT EXISTS idx_extract_logs_key ON extract_logs(api_key_id, created_at);
CREATE INDEX IF NOT EXISTS idx_extract_logs_time ON extract_logs(created_at);
CREATE TABLE IF NOT EXISTS extract_details (
 id INTEGER PRIMARY KEY AUTOINCREMENT, log_id INTEGER NOT NULL REFERENCES extract_logs(id), api_key_id INTEGER NOT NULL,
 ip TEXT NOT NULL, port INTEGER NOT NULL, proxy_user TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE INDEX IF NOT EXISTS idx_details_ip ON extract_details(ip);
CREATE INDEX IF NOT EXISTS idx_details_key ON extract_details(api_key_id, created_at);
CREATE INDEX IF NOT EXISTS idx_details_created ON extract_details(created_at);
CREATE TABLE IF NOT EXISTS upstream_snapshots (
 id INTEGER PRIMARY KEY AUTOINCREMENT, balance INTEGER NOT NULL, our_extracted INTEGER NOT NULL,
 upstream_cost INTEGER DEFAULT 0, usage_rate REAL DEFAULT 0, snapshot_date DATE NOT NULL UNIQUE,
 source TEXT NOT NULL DEFAULT 'estimated', window_days INTEGER NOT NULL DEFAULT 0,
 created_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS settings (
 key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS admin_users (
 id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
 created_at DATETIME DEFAULT CURRENT_TIMESTAMP);`
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return err
	}
	columns := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `PRAGMA table_info(upstream_snapshots)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !columns["source"] {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE upstream_snapshots ADD COLUMN source TEXT NOT NULL DEFAULT 'estimated'`); err != nil {
			return err
		}
	}
	if !columns["window_days"] {
		if _, err := s.DB.ExecContext(ctx, `ALTER TABLE upstream_snapshots ADD COLUMN window_days INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	for k, v := range defaults {
		if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO settings(key,value) VALUES(?,?)`, k, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key,value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) UpdateSettings(ctx context.Context, in map[string]string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range in {
		if _, ok := defaults[k]; !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=CURRENT_TIMESTAMP`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if _, ok := defaults[key]; !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,CURRENT_TIMESTAMP)
	 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=CURRENT_TIMESTAMP`, key, value)
	return err
}

// EstimatedBalance conservatively subtracts every successful extraction since
// the last manual calibration. It returns ok=false until a baseline is set.
func (s *Store) EstimatedBalance(ctx context.Context) (balance int64, ok bool, err error) {
	m, err := s.Settings(ctx)
	if err != nil {
		return 0, false, err
	}
	baseRaw, since := strings.TrimSpace(m["manual_balance"]), strings.TrimSpace(m["manual_balance_updated"])
	if baseRaw == "" || since == "" {
		return 0, false, nil
	}
	base, err := strconv.ParseInt(baseRaw, 10, 64)
	if err != nil || base < 0 {
		return 0, false, fmt.Errorf("invalid manual balance")
	}
	var consumed int64
	if err := s.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(actual_num),0) FROM extract_logs WHERE datetime(created_at) > datetime(?)`, since,
	).Scan(&consumed); err != nil {
		return 0, false, err
	}
	balance = base - consumed
	if balance < 0 {
		balance = 0
	}
	return balance, true, nil
}

func (s *Store) BusinessLocation(ctx context.Context) (*time.Location, error) {
	m, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(m["business_timezone"])
	if name == "" {
		name = "Asia/Shanghai"
	}
	return time.LoadLocation(name)
}

func scanKey(row interface{ Scan(...any) error }) (*APIKey, error) {
	var k APIKey
	var exp sql.NullString
	err := row.Scan(&k.ID, &k.AccountID, &k.AccountName, &k.APIKey, &k.Label, &k.QuotaTotal, &k.QuotaUsed, &k.Status, &exp,
		&k.MaxPerRequest, &k.RateLimitSec, &k.AllowedCountries, &k.CreatedAt)
	if exp.Valid {
		k.ExpireAt = &exp.String
	}
	return &k, err
}

const keySelect = `SELECT k.id,k.account_id,a.name,k.api_key,k.label,k.quota_total,k.quota_used,k.status,
 k.expire_at,k.max_per_request,k.rate_limit_sec,k.allowed_countries,k.created_at
 FROM api_keys k JOIN accounts a ON a.id=k.account_id`

func (s *Store) KeyByToken(ctx context.Context, token string) (*APIKey, error) {
	return scanKey(s.DB.QueryRowContext(ctx, keySelect+` WHERE k.api_key=?`, token))
}
func (s *Store) KeyByID(ctx context.Context, id int64) (*APIKey, error) {
	return scanKey(s.DB.QueryRowContext(ctx, keySelect+` WHERE k.id=?`, id))
}
func (s *Store) AllKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.DB.QueryContext(ctx, keySelect)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		k, e := scanKey(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}
func (s *Store) UpdateKeyUsage(ctx context.Context, id, total, used int64, status string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE api_keys SET quota_total=?,quota_used=?,status=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, total, used, status, id)
	return err
}
func (s *Store) MarkExpired(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE api_keys SET status='expired',updated_at=CURRENT_TIMESTAMP WHERE id=?`, id)
	return err
}

func (s *Store) InsertExtract(ctx context.Context, keyID int64, requested, actual int, country, clientIP string, code int, latency int64, details []ProxyDetail) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO extract_logs(api_key_id,request_num,actual_num,country,client_ip,result_code,latency_ms)
	 VALUES(?,?,?,?,?,?,?)`, keyID, requested, actual, country, clientIP, code, latency)
	if err != nil {
		return err
	}
	logID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for _, d := range details {
		if _, err := tx.ExecContext(ctx, `INSERT INTO extract_details(log_id,api_key_id,ip,port,proxy_user) VALUES(?,?,?,?,?)`,
			logID, keyID, d.IP, d.Port, d.User); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListAccounts(ctx context.Context, keyword string, page, size int) ([]Account, int, error) {
	where, args := ``, []any{}
	if keyword != "" {
		where = ` WHERE a.name LIKE ? OR a.contact LIKE ?`
		q := "%" + keyword + "%"
		args = []any{q, q}
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts a`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, size, (page-1)*size)
	rows, err := s.DB.QueryContext(ctx, `SELECT a.id,a.name,a.contact,a.note,COUNT(k.id),COALESCE(SUM(k.quota_total),0),
	 COALESCE(SUM(k.quota_used),0),a.created_at FROM accounts a LEFT JOIN api_keys k ON k.account_id=a.id`+
		where+` GROUP BY a.id ORDER BY a.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Contact, &a.Note, &a.KeyCount, &a.Total, &a.Used, &a.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}
func (s *Store) CreateAccount(ctx context.Context, name, contact, note string) (int64, error) {
	r, e := s.DB.ExecContext(ctx, `INSERT INTO accounts(name,contact,note) VALUES(?,?,?)`, name, contact, note)
	if e != nil {
		return 0, e
	}
	return r.LastInsertId()
}
func (s *Store) UpdateAccount(ctx context.Context, id int64, name, contact, note string) error {
	r, e := s.DB.ExecContext(ctx, `UPDATE accounts SET name=?,contact=?,note=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, name, contact, note, id)
	if e != nil {
		return e
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
func (s *Store) DeleteAccount(ctx context.Context, id int64) error {
	var n int
	if e := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE account_id=?`, id).Scan(&n); e != nil {
		return e
	}
	if n > 0 {
		return errors.New("account has keys")
	}
	_, e := s.DB.ExecContext(ctx, `DELETE FROM accounts WHERE id=?`, id)
	return e
}
func (s *Store) ListKeys(ctx context.Context, accountID int64, status, keyword string, page, size int) ([]APIKey, int, error) {
	var clauses []string
	var args []any
	if accountID > 0 {
		clauses = append(clauses, "k.account_id=?")
		args = append(args, accountID)
	}
	if status != "" {
		clauses = append(clauses, "k.status=?")
		args = append(args, status)
	}
	if keyword != "" {
		clauses = append(clauses, "(k.label LIKE ? OR k.api_key LIKE ? OR a.name LIKE ?)")
		q := "%" + keyword + "%"
		args = append(args, q, q, q)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	var total int
	if e := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys k JOIN accounts a ON a.id=k.account_id`+where, args...).Scan(&total); e != nil {
		return nil, 0, e
	}
	args = append(args, size, (page-1)*size)
	rows, e := s.DB.QueryContext(ctx, keySelect+where+` ORDER BY k.id DESC LIMIT ? OFFSET ?`, args...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		k, e := scanKey(rows)
		if e != nil {
			return nil, 0, e
		}
		out = append(out, *k)
	}
	return out, total, rows.Err()
}
func (s *Store) CreateKey(ctx context.Context, k APIKey) (int64, error) {
	r, e := s.DB.ExecContext(ctx, `INSERT INTO api_keys(account_id,api_key,label,quota_total,status,expire_at,max_per_request,rate_limit_sec,allowed_countries)
	 VALUES(?,?,?,?,?,?,?,?,?)`, k.AccountID, k.APIKey, k.Label, k.QuotaTotal, k.Status, k.ExpireAt, k.MaxPerRequest, k.RateLimitSec, k.AllowedCountries)
	if e != nil {
		return 0, e
	}
	return r.LastInsertId()
}
func (s *Store) UpdateKey(ctx context.Context, k APIKey) error {
	_, e := s.DB.ExecContext(ctx, `UPDATE api_keys SET label=?,expire_at=?,max_per_request=?,rate_limit_sec=?,allowed_countries=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`,
		k.Label, k.ExpireAt, k.MaxPerRequest, k.RateLimitSec, k.AllowedCountries, k.ID)
	return e
}
func (s *Store) Recharge(ctx context.Context, id, amount int64, note string) (before, after int64, status string, err error) {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		err = e
		return
	}
	defer tx.Rollback()
	var used int64
	if e = tx.QueryRowContext(ctx, `SELECT quota_total,quota_used,status FROM api_keys WHERE id=?`, id).Scan(&before, &used, &status); e != nil {
		err = e
		return
	}
	after = before + amount
	if after < used {
		err = errors.New("total cannot be lower than used")
		return
	}
	if status == "exhausted" && after > used {
		status = "active"
	}
	if _, e = tx.ExecContext(ctx, `UPDATE api_keys SET quota_total=?,status=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, after, status, id); e != nil {
		err = e
		return
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO quota_records(api_key_id,change_type,amount,before_total,after_total,note) VALUES(?,'recharge',?,?,?,?)`, id, amount, before, after, note); e != nil {
		err = e
		return
	}
	err = tx.Commit()
	return
}
func (s *Store) SetKeyStatus(ctx context.Context, id int64, status string) error {
	_, e := s.DB.ExecContext(ctx, `UPDATE api_keys SET status=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, status, id)
	return e
}
func (s *Store) ResetKey(ctx context.Context, id int64, newToken string) error {
	_, e := s.DB.ExecContext(ctx, `UPDATE api_keys SET api_key=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, newToken, id)
	return e
}

func MaskKey(k string) string {
	if len(k) < 12 {
		return "****"
	}
	return k[:7] + "****" + k[len(k)-4:]
}

func (s *Store) ListExtractLogs(ctx context.Context, keyID int64, start, end string, code *int, page, size int) ([]ExtractLog, int, error) {
	var c []string
	var a []any
	if keyID > 0 {
		c = append(c, "l.api_key_id=?")
		a = append(a, keyID)
	}
	if start != "" {
		c = append(c, "l.created_at>=?")
		a = append(a, start)
	}
	if end != "" {
		c = append(c, "l.created_at<=?")
		a = append(a, end)
	}
	if code != nil {
		c = append(c, "l.result_code=?")
		a = append(a, *code)
	}
	w := ""
	if len(c) > 0 {
		w = " WHERE " + strings.Join(c, " AND ")
	}
	base := ` FROM extract_logs l JOIN api_keys k ON k.id=l.api_key_id JOIN accounts ac ON ac.id=k.account_id`
	var total int
	if e := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+base+w, a...).Scan(&total); e != nil {
		return nil, 0, e
	}
	a = append(a, size, (page-1)*size)
	rows, e := s.DB.QueryContext(ctx, `SELECT l.id,l.api_key_id,k.api_key,ac.name,l.request_num,l.actual_num,l.country,l.client_ip,l.result_code,l.latency_ms,l.created_at`+base+w+` ORDER BY l.id DESC LIMIT ? OFFSET ?`, a...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	var out []ExtractLog
	for rows.Next() {
		var x ExtractLog
		var raw string
		if e := rows.Scan(&x.ID, &x.APIKeyID, &raw, &x.AccountName, &x.RequestNum, &x.ActualNum, &x.Country, &x.ClientIP, &x.ResultCode, &x.LatencyMS, &x.CreatedAt); e != nil {
			return nil, 0, e
		}
		x.MaskedKey = MaskKey(raw)
		out = append(out, x)
	}
	return out, total, rows.Err()
}
func (s *Store) ListDetails(ctx context.Context, keyID int64, ip, start, end string, page, size int) ([]Detail, int, error) {
	var c []string
	var a []any
	if keyID > 0 {
		c = append(c, "d.api_key_id=?")
		a = append(a, keyID)
	}
	if ip != "" {
		c = append(c, "d.ip=?")
		a = append(a, ip)
	}
	if start != "" {
		c = append(c, "d.created_at>=?")
		a = append(a, start)
	}
	if end != "" {
		c = append(c, "d.created_at<=?")
		a = append(a, end)
	}
	w := ""
	if len(c) > 0 {
		w = " WHERE " + strings.Join(c, " AND ")
	}
	base := ` FROM extract_details d JOIN api_keys k ON k.id=d.api_key_id JOIN accounts ac ON ac.id=k.account_id`
	var total int
	if e := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+base+w, a...).Scan(&total); e != nil {
		return nil, 0, e
	}
	a = append(a, size, (page-1)*size)
	rows, e := s.DB.QueryContext(ctx, `SELECT d.id,d.api_key_id,k.api_key,ac.name,d.ip,d.port,d.proxy_user,d.created_at`+base+w+` ORDER BY d.id DESC LIMIT ? OFFSET ?`, a...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	var out []Detail
	for rows.Next() {
		var d Detail
		var raw string
		if e := rows.Scan(&d.ID, &d.APIKeyID, &raw, &d.AccountName, &d.IP, &d.Port, &d.ProxyUser, &d.CreatedAt); e != nil {
			return nil, 0, e
		}
		d.MaskedKey = MaskKey(raw)
		out = append(out, d)
	}
	return out, total, rows.Err()
}
func (s *Store) Dashboard(ctx context.Context, upstream int64) (map[string]any, error) {
	var sold, used, today, active int64
	if e := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(quota_total),0),COALESCE(SUM(quota_used),0),COALESCE(SUM(CASE WHEN status='active' THEN 1 ELSE 0 END),0) FROM api_keys`).Scan(&sold, &used, &active); e != nil {
		return nil, e
	}
	loc, e := s.BusinessLocation(ctx)
	if e != nil {
		return nil, e
	}
	now := time.Now().In(loc)
	_, offsetSeconds := now.Zone()
	timezoneModifier := fmt.Sprintf("%+d minutes", offsetSeconds/60)
	startDay := now.AddDate(0, 0, -29).Format("2006-01-02")
	endDay := now.Format("2006-01-02")
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
	if e := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(actual_num),0) FROM extract_logs WHERE created_at>=?`,
		todayStart.Format("2006-01-02 15:04:05")).Scan(&today); e != nil {
		return nil, e
	}
	rows, e := s.DB.QueryContext(ctx, `WITH RECURSIVE dates(d) AS (
	 SELECT ? UNION ALL SELECT date(d,'+1 day') FROM dates WHERE d<?
	)
	 SELECT dates.d,COALESCE(SUM(l.actual_num),0),COALESCE(s.upstream_cost,0),COALESCE(s.window_days,0)
	 FROM dates
	 LEFT JOIN extract_logs l ON date(l.created_at,?)=dates.d
	 LEFT JOIN upstream_snapshots s ON s.snapshot_date=dates.d
	 GROUP BY dates.d ORDER BY dates.d`, startDay, endDay, timezoneModifier)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var trend []map[string]any
	for rows.Next() {
		var d string
		var x, c, windowDays int64
		if e := rows.Scan(&d, &x, &c, &windowDays); e != nil {
			return nil, e
		}
		trend = append(trend, map[string]any{"date": d, "extracted": x, "cost": c, "window_days": windowDays})
	}
	var rate float64
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(AVG(usage_rate),0) FROM (
	 SELECT usage_rate FROM upstream_snapshots
	 WHERE source='manual' AND usage_rate>0 ORDER BY created_at DESC LIMIT 7
	)`).Scan(&rate)
	settings, _ := s.Settings(ctx)
	out := sold - used
	return map[string]any{"upstream_balance": upstream, "total_sold": sold, "total_used": used, "outstanding": out, "oversold": out > upstream,
		"today_extracted": today, "active_keys": active, "usage_rate_7d": rate, "trend": trend,
		"manual_balance_updated": settings["manual_balance_updated"],
		"balance_staleness_days": atoiDefault(settings["balance_staleness_days"], 30)}, nil
}
func (s *Store) CleanupDetails(ctx context.Context) error {
	_, e := s.DB.ExecContext(ctx, `DELETE FROM extract_details WHERE created_at<datetime('now','-90 day')`)
	return e
}
func (s *Store) ExpireKeys(ctx context.Context) ([]APIKey, error) {
	rows, e := s.DB.QueryContext(ctx, keySelect+` WHERE k.status='active' AND k.expire_at IS NOT NULL AND datetime(k.expire_at)<=datetime('now')`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		k, e := scanKey(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

// ReconcileEstimated records the conservative balance for operations only.
// Estimated snapshots never produce cost or usage-rate metrics.
func (s *Store) ReconcileEstimated(ctx context.Context, balance int64, loc *time.Location) error {
	now := time.Now().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	today := todayStart.Format("2006-01-02")
	var extracted int64
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(actual_num),0) FROM extract_logs WHERE created_at>=? AND created_at<?`,
		yesterdayStart.UTC().Format("2006-01-02 15:04:05"), todayStart.UTC().Format("2006-01-02 15:04:05")).Scan(&extracted)
	_, e := s.DB.ExecContext(ctx, `INSERT INTO upstream_snapshots(balance,our_extracted,upstream_cost,usage_rate,snapshot_date,source,window_days)
	 VALUES(?,?,0,NULL,?,'estimated',1)
	 ON CONFLICT(snapshot_date) DO UPDATE SET
	  balance=excluded.balance,our_extracted=excluded.our_extracted,upstream_cost=0,usage_rate=NULL,source='estimated',
	  window_days=1,created_at=CURRENT_TIMESTAMP
	 WHERE upstream_snapshots.source='estimated'`, balance, extracted, today)
	return e
}

// ReconcileManual uses two real balances entered by an operator to measure the
// upstream's true consumption over that calibration window.
func (s *Store) ReconcileManual(ctx context.Context, balance int64) error {
	loc, err := s.BusinessLocation(ctx)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prevBalance int64
	var prevAt string
	err = tx.QueryRowContext(ctx, `SELECT balance,created_at FROM upstream_snapshots
	 WHERE source='manual' ORDER BY created_at DESC LIMIT 1`).Scan(&prevBalance, &prevAt)
	now := time.Now().UTC()
	nowDB := now.Format("2006-01-02 15:04:05")
	var extracted, cost int64
	windowDays := 0
	var rate any
	if err == nil {
		var previousTime time.Time
		for _, format := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, parseErr := time.Parse(format, prevAt); parseErr == nil {
				previousTime = parsed.UTC()
				prevAt = parsed.UTC().Format("2006-01-02 15:04:05")
				break
			}
		}
		if previousTime.IsZero() {
			previousTime, _ = time.ParseInLocation("2006-01-02 15:04:05", prevAt, time.UTC)
		}
		if previousTime.IsZero() {
			windowDays = 1
		} else {
			windowDays = int(math.Round(now.Sub(previousTime).Hours() / 24))
			if windowDays < 1 {
				windowDays = 1
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(actual_num),0) FROM extract_logs
		 WHERE created_at>? AND created_at<=?`, prevAt, nowDB).Scan(&extracted); err != nil {
			return err
		}
		cost = prevBalance - balance
		if cost < 0 {
			cost = 0
		}
		if extracted > 0 && cost > 0 {
			rate = float64(cost) / float64(extracted)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	day := now.In(loc).Format("2006-01-02")
	_, err = tx.ExecContext(ctx, `INSERT INTO upstream_snapshots
	 (balance,our_extracted,upstream_cost,usage_rate,snapshot_date,source,window_days,created_at)
	 VALUES(?,?,?,?,?,'manual',?,?)
	 ON CONFLICT(snapshot_date) DO UPDATE SET
	  balance=excluded.balance,our_extracted=excluded.our_extracted,
	  upstream_cost=excluded.upstream_cost,usage_rate=excluded.usage_rate,
	  source='manual',window_days=excluded.window_days,created_at=excluded.created_at`,
		balance, extracted, cost, rate, day, windowDays, nowDB)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func Page(v, def int) int {
	if v < 1 {
		return def
	}
	return v
}
func atoiDefault(v string, fallback int) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}
func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }
func WrapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("not found: %w", err)
	}
	return err
}
