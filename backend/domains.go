package main

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const domainTable = "domains d JOIN accounts a ON a.id=d.account_id"
const domainCols = "d.id,d.domain_name,d.registrar,d.account_id,a.name AS account_name,d.status,d.usage_status,d.registered_at,d.expires_at,d.auto_renew,d.nameservers,d.remark,d.abandoned_at,d.abandoned_reason,d.last_sync_at"

func (a *App) expiresWhere(r *http.Request) (string, []any) {
	q := r.URL.Query()
	where := "1=1"
	args := []any{}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		where += " AND (d.domain_name LIKE ? OR d.remark LIKE ?)"
		args = append(args, "%"+v+"%", "%"+v+"%")
	}
	for _, k := range []string{"registrar", "account_id", "usage_status"} {
		if v := q.Get(k); v != "" {
			where += " AND d." + k + "=?"
			args = append(args, v)
		}
	}
	now := time.Now().UTC()
	switch q.Get("expiry") {
	case "soon":
		where += " AND d.expires_at>=? AND d.expires_at<=?"
		args = append(args, now, now.AddDate(0, 0, 30))
	case "expired":
		where += " AND d.expires_at<?"
		args = append(args, now)
	case "valid":
		where += " AND d.expires_at>?"
		args = append(args, now.AddDate(0, 0, 30))
	case "unknown":
		where += " AND d.expires_at IS NULL"
	}
	if v := q.Get("from"); v != "" {
		if t, e := time.ParseInLocation("2006-01-02", v, a.loc); e == nil {
			where += " AND d.expires_at>=?"
			args = append(args, t.UTC())
		}
	}
	if v := q.Get("to"); v != "" {
		if t, e := time.ParseInLocation("2006-01-02", v, a.loc); e == nil {
			where += " AND d.expires_at<?"
			args = append(args, t.AddDate(0, 0, 1).UTC())
		}
	}
	return where, args
}
func (a *App) domains(w http.ResponseWriter, r *http.Request) {
	where, args := a.expiresWhere(r)
	a.page(w, r, domainTable, domainCols, where, args)
}
func (a *App) domainDetail(w http.ResponseWriter, r *http.Request) {
	rows, e := a.rows("SELECT "+domainCols+" FROM "+domainTable+" WHERE d.id=?", id(r))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if len(rows) == 0 {
		fail(w, 404, "域名不存在")
		return
	}
	reply(w, 200, rows[0])
}

type UsageInput struct {
	Usage  string  `json:"usage_status"`
	Reason string  `json:"abandoned_reason"`
	Remark string  `json:"remark"`
	IDs    []int64 `json:"ids"`
}

func validUsage(p UsageInput) bool {
	return (p.Usage == "active" || p.Usage == "abandoned") && len(p.Reason) <= 500 && len(p.Remark) <= 500
}
func (a *App) updateDomain(w http.ResponseWriter, r *http.Request) {
	var p UsageInput
	if !bind(w, r, &p) {
		return
	}
	if !validUsage(p) {
		fail(w, 400, "使用状态或备注无效")
		return
	}
	if a.exec(w, "UPDATE domains SET usage_status=?,remark=?,abandoned_reason=IF(?='abandoned',?,''),abandoned_at=IF(?='abandoned',COALESCE(abandoned_at,UTC_TIMESTAMP()),NULL) WHERE id=?", p.Usage, p.Remark, p.Usage, p.Reason, p.Usage, id(r)) {
		a.audit(r, "编辑域名", fmt.Sprint(id(r)))
	}
}
func (a *App) bulkUsage(w http.ResponseWriter, r *http.Request) {
	var p UsageInput
	if !bind(w, r, &p) {
		return
	}
	if !validUsage(p) || len(p.IDs) == 0 || len(p.IDs) > 200 {
		fail(w, 400, "请选择 1–200 个域名及有效状态")
		return
	}
	args := []any{p.Usage, p.Usage, p.Reason, p.Usage}
	for _, n := range p.IDs {
		args = append(args, n)
	}
	if a.exec(w, "UPDATE domains SET usage_status=?,abandoned_reason=IF(?='abandoned',?,''),abandoned_at=IF(?='abandoned',COALESCE(abandoned_at,UTC_TIMESTAMP()),NULL) WHERE id IN("+strings.TrimSuffix(strings.Repeat("?,", len(p.IDs)), ",")+")", args...) {
		a.audit(r, "批量修改使用状态", fmt.Sprintf("%v %s", p.IDs, p.Usage))
	}
}
func csvSafe(v any) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if strings.HasPrefix(s, "=") || strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "@") || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") {
		return "'" + s
	}
	return s
}
func (a *App) exportDomains(w http.ResponseWriter, r *http.Request) {
	where, args := a.expiresWhere(r)
	rows, e := a.rows("SELECT "+domainCols+" FROM "+domainTable+" WHERE "+where+" ORDER BY d.id DESC LIMIT 100000", args...)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=domains.csv")
	_, _ = w.Write([]byte{0xef, 0xbb, 0xbf})
	c := csv.NewWriter(w)
	_ = c.Write([]string{"域名", "注册商", "账号", "注册状态", "使用状态", "注册时间", "到期时间", "自动续费", "备注"})
	for _, v := range rows {
		_ = c.Write([]string{csvSafe(v["domain_name"]), csvSafe(v["registrar"]), csvSafe(v["account_name"]), csvSafe(v["status"]), csvSafe(v["usage_status"]), csvSafe(v["registered_at"]), csvSafe(v["expires_at"]), csvSafe(v["auto_renew"]), csvSafe(v["remark"])})
	}
	c.Flush()
}
func (a *App) dashboard(w http.ResponseWriter, r *http.Request) {
	var total, active, abandoned, soon, expired int
	now := time.Now().UTC()
	e := a.db.QueryRow("SELECT COUNT(*),COALESCE(SUM(usage_status='active'),0),COALESCE(SUM(usage_status='abandoned'),0),COALESCE(SUM(usage_status='active' AND expires_at>=? AND expires_at<=?),0),COALESCE(SUM(expires_at<?),0) FROM domains", now, now.AddDate(0, 0, 30), now).Scan(&total, &active, &abandoned, &soon, &expired)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	providers, e := a.rows("SELECT registrar,COUNT(*) AS count FROM domains GROUP BY registrar")
	if e != nil {
		a.dbErr(w, e)
		return
	}
	trend, _ := a.rows("SELECT DATE(created_at) AS day,COUNT(*) AS count FROM domains WHERE created_at>=UTC_DATE()-INTERVAL 29 DAY GROUP BY DATE(created_at) ORDER BY day")
	runs := []M{}
	u := r.Context().Value(userKey{}).(User)
	if permitted(u, "sync", false) {
		runs, _ = a.rows("SELECT s.id,a.name,s.status,s.created_at,s.added,s.updated FROM sync_runs s JOIN accounts a ON a.id=s.account_id ORDER BY s.id DESC LIMIT 6")
	}
	var queued int
	if permitted(u, "purchase", false) {
		_ = a.db.QueryRow("SELECT COUNT(*) FROM purchase_tasks WHERE status IN('queued','running','review')").Scan(&queued)
	}
	reply(w, 200, M{"total": total, "active": active, "abandoned": abandoned, "soon": soon, "expired": expired, "providers": providers, "trend": trend, "runs": runs, "queued": queued})
}

type Domain struct {
	Name                string
	Status              string
	Registered, Expires *time.Time
	AutoRenew           *bool
	Nameservers         []string
}

func (a *App) upsertDomain(ac Account, d Domain) (string, error) {
	name, e := normalizeDomain(d.Name)
	if e != nil {
		return "", e
	}
	ns, _ := json.Marshal(d.Nameservers)
	if d.Status == "" {
		d.Status = "unknown"
	}
	tx, e := a.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	var oldAccount int64
	var reg, status string
	var registered, expires sql.NullTime
	var renew sql.NullBool
	var oldNS sql.NullString
	e = tx.QueryRow("SELECT account_id,registrar,status,registered_at,expires_at,auto_renew,nameservers FROM domains WHERE domain_name=? FOR UPDATE", name).Scan(&oldAccount, &reg, &status, &registered, &expires, &renew, &oldNS)
	result := "unchanged"
	if e == sql.ErrNoRows {
		_, e = tx.Exec("INSERT INTO domains(domain_name,account_id,registrar,status,registered_at,expires_at,auto_renew,nameservers,last_sync_at) VALUES(?,?,?,?,?,?,?,?,UTC_TIMESTAMP())", name, ac.ID, ac.Registrar, d.Status, d.Registered, d.Expires, d.AutoRenew, string(ns))
		result = "added"
	} else if e == nil {
		// Do not overwrite ownership from overlapping provider accounts automatically.
		if oldAccount != ac.ID {
			return "", &ownershipConflict{Domain: name, OwnerID: oldAccount, Registrar: reg}
		}
		if status != d.Status || !sameTime(registered, d.Registered) || !sameTime(expires, d.Expires) || !sameBool(renew, d.AutoRenew) || (d.Nameservers != nil && oldNS.String != string(ns)) {
			_, e = tx.Exec("UPDATE domains SET status=?,registered_at=COALESCE(?,registered_at),expires_at=COALESCE(?,expires_at),auto_renew=COALESCE(?,auto_renew),nameservers=COALESCE(?,nameservers),last_sync_at=UTC_TIMESTAMP() WHERE domain_name=?", d.Status, d.Registered, d.Expires, d.AutoRenew, nullableNS(d.Nameservers, ns), name)
			result = "updated"
		} else {
			_, e = tx.Exec("UPDATE domains SET last_sync_at=UTC_TIMESTAMP() WHERE domain_name=?", name)
		}
	}
	if e != nil {
		return "", e
	}
	_, e = tx.Exec("INSERT INTO domain_history(domain_name,status,permanent_skip,reason,account_id) VALUES(?,'purchased',1,'注册商确认已持有',?) ON DUPLICATE KEY UPDATE status='purchased',permanent_skip=1,account_id=VALUES(account_id),reason=VALUES(reason)", name, ac.ID)
	if e != nil {
		return "", e
	}
	return result, tx.Commit()
}
func nullableNS(v []string, b []byte) any {
	if v == nil {
		return nil
	}
	return string(b)
}
func sameTime(old sql.NullTime, v *time.Time) bool {
	return v == nil || (old.Valid && old.Time.Equal(*v))
}
func sameBool(old sql.NullBool, v *bool) bool { return v == nil || (old.Valid && old.Bool == *v) }
