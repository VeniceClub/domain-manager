package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

//go:embed schema.sql
var schema string

type App struct {
	db       *sql.DB
	crypt    cipher.AEAD
	loc      *time.Location
	live     bool
	demo     bool
	secure   bool
	client   *http.Client
	work     sync.Mutex
	loginMu  sync.Mutex
	attempts map[string]attempt
}
type attempt struct {
	n     int
	until time.Time
}
type User struct {
	ID       int64    `json:"id"`
	Username string   `json:"username"`
	Role     string   `json:"role"`
	Menus    []string `json:"menus"`
}
type userKey struct{}
type M = map[string]any

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func panicIf(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func main() {
	loc, e := time.LoadLocation(env("TZ", "Asia/Shanghai"))
	panicIf(e)
	key, e := base64.StdEncoding.DecodeString(os.Getenv("ENCRYPTION_KEY"))
	if e != nil || len(key) != 32 {
		log.Fatal("ENCRYPTION_KEY must be base64 of 32 random bytes")
	}
	block, e := aes.NewCipher(key)
	panicIf(e)
	crypt, e := cipher.NewGCM(block)
	panicIf(e)
	cfg := mysql.Config{AllowNativePasswords: true, CheckConnLiveness: true, User: env("DB_USER", "domain"), Passwd: os.Getenv("DB_PASSWORD"), Net: "tcp", Addr: env("DB_HOST", "mysql:3306"), DBName: env("DB_NAME", "domain_manager"), ParseTime: true, Loc: time.UTC, Collation: "utf8mb4_unicode_ci", Timeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	db, e := sql.Open("mysql", cfg.FormatDSN())
	panicIf(e)
	db.SetMaxOpenConns(15)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(4 * time.Minute)
	for i := 0; i < 40; i++ {
		e = db.Ping()
		if e == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	panicIf(e)
	for _, stmt := range strings.Split(schema, ";") {
		if strings.TrimSpace(stmt) != "" {
			_, e = db.Exec(stmt)
			panicIf(e)
		}
	}
	panicIf(migrateV11(db))
	panicIf(migrateV12(db))
	panicIf(migrateV121(db))
	a := &App{db: db, crypt: crypt, loc: loc, live: env("ALLOW_REAL_PURCHASE", "false") == "true", demo: env("DEMO_MODE", "false") == "true", secure: env("COOKIE_SECURE", "false") == "true", client: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, attempts: map[string]attempt{}}
	if a.demo && a.live {
		log.Fatal("demo and real purchase cannot both be enabled")
	}
	a.setting("deployment_demo_mode", a.demo)
	var storedMode bool
	panicIf(a.readSetting("deployment_demo_mode", &storedMode))
	if storedMode != a.demo {
		log.Fatal("DEMO_MODE cannot change on an existing database; use a separate database/volume")
	}
	var count int
	panicIf(db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count))
	if count == 0 {
		pw := os.Getenv("ADMIN_PASSWORD")
		if len(pw) < 12 || len(pw) > 72 {
			log.Fatal("ADMIN_PASSWORD must be 12–72 bytes")
		}
		hash, e := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		panicIf(e)
		_, e = db.Exec("INSERT INTO users(username,password_hash,role) VALUES(?,?,'admin')", env("ADMIN_USERNAME", "admin"), string(hash))
		panicIf(e)
	}
	if a.demo {
		panicIf(a.seedDemo())
	}
	// A submitted request is never retried automatically after process interruption.
	_, e = db.Exec("UPDATE purchase_items SET status='review',reason='服务重启，须核实注册结果' WHERE status='submitted'")
	panicIf(e)
	_, e = db.Exec("UPDATE purchase_tasks SET status='review',message='存在待核实的注册' WHERE id IN(SELECT task_id FROM purchase_items WHERE status='review') AND status IN('queued','running','paused','cancelled')")
	panicIf(e)
	_, e = db.Exec("UPDATE purchase_tasks SET status='queued' WHERE status='running'")
	panicIf(e)
	_, e = db.Exec("UPDATE sync_runs SET status='queued' WHERE status='running'")
	panicIf(e)
	_, _ = db.Exec("UPDATE notification_logs SET status='review' WHERE status='sending'")
	go a.worker()
	go a.scheduler()
	srv := http.Server{Addr: env("LISTEN_ADDR", ":8081"), Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 180 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	log.Printf("Domain Manager started on %s (demo=%v, live=%v)", srv.Addr, a.demo, a.live)
	log.Fatal(srv.ListenAndServe())
}
func (a *App) seal(v any) ([]byte, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, a.crypt.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return a.crypt.Seal(nonce, nonce, b, nil), nil
}
func (a *App) unseal(b []byte, v any) error {
	n := a.crypt.NonceSize()
	if len(b) < n {
		return errors.New("credentials missing")
	}
	p, e := a.crypt.Open(nil, b[:n], b[n:], nil)
	if e != nil {
		return errors.New("凭据解密失败，请检查加密密钥")
	}
	return json.Unmarshal(p, v)
}
func digest(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
func token() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) { reply(w, status, M{"error": msg}) }
func bind(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	d := json.NewDecoder(r.Body)
	if e := d.Decode(v); e != nil {
		fail(w, 400, "请求格式错误")
		return false
	}
	if d.Decode(new(any)) != io.EOF {
		fail(w, 400, "请求格式错误")
		return false
	}
	return true
}
func id(r *http.Request) int64 { v, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return v }
func intq(r *http.Request, k string, d, min, max int) int {
	v, e := strconv.Atoi(r.URL.Query().Get(k))
	if e != nil {
		return d
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
func (a *App) rows(q string, args ...any) ([]M, error) {
	rows, e := a.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []M{}
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if e = rows.Scan(p...); e != nil {
			return nil, e
		}
		m := M{}
		for i, c := range cols {
			if b, ok := v[i].([]byte); ok {
				m[c] = string(b)
			} else {
				m[c] = v[i]
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (a *App) data(w http.ResponseWriter, q string, args ...any) {
	rows, e := a.rows(q, args...)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	reply(w, 200, rows)
}
func (a *App) dbErr(w http.ResponseWriter, e error) {
	log.Printf("database operation failed: %T", e)
	fail(w, 500, "数据库操作失败，请检查配置或记录是否重复")
}
func (a *App) exec(w http.ResponseWriter, q string, args ...any) bool {
	res, e := a.db.Exec(q, args...)
	if e != nil {
		a.dbErr(w, e)
		return false
	}
	n, _ := res.RowsAffected()
	reply(w, 200, M{"ok": true, "affected": n})
	return true
}
func (a *App) audit(r *http.Request, action, detail string) {
	u, _ := r.Context().Value(userKey{}).(User)
	_, _ = a.db.Exec("INSERT INTO audit_logs(username,action,detail) VALUES(?,?,?)", u.Username, action, detail)
}
func (a *App) setting(k string, v any) {
	b, _ := json.Marshal(v)
	_, _ = a.db.Exec("INSERT IGNORE INTO settings(name,value) VALUES(?,?)", k, string(b))
}
func (a *App) readSetting(k string, v any) error {
	var b string
	e := a.db.QueryRow("SELECT value FROM settings WHERE name=?", k).Scan(&b)
	if e != nil {
		return e
	}
	return json.Unmarshal([]byte(b), v)
}
func (a *App) saveSetting(k string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = a.db.Exec("INSERT INTO settings(name,value) VALUES(?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)", k, string(b))
	return e
}
func (a *App) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if e := a.db.Ping(); e != nil {
			fail(w, 503, "database unavailable")
			return
		}
		reply(w, 200, M{"ok": true})
	})
	m.HandleFunc("POST /api/login", a.login)
	h := func(pattern string, menu string, write bool, f http.HandlerFunc) {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			c, e := r.Cookie("dm_session")
			if e != nil {
				fail(w, 401, "请登录")
				return
			}
			var u User
			var rawMenus string
			e = a.db.QueryRow("SELECT u.id,u.username,u.role,COALESCE(u.menu_permissions,'[]') FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>UTC_TIMESTAMP() AND u.enabled=1", digest(c.Value)).Scan(&u.ID, &u.Username, &u.Role, &rawMenus)
			if e != nil {
				fail(w, 401, "登录已过期")
				return
			}
			u.Menus, e = decodeMenus(rawMenus)
			if e != nil {
				fail(w, 500, "权限配置无效")
				return
			}
			if u.Role == "admin" {
				u.Menus = append([]string{}, menuKeys...)
			}
			if !permitted(u, menu, write) {
				fail(w, 403, "没有操作权限")
				return
			}
			f(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		})
	}
	h("GET /api/me", "", false, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, M{"user": r.Context().Value(userKey{}), "live": a.live, "demo": a.demo, "timezone": a.loc.String()})
	})
	h("POST /api/logout", "", false, a.logout)
	h("POST /api/password", "", false, a.password)
	h("GET /api/dashboard", "dashboard", false, a.dashboard)
	h("GET /api/domains", "domains", false, a.domains)
	h("GET /api/domains/account-options", "domains", false, a.domainAccountChoices)
	h("GET /api/domains/export", "domains", false, a.exportDomains)
	h("GET /api/domains/{id}", "domains", false, a.domainDetail)
	h("PATCH /api/domains/{id}", "domains", true, a.updateDomain)
	h("POST /api/domains/usage", "domains", true, a.bulkUsage)
	h("GET /api/accounts", "accounts", false, a.accounts)
	h("POST /api/accounts", "accounts", true, a.saveAccount)
	h("PUT /api/accounts/{id}", "accounts", true, a.saveAccount)
	h("DELETE /api/accounts/{id}", "accounts", true, a.deleteAccount)
	h("POST /api/accounts/{id}/test", "accounts", true, a.testAccount)
	h("GET /api/patterns", "patterns", false, a.patterns)
	h("POST /api/patterns", "patterns", true, a.savePattern)
	h("POST /api/patterns/preview", "patterns", true, a.rulePreview)
	h("PUT /api/patterns/{id}", "patterns", true, a.savePattern)
	h("DELETE /api/patterns/{id}", "patterns", true, a.deletePattern)
	h("GET /api/history", "history", false, a.history)
	h("POST /api/history/unskip", "history", true, a.unskip)
	h("GET /api/purchase/account-options", "purchase", false, a.purchaseAccountChoices)
	h("GET /api/purchase/rule-options", "purchase", false, a.purchaseRuleChoices)
	h("POST /api/purchase/preview", "purchase", true, a.preview)
	h("POST /api/purchase/candidates", "purchase", true, a.candidatePreview)
	h("POST /api/purchase/tasks", "purchase", true, a.createPurchase)
	h("GET /api/purchase/tasks", "purchase", false, a.purchaseTasks)
	h("GET /api/purchase/records", "purchase", false, a.purchaseRecords)
	h("GET /api/purchase/tasks/{id}", "purchase", false, a.purchaseDetail)
	h("POST /api/purchase/tasks/{id}/{action}", "purchase", true, a.purchaseAction)
	h("GET /api/sync/config", "sync", false, a.getSyncConfig)
	h("PUT /api/sync/config", "sync", true, a.putSyncConfig)
	h("POST /api/sync/run", "sync", true, a.queueSync)
	h("GET /api/sync/runs", "sync", false, a.syncRuns)
	h("GET /api/sync/runs/{id}", "sync", false, a.syncDetail)
	h("GET /api/sync/runs/{id}/issues", "sync", false, a.syncIssues)
	h("GET /api/telegram", "telegram", false, a.getTelegram)
	h("PUT /api/telegram", "telegram", true, a.putTelegram)
	h("POST /api/telegram/test", "telegram", true, a.testTelegram)
	h("POST /api/telegram/run", "telegram", true, a.runTelegram)
	h("GET /api/telegram/logs", "telegram", false, a.notificationLogs)
	h("GET /api/audit", "audit", false, a.auditLogs)
	h("GET /api/users", adminOnly, false, a.users)
	h("POST /api/users", adminOnly, true, a.saveUser)
	h("PUT /api/users/{id}", adminOnly, true, a.saveUser)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recover() != nil {
				log.Print("handler panic")
				fail(w, 500, "服务器内部错误")
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			if r.Header.Get("X-Domain-Manager") != "1" {
				fail(w, 403, "无效请求来源")
				return
			}
		}
		m.ServeHTTP(w, r)
	})
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var p struct{ Username, Password string }
	if !bind(w, r, &p) {
		return
	}
	if len(p.Username) > 80 || len(p.Password) > 72 {
		fail(w, 400, "账号或密码格式错误")
		return
	}
	k := strings.ToLower(p.Username)
	a.loginMu.Lock()
	now := time.Now()
	for key, val := range a.attempts {
		if now.After(val.until) {
			delete(a.attempts, key)
		}
	}
	at := a.attempts[k]
	if at.n >= 8 || len(a.attempts) > 10000 {
		a.loginMu.Unlock()
		fail(w, 429, "尝试过多，请稍后再试")
		return
	}
	at.n++
	at.until = now.Add(10 * time.Minute)
	a.attempts[k] = at
	a.loginMu.Unlock()
	var u User
	var hash string
	e := a.db.QueryRow("SELECT id,username,role,password_hash FROM users WHERE username=? AND enabled=1", p.Username).Scan(&u.ID, &u.Username, &u.Role, &hash)
	if e != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(p.Password)) != nil {
		fail(w, 401, "用户名或密码错误")
		return
	}
	a.loginMu.Lock()
	delete(a.attempts, k)
	a.loginMu.Unlock()
	t := token()
	_, e = a.db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,?)", digest(t), u.ID, time.Now().UTC().Add(24*time.Hour))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "dm_session", Value: t, Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode, MaxAge: 86400})
	reply(w, 200, u)
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie("dm_session")
	if c != nil {
		_, _ = a.db.Exec("DELETE FROM sessions WHERE token_hash=?", digest(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: "dm_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode})
	reply(w, 200, M{"ok": true})
}
func (a *App) password(w http.ResponseWriter, r *http.Request) {
	var p struct{ Old, New string }
	if !bind(w, r, &p) {
		return
	}
	u := r.Context().Value(userKey{}).(User)
	var hash string
	if len(p.New) < 12 || len(p.New) > 72 || a.db.QueryRow("SELECT password_hash FROM users WHERE id=?", u.ID).Scan(&hash) != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(p.Old)) != nil {
		fail(w, 400, "原密码错误或新密码长度不符合要求（12–72 字节）")
		return
	}
	b, e := bcrypt.GenerateFromPassword([]byte(p.New), bcrypt.DefaultCost)
	if e != nil {
		fail(w, 400, "密码不可用")
		return
	}
	if a.exec(w, "UPDATE users SET password_hash=? WHERE id=?", string(b), u.ID) {
		_, _ = a.db.Exec("DELETE FROM sessions WHERE user_id=?", u.ID)
		a.audit(r, "修改密码", "")
	}
}
func (a *App) users(w http.ResponseWriter, r *http.Request) {
	rows, e := a.rows("SELECT id,username,role,enabled,created_at,COALESCE(menu_permissions,'[]') AS menus FROM users ORDER BY id")
	if e != nil {
		a.dbErr(w, e)
		return
	}
	for _, row := range rows {
		menus, e := decodeMenus(fmt.Sprint(row["menus"]))
		if e != nil {
			a.dbErr(w, e)
			return
		}
		if row["role"] == "admin" {
			menus = append([]string{}, menuKeys...)
		}
		row["menus"] = menus
	}
	reply(w, 200, rows)
}
func (a *App) saveUser(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Username, Password, Role string
		Enabled                  bool
		Menus                    *[]string `json:"menus"`
	}
	if !bind(w, r, &p) {
		return
	}
	uid := id(r)
	if !validRole(p.Role) {
		fail(w, 400, "角色无效")
		return
	}
	if uid == r.Context().Value(userKey{}).(User).ID {
		fail(w, 400, "不可修改当前账号的角色或启用状态")
		return
	}
	p.Username = strings.TrimSpace(p.Username)
	if uid == 0 && (len(p.Username) < 2 || len(p.Username) > 80 || len(p.Password) < 12) {
		fail(w, 400, "用户名至少 2 字符，密码至少 12 字节")
		return
	}
	// A missing menus property from an old client preserves existing grants.
	menus := []string{}
	if p.Menus != nil {
		var e error
		menus, e = normalizeMenus(*p.Menus)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
	}
	if p.Role == "admin" {
		menus = []string{}
	}
	encoded, _ := json.Marshal(menus)
	var hash []byte
	if p.Password != "" {
		if len(p.Password) < 12 || len(p.Password) > 72 {
			fail(w, 400, "密码长度 12–72 字节")
			return
		}
		var e error
		hash, e = bcrypt.GenerateFromPassword([]byte(p.Password), bcrypt.DefaultCost)
		if e != nil {
			fail(w, 400, "密码不可用")
			return
		}
	}
	if uid == 0 {
		if a.exec(w, "INSERT INTO users(username,password_hash,role,enabled,menu_permissions) VALUES(?,?,?,?,?)", p.Username, string(hash), p.Role, p.Enabled, string(encoded)) {
			a.audit(r, "新增用户", p.Username+" / "+p.Role+" / "+string(encoded))
		}
		return
	}
	tx, e := a.db.Begin()
	if e != nil {
		a.dbErr(w, e)
		return
	}
	defer tx.Rollback()
	var oldRole, oldMenus string
	var oldEnabled bool
	e = tx.QueryRow("SELECT role,enabled,COALESCE(menu_permissions,'[]') FROM users WHERE id=? FOR UPDATE", uid).Scan(&oldRole, &oldEnabled, &oldMenus)
	if e == sql.ErrNoRows {
		fail(w, 404, "用户不存在")
		return
	}
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if p.Menus == nil && p.Role != "admin" && oldRole != "admin" {
		encoded = []byte(oldMenus)
	}
	_, e = tx.Exec("UPDATE users SET role=?,enabled=?,password_hash=IF(?='',password_hash,?),menu_permissions=? WHERE id=?", p.Role, p.Enabled, string(hash), string(hash), string(encoded), uid)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if p.Password != "" || oldRole != p.Role || oldEnabled != p.Enabled {
		if _, e = tx.Exec("DELETE FROM sessions WHERE user_id=?", uid); e != nil {
			a.dbErr(w, e)
			return
		}
	}
	grants, e := decodeMenus(string(encoded))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if !p.Enabled || !permitted(User{Role: p.Role, Menus: grants}, "purchase", true) {
		// Stop queued and active tasks from a user whose purchase authority
		// was revoked. Submitted registrar requests cannot be undone.
		if _, e = tx.Exec("UPDATE purchase_tasks SET status='paused',message='任务创建者已失去购买操作权限' WHERE created_by=? AND status IN('queued','running')", uid); e != nil {
			a.dbErr(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		a.dbErr(w, e)
		return
	}
	a.audit(r, "编辑用户及菜单权限", fmt.Sprintf("%d / %s / %s", uid, p.Role, encoded))
	reply(w, 200, M{"ok": true})
}
func (a *App) auditLogs(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "audit_logs", "id,username,action,detail,created_at", "1=1", nil)
}
func (a *App) page(w http.ResponseWriter, r *http.Request, table, cols, where string, args []any) {
	p := intq(r, "page", 1, 1, 1000000)
	size := intq(r, "size", 20, 1, 200)
	var total int
	if e := a.db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE "+where, args...).Scan(&total); e != nil {
		a.dbErr(w, e)
		return
	}
	order := "id"
	if strings.Contains(table, " JOIN ") {
		order = strings.Fields(table)[1] + ".id"
	}
	rows, e := a.rows("SELECT "+cols+" FROM "+table+" WHERE "+where+" ORDER BY "+order+" DESC LIMIT ? OFFSET ?", append(args, size, (p-1)*size)...)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	reply(w, 200, M{"items": rows, "total": total})
}
