package main

import (
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
)

type Credentials struct {
	Token    string `json:"token"`
	Key      string `json:"key"`
	Secret   string `json:"secret"`
	APIUser  string `json:"api_user"`
	Username string `json:"username"`
	ClientIP string `json:"client_ip"`
}
type Account struct {
	ID          int64       `json:"id"`
	Name        string      `json:"name"`
	Registrar   string      `json:"registrar"`
	ExternalID  string      `json:"external_id"`
	Enabled     bool        `json:"enabled"`
	Sync        bool        `json:"sync_enabled"`
	Purchase    bool        `json:"purchase_enabled"`
	DailyLimit  int         `json:"daily_limit"`
	DailyBudget int64       `json:"daily_budget_cents"`
	Cred        Credentials `json:"credentials"`
}

func (a *App) getAccount(id int64) (Account, error) {
	var ac Account
	var enc []byte
	e := a.db.QueryRow("SELECT id,name,registrar,external_id,enabled,sync_enabled,purchase_enabled,daily_limit,daily_budget_cents,credentials FROM accounts WHERE id=? AND deleted_at IS NULL", id).Scan(&ac.ID, &ac.Name, &ac.Registrar, &ac.ExternalID, &ac.Enabled, &ac.Sync, &ac.Purchase, &ac.DailyLimit, &ac.DailyBudget, &enc)
	if e != nil {
		return ac, e
	}
	e = a.unseal(enc, &ac.Cred)
	return ac, e
}
func (a *App) accounts(w http.ResponseWriter, r *http.Request) {
	a.data(w, "SELECT a.id,a.name,a.registrar,a.external_id,a.enabled,a.sync_enabled,a.purchase_enabled,a.daily_limit,a.daily_budget_cents,a.last_sync_at,a.last_error,(SELECT COUNT(*) FROM domains d WHERE d.account_id=a.id) AS domain_count FROM accounts a WHERE a.deleted_at IS NULL ORDER BY a.id")
}
func (a *App) saveAccount(w http.ResponseWriter, r *http.Request) {
	var ac Account
	if !bind(w, r, &ac) {
		return
	}
	ac.Name = strings.TrimSpace(ac.Name)
	if ac.Name == "" || len(ac.Name) > 100 || len(ac.ExternalID) > 150 || ac.DailyLimit < 0 || ac.DailyLimit > 50000 || ac.DailyBudget < 0 || ac.DailyBudget > 100000000 {
		fail(w, 400, "账号配置无效")
		return
	}
	if ac.Registrar != "cloudflare" && ac.Registrar != "godaddy" && ac.Registrar != "namecheap" {
		fail(w, 400, "注册商无效")
		return
	}
	if ac.Registrar != "cloudflare" {
		ac.Purchase = false
	}
	uid := id(r)
	if uid > 0 {
		old, e := a.getAccount(uid)
		if e != nil {
			fail(w, 404, "账号不存在")
			return
		}
		if old.Registrar != ac.Registrar || old.ExternalID != ac.ExternalID {
			fail(w, 400, "不允许修改注册商或外部账号 ID，请新增账号")
			return
		}
		if ac.Cred.Token == "" && ac.Cred.Key == "" {
			ac.Cred = old.Cred
		}
	}
	if !a.demo {
		switch ac.Registrar {
		case "cloudflare":
			if !regexp.MustCompile("^[0-9a-fA-F]{32}$").MatchString(ac.ExternalID) || ac.Cred.Token == "" {
				fail(w, 400, "需要 32 位 Account ID 和 API Token")
				return
			}
		case "godaddy":
			if ac.Cred.Token == "" && (ac.Cred.Key == "" || ac.Cred.Secret == "") {
				fail(w, 400, "需要 PAT 或 Key + Secret")
				return
			}
		case "namecheap":
			if ac.Cred.APIUser == "" || ac.Cred.Username == "" || ac.Cred.Key == "" || net.ParseIP(ac.Cred.ClientIP) == nil {
				fail(w, 400, "需要 API User、User Name、API Key 和出口 IP")
				return
			}
		}
	}
	enc, e := a.seal(ac.Cred)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if uid == 0 {
		if a.exec(w, "INSERT INTO accounts(name,registrar,external_id,credentials,enabled,sync_enabled,purchase_enabled,daily_limit,daily_budget_cents) VALUES(?,?,?,?,?,?,?,?,?)", ac.Name, ac.Registrar, ac.ExternalID, enc, ac.Enabled, ac.Sync, ac.Purchase, ac.DailyLimit, ac.DailyBudget) {
			a.audit(r, "新增注册商账号", ac.Name)
		}
	} else {
		if a.exec(w, "UPDATE accounts SET name=?,credentials=?,enabled=?,sync_enabled=?,purchase_enabled=?,daily_limit=?,daily_budget_cents=? WHERE id=? AND deleted_at IS NULL", ac.Name, enc, ac.Enabled, ac.Sync, ac.Purchase, ac.DailyLimit, ac.DailyBudget, uid) {
			a.audit(r, "更新注册商账号", ac.Name)
		}
	}
}
func (a *App) deleteAccount(w http.ResponseWriter, r *http.Request) {
	if a.exec(w, "UPDATE accounts SET deleted_at=UTC_TIMESTAMP(),enabled=0,sync_enabled=0,purchase_enabled=0 WHERE id=? AND deleted_at IS NULL", id(r)) {
		a.audit(r, "删除注册商账号", fmt.Sprint(id(r)))
	}
}
func (a *App) testAccount(w http.ResponseWriter, r *http.Request) {
	ac, e := a.getAccount(id(r))
	if e != nil {
		fail(w, 404, "账号不存在或密钥无法解密")
		return
	}
	_, _, e = a.listPage(ac, "")
	if e != nil {
		fail(w, 422, e.Error())
		return
	}
	reply(w, 200, M{"ok": true, "message": "注册商接口连接成功"})
}
func (a *App) seedDemo() error {
	var count int
	if e := a.db.QueryRow("SELECT COUNT(*) FROM accounts").Scan(&count); e != nil {
		return e
	}
	if count > 0 {
		return nil
	}
	enc, e := a.seal(Credentials{})
	if e != nil {
		return e
	}
	for i, reg := range []string{"cloudflare", "cloudflare", "godaddy", "namecheap"} {
		res, e := a.db.Exec("INSERT INTO accounts(name,registrar,external_id,credentials,purchase_enabled) VALUES(?,?,?,?,?)", fmt.Sprintf("%s-%02d", strings.ToUpper(reg), i+1), reg, fmt.Sprintf("demo-%d", i+1), enc, reg == "cloudflare")
		if e != nil {
			return e
		}
		id, _ := res.LastInsertId()
		ac, _ := a.getAccount(id)
		ds, _, _ := a.listPage(ac, "")
		for _, d := range ds {
			if _, e = a.upsertDomain(ac, d); e != nil {
				return e
			}
		}
	}
	_, e = a.db.Exec("INSERT IGNORE INTO regex_patterns(name,pattern,suffix,remark) VALUES('数字三位','demo[0-9]{3}','.com','演示正则'),('字母四位','[a-z]{4}','.net','四位字母')")
	return e
}

var _ = sql.ErrNoRows
