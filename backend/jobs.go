package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type SyncConfig struct {
	Enabled   bool     `json:"enabled"`
	Time      string   `json:"time"`
	Providers []string `json:"providers"`
}
type TelegramConfig struct {
	Enabled    bool   `json:"enabled"`
	Token      string `json:"token,omitempty"`
	ChatID     string `json:"chat_id"`
	Time       string `json:"time"`
	Days       []int  `json:"days"`
	Configured bool   `json:"configured"`
}

func validClock(s string) bool { _, e := time.Parse("15:04", s); return e == nil && len(s) == 5 }
func (a *App) syncConfig() SyncConfig {
	v := SyncConfig{true, "00:00", []string{"cloudflare", "godaddy", "namecheap"}}
	a.setting("sync", v)
	_ = a.readSetting("sync", &v)
	return v
}
func (a *App) getSyncConfig(w http.ResponseWriter, r *http.Request) { reply(w, 200, a.syncConfig()) }
func (a *App) putSyncConfig(w http.ResponseWriter, r *http.Request) {
	var c SyncConfig
	if !bind(w, r, &c) {
		return
	}
	if !validClock(c.Time) || len(c.Providers) == 0 {
		fail(w, 400, "时间及同步平台无效")
		return
	}
	for _, p := range c.Providers {
		if p != "cloudflare" && p != "godaddy" && p != "namecheap" {
			fail(w, 400, "同步平台无效")
			return
		}
	}
	if e := a.saveSetting("sync", c); e != nil {
		a.dbErr(w, e)
		return
	}
	a.audit(r, "保存同步配置", c.Time)
	reply(w, 200, c)
}
func (a *App) enqueueSync(account int64, source string, providers []string) (int64, error) {
	args := []any{source}
	q := "INSERT INTO sync_runs(account_id,source) SELECT a.id,? FROM accounts a WHERE a.deleted_at IS NULL AND a.enabled=1 AND a.sync_enabled=1 AND NOT EXISTS(SELECT 1 FROM sync_runs s WHERE s.account_id=a.id AND s.status IN('queued','running'))"
	if account > 0 {
		q += " AND a.id=?"
		args = append(args, account)
	}
	if len(providers) > 0 {
		q += " AND a.registrar IN(" + strings.TrimSuffix(strings.Repeat("?,", len(providers)), ",") + ")"
		for _, p := range providers {
			args = append(args, p)
		}
	}
	res, e := a.db.Exec(q, args...)
	if e != nil {
		return 0, e
	}
	return res.RowsAffected()
}
func (a *App) queueSync(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Account int64 `json:"account_id"`
	}
	if !bind(w, r, &p) {
		return
	}
	n, e := a.enqueueSync(p.Account, "manual", nil)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	a.audit(r, "手动同步", fmt.Sprint(p.Account))
	reply(w, 200, M{"queued": n})
}
func (a *App) syncRuns(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "sync_runs s JOIN accounts a ON a.id=s.account_id", "s.*,a.name AS account_name,a.registrar", "1=1", nil)
}
func (a *App) syncDetail(w http.ResponseWriter, r *http.Request) {
	rows, e := a.rows("SELECT s.*,a.name AS account_name,a.registrar FROM sync_runs s JOIN accounts a ON a.id=s.account_id WHERE s.id=?", id(r))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if len(rows) == 0 {
		fail(w, 404, "同步任务不存在")
		return
	}
	reply(w, 200, rows[0])
}
func (a *App) syncIssues(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "sync_issues", "id,domain_name,code,reason,skipped,created_at", "run_id=?", []any{id(r)})
}
func (a *App) processSync(id int64) {
	var aid int64
	res, e := a.db.Exec("UPDATE sync_runs SET status='running',added=0,updated=0,unchanged=0,skipped_count=0,failed_count=0,message='',finished_at=NULL WHERE id=? AND status='queued'", id)
	if e != nil {
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return
	}
	if e = a.db.QueryRow("SELECT account_id FROM sync_runs WHERE id=?", id).Scan(&aid); e != nil {
		return
	}
	if _, e = a.db.Exec("DELETE FROM sync_issues WHERE run_id=?", id); e != nil {
		_, _ = a.db.Exec("UPDATE sync_runs SET status='failed',message='无法初始化同步明细',finished_at=UTC_TIMESTAMP() WHERE id=?", id)
		return
	}
	ac, e := a.getAccount(aid)
	added, updated, unchanged, skipped, failed := 0, 0, 0, 0, 0
	fatalMsg := ""
	detailLost := false
	issue := func(name, code, reason string, skip bool) {
		if skip {
			skipped++
		} else {
			failed++
		}
		name = clampText(name, 253)
		if _, err := a.db.Exec("INSERT INTO sync_issues(run_id,domain_name,code,reason,skipped) VALUES(?,?,?,?,?)", id, name, code, clampText(reason, 500), skip); err != nil {
			detailLost = true
			log.Printf("sync run %d: could not persist issue %s", id, code)
		}
		log.Printf("sync run=%d account=%d domain=%q code=%s skipped=%t", id, aid, name, code, skip)
	}
	if e != nil || !ac.Enabled || !ac.Sync {
		fatalMsg = "账号不可用"
	} else {
		cursor := ""
		seen := map[string]bool{}
		seenDomains := map[string]bool{}
		cutoff := syncExpiryCutoff(time.Now(), a.loc)
		for page := 0; page < 10000; page++ {
			ds, next, e := a.listPage(ac, cursor)
			if e != nil {
				fatalMsg = e.Error()
				break
			}
			for _, d := range ds {
				// Do not write or refresh historic domains whose registrar expiry
				// date is more than one calendar year old. Keep existing rows
				// untouched; unknown expiry is not sufficient evidence to skip.
				if expiredOverOneYear(d.Expires, cutoff) {
					name := strings.TrimSpace(d.Name)
					if normalized, err := normalizeSyncDomain(name); err == nil {
						name = normalized
					}
					issue(name, "expired_over_one_year", fmt.Sprintf("到期日 %s，已超过一年，不新增或更新域名。", d.Expires.In(cutoff.Location()).Format("2006-01-02")), true)
					continue
				}
				name, err := normalizeSyncDomain(d.Name)
				if err != nil {
					issue(d.Name, "invalid_domain", err.Error(), false)
					continue
				}
				if seenDomains[name] {
					issue(name, "duplicate_source", "本次注册商响应重复返回该域名，已跳过。", true)
					continue
				}
				seenDomains[name] = true
				d.Name = name
				change, err := a.upsertDomain(ac, d)
				if err != nil {
					code, reason, skip := syncWriteIssue(err)
					issue(name, code, reason, skip)
					continue
				}
				switch change {
				case "added":
					added++
				case "updated":
					updated++
				default:
					unchanged++
				}
			}
			_, _ = a.db.Exec("UPDATE sync_runs SET added=?,updated=?,unchanged=?,skipped_count=?,failed_count=? WHERE id=?", added, updated, unchanged, skipped, failed, id)
			if next == "" {
				break
			}
			if seen[next] || page == 9999 {
				fatalMsg = "分页异常，请人工检查"
				break
			}
			seen[next] = true
			cursor = next
			time.Sleep(250 * time.Millisecond)
		}
	}
	st := "success"
	if fatalMsg != "" || failed > 0 || detailLost {
		if added+updated+unchanged > 0 {
			st = "partial"
		} else {
			st = "failed"
		}
	}
	msg := ""
	if skipped > 0 || failed > 0 {
		msg = fmt.Sprintf("跳过 %d 条，失败 %d 条。点击详情查看具体域名和原因。", skipped, failed)
	}
	if fatalMsg != "" {
		msg += clampText(fatalMsg, 150)
	}
	if detailLost {
		msg += "部分异常明细未能写入，请查看后端日志。"
	}
	msg = clampText(msg, 255)
	_, _ = a.db.Exec("UPDATE sync_runs SET status=?,added=?,updated=?,unchanged=?,skipped_count=?,failed_count=?,message=?,finished_at=UTC_TIMESTAMP() WHERE id=?", st, added, updated, unchanged, skipped, failed, msg, id)
	if st == "success" {
		_, _ = a.db.Exec("UPDATE accounts SET last_sync_at=UTC_TIMESTAMP(),last_error=? WHERE id=?", msg, aid)
	} else {
		_, _ = a.db.Exec("UPDATE accounts SET last_error=? WHERE id=?", msg, aid)
	}
}
func (a *App) worker() {
	go func() {
		for {
			var id int64
			if a.db.QueryRow("SELECT id FROM sync_runs WHERE status='queued' ORDER BY id LIMIT 1").Scan(&id) == nil {
				a.processSync(id)
			}
			time.Sleep(2 * time.Second)
		}
	}()
	for {
		var id int64
		if a.db.QueryRow("SELECT id FROM purchase_tasks WHERE status='queued' ORDER BY id LIMIT 1").Scan(&id) == nil {
			a.processPurchase(id)
		}
		time.Sleep(2 * time.Second)
	}
}
func (a *App) claim(job string, now time.Time) bool {
	r, e := a.db.Exec("INSERT IGNORE INTO scheduler_runs(job,run_date) VALUES(?,?)", job, now.Format("2006-01-02"))
	if e != nil {
		return false
	}
	n, _ := r.RowsAffected()
	return n == 1
}
func (a *App) scheduler() {
	for {
		now := time.Now().In(a.loc)
		clock := now.Format("15:04")
		s := a.syncConfig()
		if s.Enabled && clock >= s.Time && a.claim("sync", now) {
			if _, e := a.enqueueSync(0, "scheduled", s.Providers); e != nil {
				_, _ = a.db.Exec("DELETE FROM scheduler_runs WHERE job='sync' AND run_date=?", now.Format("2006-01-02"))
			}
		}
		c := a.telegramConfig()
		if c.Enabled && clock >= c.Time && a.claim("telegram", now) {
			a.sendReminders(c)
		}
		_, _ = a.db.Exec("DELETE FROM sessions WHERE expires_at<UTC_TIMESTAMP()")
		time.Sleep(30 * time.Second)
	}
}
func (a *App) telegramConfig() TelegramConfig {
	c := TelegramConfig{Time: "09:00", Days: []int{30, 15, 7, 3, 1, 0}}
	a.setting("telegram", c)
	_ = a.readSetting("telegram", &c)
	if c.Token != "" {
		b, e := base64.StdEncoding.DecodeString(c.Token)
		var token string
		if e == nil && a.unseal(b, &token) == nil {
			c.Token = token
			c.Configured = true
		} else {
			c.Token = ""
			c.Configured = false
		}
	}
	return c
}
func (a *App) getTelegram(w http.ResponseWriter, r *http.Request) {
	c := a.telegramConfig()
	c.Token = ""
	reply(w, 200, c)
}
func (a *App) putTelegram(w http.ResponseWriter, r *http.Request) {
	var c TelegramConfig
	if !bind(w, r, &c) {
		return
	}
	if c.Token == "" {
		c.Token = a.telegramConfig().Token
	}
	if !validClock(c.Time) || len(c.Days) == 0 || len(c.Days) > 60 || len(c.ChatID) > 100 {
		fail(w, 400, "通知配置无效")
		return
	}
	for _, d := range c.Days {
		if d < 0 || d > 365 {
			fail(w, 400, "提醒天数 0–365")
			return
		}
	}
	if c.Enabled && (c.ChatID == "" || !regexp.MustCompile("^[0-9]+:[A-Za-z0-9_-]+$").MatchString(c.Token)) {
		fail(w, 400, "请输入有效 Bot Token 和 Chat ID")
		return
	}
	if c.Token != "" {
		b, e := a.seal(c.Token)
		if e != nil {
			a.dbErr(w, e)
			return
		}
		c.Token = base64.StdEncoding.EncodeToString(b)
	}
	if e := a.saveSetting("telegram", c); e != nil {
		a.dbErr(w, e)
		return
	}
	c.Configured = c.Token != ""
	c.Token = ""
	a.audit(r, "保存 Telegram 配置", "")
	reply(w, 200, c)
}
func (a *App) sendTelegram(c TelegramConfig, msg string) error {
	if a.demo {
		return errors.New("演示模式不发送外部消息")
	}
	if !regexp.MustCompile("^[0-9]+:[A-Za-z0-9_-]+$").MatchString(c.Token) || c.ChatID == "" {
		return errors.New("Telegram 未配置")
	}
	b, e := a.request("POST", "https://api.telegram.org/bot"+c.Token+"/sendMessage", "", M{"chat_id": c.ChatID, "text": msg})
	if e != nil {
		return e
	}
	var v struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal(b, &v) != nil || !v.OK {
		return errors.New("Telegram 返回失败")
	}
	return nil
}
func (a *App) testTelegram(w http.ResponseWriter, r *http.Request) {
	c := a.telegramConfig()
	if e := a.sendTelegram(c, "Domain Manager：Telegram 连接测试成功"); e != nil {
		fail(w, 422, e.Error())
		return
	}
	reply(w, 200, M{"ok": true})
}
func (a *App) runTelegram(w http.ResponseWriter, r *http.Request) {
	c := a.telegramConfig()
	if !c.Enabled {
		fail(w, 400, "请先启用 Telegram")
		return
	}
	go a.sendReminders(c)
	reply(w, 200, M{"ok": true})
}
func daysUntil(exp, now time.Time, loc *time.Location) int {
	e := exp.In(loc)
	n := now.In(loc)
	ed := time.Date(e.Year(), e.Month(), e.Day(), 0, 0, 0, 0, time.UTC)
	nd := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	return int(ed.Sub(nd).Hours() / 24)
}
func (a *App) sendReminders(c TelegramConfig) {
	if !c.Enabled || c.Token == "" || a.demo {
		return
	}
	max := 0
	for _, d := range c.Days {
		if d > max {
			max = d
		}
	}
	now := time.Now().In(a.loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, a.loc)
	rows, e := a.rows("SELECT d.id,d.domain_name,d.expires_at,a.name AS account_name,d.registrar FROM domains d JOIN accounts a ON a.id=d.account_id WHERE d.usage_status='active' AND d.expires_at>=? AND d.expires_at<?", start.UTC(), start.AddDate(0, 0, max+1).UTC())
	if e != nil {
		return
	}
	for _, r := range rows {
		exp, ok := r["expires_at"].(time.Time)
		if !ok {
			continue
		}
		days := daysUntil(exp, now, a.loc)
		threshold := 10000
		for _, d := range c.Days {
			if d >= days && d < threshold {
				threshold = d
			}
		}
		if threshold == 10000 {
			continue
		}
		key := digest(fmt.Sprintf("%v|%s|%d|%s", r["id"], exp.UTC().Format(time.RFC3339), threshold, c.ChatID))
		msg := fmt.Sprintf("⚠️ 域名到期提醒\n域名：%s\n注册商：%s\n账号：%s\n到期：%s\n剩余：%d 天", r["domain_name"], r["registrar"], r["account_name"], exp.In(a.loc).Format("2006-01-02"), days)
		var active int
		if a.db.QueryRow("SELECT COUNT(*) FROM domains WHERE id=? AND usage_status='active' AND expires_at=?", r["id"], exp.UTC()).Scan(&active) != nil || active != 1 {
			continue
		}
		res, e := a.db.Exec("INSERT IGNORE INTO notification_logs(dedup_key,domain_name,status,message) VALUES(?,?,'sending',?)", key, r["domain_name"], msg)
		if e != nil {
			continue
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			continue
		}
		st := "success"
		if e = a.sendTelegram(c, msg); e != nil {
			st = "failed"
			msg += "\n发送结果未确认：" + e.Error()
		}
		_, _ = a.db.Exec("UPDATE notification_logs SET status=?,message=? WHERE dedup_key=?", st, msg, key)
		time.Sleep(100 * time.Millisecond)
	}
}
func (a *App) notificationLogs(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "notification_logs", "id,domain_name,status,message,created_at", "1=1", nil)
}
