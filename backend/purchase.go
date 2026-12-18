package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"time"
)

var domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func normalizeDomain(s string) (string, error) {
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
	parts := strings.Split(s, ".")
	if len(s) > 253 || len(parts) < 2 {
		return "", errors.New("域名格式无效")
	}
	for _, p := range parts {
		if !domainLabel.MatchString(p) {
			return "", errors.New("域名格式无效（仅 ASCII/Punycode）")
		}
	}
	return s, nil
}
func combine(a, b []string, limit int) []string {
	out := []string{}
	for _, x := range a {
		for _, y := range b {
			if len(x)+len(y) <= 63 {
				out = append(out, x+y)
				if len(out) >= limit {
					return out
				}
			}
		}
	}
	return out
}
func expand(re *syntax.Regexp, limit int) ([]string, error) {
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginText, syntax.OpEndText:
		return []string{""}, nil
	case syntax.OpLiteral:
		return []string{string(re.Rune)}, nil
	case syntax.OpCharClass:
		out := []string{}
		for i := 0; i < len(re.Rune); i += 2 {
			if re.Rune[i] < 32 || re.Rune[i+1] > 126 {
				return nil, errors.New("字符集仅支持 ASCII 可打印字符")
			}
			for c := re.Rune[i]; c <= re.Rune[i+1]; c++ {
				out = append(out, string(c))
				if len(out) >= limit {
					return out, nil
				}
			}
		}
		return out, nil
	case syntax.OpCapture:
		return expand(re.Sub[0], limit)
	case syntax.OpConcat:
		out := []string{""}
		for _, s := range re.Sub {
			v, e := expand(s, limit)
			if e != nil {
				return nil, e
			}
			out = combine(out, v, limit)
		}
		return out, nil
	case syntax.OpAlternate:
		out := []string{}
		for _, s := range re.Sub {
			v, e := expand(s, limit)
			if e != nil {
				return nil, e
			}
			out = append(out, v...)
			if len(out) >= limit {
				return out[:limit], nil
			}
		}
		return out, nil
	case syntax.OpQuest, syntax.OpRepeat:
		min, max := re.Min, re.Max
		if re.Op == syntax.OpQuest {
			min, max = 0, 1
		}
		if min < 0 || max < min || max > 63 {
			return nil, errors.New("正则必须使用有限重复 {n} 或 {n,m}，上限 63")
		}
		v, e := expand(re.Sub[0], limit)
		if e != nil {
			return nil, e
		}
		out := []string{}
		step := []string{""}
		for i := 0; i <= max; i++ {
			if i >= min {
				out = append(out, step...)
				if len(out) >= limit {
					return out[:limit], nil
				}
			}
			step = combine(step, v, limit)
		}
		return out, nil
	}
	return nil, errors.New("仅支持有限正则：字母数字、字符集、分组、或、有限重复；不支持 +、*、任意字符")
}
func generate(pattern, suffix string, limit int) ([]string, error) {
	if len(pattern) > 255 || len(suffix) > 80 || limit < 1 || limit > 100000 {
		return nil, errors.New("表达式或数量超限")
	}
	re, e := syntax.Parse(pattern, syntax.Perl)
	if e != nil {
		return nil, errors.New("正则表达式无效")
	}
	v, e := expand(re, limit)
	if e != nil {
		return nil, e
	}
	suffix = "." + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(suffix)), ".")
	out := []string{}
	seen := map[string]bool{}
	for _, s := range v {
		n, e := normalizeDomain(s + suffix)
		if e != nil {
			continue
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("正则没有生成有效域名")
	}
	return out, nil
}

func (a *App) history(w http.ResponseWriter, r *http.Request) {
	where := "1=1"
	args := []any{}
	if q := r.URL.Query().Get("q"); q != "" {
		where += " AND domain_name LIKE ?"
		args = append(args, "%"+q+"%")
	}
	if status := r.URL.Query().Get("status"); status != "" {
		where += " AND status=?"
		args = append(args, status)
	}
	page := intq(r, "page", 1, 1, 100000)
	size := intq(r, "size", 20, 1, 200)
	var total int
	if e := a.db.QueryRow("SELECT COUNT(*) FROM domain_history WHERE "+where, args...).Scan(&total); e != nil {
		a.dbErr(w, e)
		return
	}
	rows, e := a.rows("SELECT h.*,a.name AS account_name FROM domain_history h LEFT JOIN accounts a ON a.id=h.account_id WHERE "+strings.ReplaceAll(where, "status=?", "h.status=?")+" ORDER BY h.checked_at DESC LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	reply(w, 200, M{"items": rows, "total": total})
}
func (a *App) unskip(w http.ResponseWriter, r *http.Request) {
	var p struct{ Name string }
	if !bind(w, r, &p) {
		return
	}
	if a.exec(w, "UPDATE domain_history SET permanent_skip=0 WHERE domain_name=? AND status IN('unavailable','unsupported')", p.Name) {
		a.audit(r, "解除历史跳过", p.Name)
	}
}
func (a *App) skip(name string) (bool, string, error) {
	var n int
	e := a.db.QueryRow("SELECT (EXISTS(SELECT 1 FROM domains WHERE domain_name=?) OR EXISTS(SELECT 1 FROM domain_history WHERE domain_name=? AND permanent_skip=1) OR EXISTS(SELECT 1 FROM purchase_items WHERE domain_name=? AND status IN('submitted','review')))", name, name, name).Scan(&n)
	return n != 0, "历史已购买、不可购买或有待核实注册", e
}
func (a *App) record(name, status, reason string, ac int64, price *int64, skip bool) error {
	_, e := a.db.Exec("INSERT INTO domain_history(domain_name,status,permanent_skip,reason,account_id,price_cents,checked_at) VALUES(?,?,?,?,?,?,UTC_TIMESTAMP()) ON DUPLICATE KEY UPDATE status=IF(status='purchased','purchased',VALUES(status)),permanent_skip=IF(status='purchased',1,VALUES(permanent_skip)),reason=IF(status='purchased',reason,VALUES(reason)),account_id=IF(status='purchased',account_id,VALUES(account_id)),price_cents=IF(status='purchased',price_cents,VALUES(price_cents)),checked_at=UTC_TIMESTAMP()", name, status, skip, reason, ac, price)
	return e
}
func priceCents(r CheckResult) (int64, error) {
	if r.Pricing.Currency != "USD" || !strings.EqualFold(r.Tier, "standard") || r.Pricing.Cost == "" {
		return 0, errors.New("价格或币种未知/非标准域名")
	}
	p := strings.Split(r.Pricing.Cost, ".")
	if len(p) > 2 || !regexp.MustCompile("^[0-9]+$").MatchString(p[0]) {
		return 0, errors.New("价格无效")
	}
	d, e := strconv.ParseInt(p[0], 10, 64)
	if e != nil || d > 1000000 {
		return 0, errors.New("价格超限")
	}
	c := int64(0)
	if len(p) == 2 {
		if len(p[1]) > 2 || len(p[1]) == 0 {
			return 0, errors.New("价格精度不支持")
		}
		c, e = strconv.ParseInt(p[1]+strings.Repeat("0", 2-len(p[1])), 10, 64)
		if e != nil || c < 0 {
			return 0, errors.New("价格无效")
		}
	}
	if d*100+c <= 0 {
		return 0, errors.New("价格必须大于零")
	}
	return d*100 + c, nil
}

type PurchaseInput struct {
	Name            string
	Mode            string
	AccountID       int64 `json:"account_id"`
	PatternID       int64 `json:"pattern_id"`
	Domains         string
	CandidateLimit  int   `json:"candidate_limit"`
	Target          int   `json:"target_count"`
	MaxPrice        int64 `json:"max_price_cents"`
	Budget          int64 `json:"budget_cents"`
	Dry             bool  `json:"dry_run"`
	Confirm         bool
	Approved        []Approved
	AutoScan        bool   `json:"auto_scan"`
	Simulate        bool   `json:"simulate"`
	Prefix          string `json:"prefix"`
	AutoRenew       bool   `json:"auto_renew"`
	CheckInterval   int    `json:"check_interval"`
	SuccessInterval int    `json:"success_interval"`
}
type Approved struct {
	Name  string
	Price int64 `json:"price_cents"`
}

func (a *App) candidates(p PurchaseInput) ([]string, error) {
	var rule *Pattern
	if p.Mode == "regex" {
		v, e := a.loadRule(p.PatternID)
		if e != nil {
			return nil, e
		}
		rule = &v
	}
	return a.candidatesForRule(p, rule)
}
func (a *App) candidatesForRule(p PurchaseInput, rule *Pattern) ([]string, error) {
	switch p.Mode {
	case "regex":
		if rule == nil {
			return nil, errors.New("请选择生成规则")
		}
		all, e := generateRule(*rule, p.Prefix, 100000)
		if e != nil {
			return nil, e
		}
		limit := p.CandidateLimit
		if limit < 1 || limit > 2000 {
			limit = 200
		}
		out := []string{}
		for start := 0; start < len(all) && len(out) < limit; start += 500 {
			end := start + 500
			if end > len(all) {
				end = len(all)
			}
			chunk := all[start:end]
			marks := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
			args := []any{}
			for j := 0; j < 3; j++ {
				for _, name := range chunk {
					args = append(args, name)
				}
			}
			rs, e := a.rows("SELECT domain_name FROM domains WHERE domain_name IN("+marks+") UNION SELECT domain_name FROM domain_history WHERE permanent_skip=1 AND domain_name IN("+marks+") UNION SELECT domain_name FROM purchase_items WHERE status IN('submitted','review') AND domain_name IN("+marks+")", args...)
			if e != nil {
				return nil, e
			}
			blocked := map[string]bool{}
			for _, row := range rs {
				blocked[fmt.Sprint(row["domain_name"])] = true
			}
			for _, name := range chunk {
				if !blocked[name] {
					out = append(out, name)
					if len(out) >= limit {
						break
					}
				}
			}
		}
		return out, nil
	case "single", "batch":
		names := strings.FieldsFunc(p.Domains, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' || r == ' ' || r == '\t' })
		if len(names) == 0 || len(names) > 2000 || (p.Mode == "single" && len(names) != 1) {
			return nil, errors.New("请输入有效数量的域名（最多 2000）")
		}
		out := []string{}
		seen := map[string]bool{}
		for _, n := range names {
			n, e := normalizeDomain(n)
			if e != nil {
				return nil, e
			}
			if !seen[n] {
				out = append(out, n)
				seen[n] = true
			}
		}
		return out, nil
	}
	return nil, errors.New("购买模式无效")
}
func (a *App) validPurchase(p PurchaseInput) (Account, error) {
	ac, e := a.getAccount(p.AccountID)
	if e != nil || !ac.Enabled || ac.Registrar != "cloudflare" {
		return ac, errors.New("请选择启用的 Cloudflare 账号")
	}
	if !p.Dry && !ac.Purchase {
		return ac, errors.New("账号没有购买权限")
	}
	if p.Mode != "single" && p.Mode != "batch" && p.Mode != "regex" {
		return ac, errors.New("购买模式无效")
	}
	if p.Mode == "single" && p.Target != 1 {
		return ac, errors.New("单个购买目标必须为 1")
	}
	if p.Simulate && (!a.demo || p.Dry || !p.AutoScan) {
		return ac, errors.New("仅演示环境可创建模拟自动购买任务")
	}
	if p.CheckInterval < 0 || p.CheckInterval > 300 || p.SuccessInterval < 0 || p.SuccessInterval > 600 {
		return ac, errors.New("执行间隔超出范围")
	}
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 100 || p.Target < 1 || p.Target > 500 || p.MaxPrice < 1 || p.MaxPrice > 10000000 || p.Budget < 1 || p.Budget > 100000000 {
		return ac, errors.New("任务名称、数量、价格或预算不合法")
	}
	return ac, nil
}

// Local candidate preview never invokes a registrar and never charges.
func (a *App) candidatePreview(w http.ResponseWriter, r *http.Request) {
	var p PurchaseInput
	if !bind(w, r, &p) {
		return
	}
	p.Dry = true
	p.Simulate = false
	if _, e := a.validPurchase(p); e != nil {
		fail(w, 400, e.Error())
		return
	}
	names, e := a.candidates(p)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	total := len(names)
	if total > 20 {
		names = names[:20]
	}
	reply(w, 200, M{"items": names, "total": total})
}
func (a *App) preview(w http.ResponseWriter, r *http.Request) {
	var p PurchaseInput
	if !bind(w, r, &p) {
		return
	}
	p.Dry = true
	p.Simulate = false
	ac, e := a.validPurchase(p)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	names, e := a.candidates(p)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if len(names) > 40 {
		names = names[:40]
	}
	out := []M{}
	checkNames := []string{}
	for _, n := range names {
		sk, reason, e := a.skip(n)
		if e != nil {
			a.dbErr(w, e)
			return
		}
		if sk {
			out = append(out, M{"name": n, "status": "skipped", "reason": reason})
		} else {
			checkNames = append(checkNames, n)
		}
	}
	for i := 0; i < len(checkNames); i += 20 {
		end := i + 20
		if end > len(checkNames) {
			end = len(checkNames)
		}
		v, e := a.check(ac, checkNames[i:end])
		if e != nil {
			fail(w, 422, e.Error())
			return
		}
		for _, n := range checkNames[i:end] {
			cr, ok := v[n]
			if !ok {
				out = append(out, M{"name": n, "status": "error", "reason": "API 未返回域名"})
				continue
			}
			status, reason, price, skip := classify(cr)
			if e = a.record(n, status, reason, ac.ID, price, skip); e != nil {
				a.dbErr(w, e)
				return
			}
			out = append(out, M{"name": n, "status": status, "reason": reason, "price_cents": price})
		}
	}
	reply(w, 200, M{"items": out, "limit": 40})
}
func classify(r CheckResult) (string, string, *int64, bool) {
	if !r.Registrable {
		switch r.Reason {
		case "domain_unavailable":
			return "unavailable", r.Reason, nil, true
		case "extension_not_supported_via_api", "extension_not_supported", "extension_disallows_registration", "domain_premium":
			return "unsupported", r.Reason, nil, true
		default:
			return "error", "未知不可注册原因", nil, false
		}
	}
	p, e := priceCents(r)
	if e != nil {
		return "unsupported", e.Error(), nil, false
	}
	return "available", "", &p, false
}
func (a *App) createPurchase(w http.ResponseWriter, r *http.Request) {
	var p PurchaseInput
	if !bind(w, r, &p) {
		return
	}
	ac, e := a.validPurchase(p)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if p.CheckInterval == 0 {
		p.CheckInterval = 2
	}
	if p.SuccessInterval == 0 {
		p.SuccessInterval = 10
	}
	if !p.Dry && (!p.Confirm || (!p.Simulate && (!a.live || a.demo))) {
		fail(w, 403, "真实购买未启用或未确认")
		return
	}
	names := []string{}
	quotes := map[string]int64{}
	var snapshot any
	if p.Dry || p.AutoScan {
		var rule *Pattern
		if p.Mode == "regex" {
			v, e := a.loadRule(p.PatternID)
			if e != nil {
				fail(w, 400, e.Error())
				return
			}
			rule = &v
			b, _ := json.Marshal(v)
			snapshot = string(b)
		}
		names, e = a.candidatesForRule(p, rule)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
	} else {
		if len(p.Approved) == 0 || len(p.Approved) > p.Target {
			fail(w, 400, "请先获取可注册域名及报价并确认")
			return
		}
		var sum int64
		for _, d := range p.Approved {
			n, e := normalizeDomain(d.Name)
			if e != nil || d.Price <= 0 || d.Price > p.MaxPrice {
				fail(w, 400, "候选域名或价格无效")
				return
			}
			if _, ok := quotes[n]; ok {
				continue
			}
			names = append(names, n)
			quotes[n] = d.Price
			sum += d.Price
		}
		if sum > p.Budget {
			fail(w, 400, "确认金额超过预算")
			return
		}
	}
	if len(names) == 0 {
		fail(w, 400, "没有剩余候选域名")
		return
	}
	p.Prefix = strings.ToLower(strings.TrimSpace(p.Prefix))
	if len(p.Prefix) > 63 {
		fail(w, 400, "前缀过长")
		return
	}

	tx, e := a.db.Begin()
	if e != nil {
		a.dbErr(w, e)
		return
	}
	defer tx.Rollback()
	u := r.Context().Value(userKey{}).(User)
	res, e := tx.Exec("INSERT INTO purchase_tasks(name,mode,account_id,pattern_id,target_count,max_price_cents,budget_cents,dry_run,total,created_by,auto_scan,simulate,prefix,rule_snapshot,auto_renew,check_interval,success_interval) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", p.Name, p.Mode, ac.ID, p.PatternID, p.Target, p.MaxPrice, p.Budget, p.Dry, len(names), u.ID, p.AutoScan, p.Simulate, p.Prefix, snapshot, p.AutoRenew, p.CheckInterval, p.SuccessInterval)
	if e != nil {
		a.dbErr(w, e)
		return
	}
	tid, _ := res.LastInsertId()
	for _, n := range names {
		var quote any
		if !p.Dry && !p.AutoScan {
			quote = quotes[n]
		}
		if _, e = tx.Exec("INSERT INTO purchase_items(task_id,domain_name,quoted_cents) VALUES(?,?,?)", tid, n, quote); e != nil {
			a.dbErr(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		a.dbErr(w, e)
		return
	}
	a.audit(r, "创建购买任务", fmt.Sprint(tid))
	reply(w, 201, M{"id": tid})
}
func (a *App) purchaseTasks(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "purchase_tasks t JOIN accounts a ON a.id=t.account_id", "t.*,a.name AS account_name", "1=1", nil)
}
func (a *App) purchaseDetail(w http.ResponseWriter, r *http.Request) {
	t, e := a.rows("SELECT t.*,a.name AS account_name FROM purchase_tasks t JOIN accounts a ON a.id=t.account_id WHERE t.id=?", id(r))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	if len(t) == 0 {
		fail(w, 404, "任务不存在")
		return
	}
	items, e := a.rows("SELECT * FROM purchase_items WHERE task_id=? ORDER BY id", id(r))
	if e != nil {
		a.dbErr(w, e)
		return
	}
	reply(w, 200, M{"task": t[0], "items": items})
}
func (a *App) purchaseAction(w http.ResponseWriter, r *http.Request) {
	tid := id(r)
	act := r.PathValue("action")
	switch act {
	case "pause":
		a.exec(w, "UPDATE purchase_tasks SET status='paused' WHERE id=? AND status IN('queued','running')", tid)
	case "resume":
		if !a.mayRunPurchase(tid) {
			fail(w, 403, "任务创建者已失去购买操作权限，请恢复权限或创建新任务")
			return
		}
		a.exec(w, "UPDATE purchase_tasks SET status='queued',message='' WHERE id=? AND status='paused'", tid)
	case "cancel":
		a.exec(w, "UPDATE purchase_tasks SET status='cancelled',finished_at=UTC_TIMESTAMP() WHERE id=? AND status IN('queued','running','paused')", tid)
	case "reconcile":
		a.work.Lock()
		defer a.work.Unlock()
		e := a.reconcile(tid)
		if e != nil {
			fail(w, 422, e.Error())
			return
		}
		reply(w, 200, M{"ok": true})
	default:
		fail(w, 400, "操作无效")
		return
	}
	a.audit(r, "购买任务 "+act, fmt.Sprint(tid))
}

type task struct {
	id, account, budget, max, spent int64
	target, success                 int
	dry, auto, simulate, renew      bool
	checkDelay, successDelay        int
	status                          string
}

func (a *App) loadTask(id int64) (task, error) {
	var t task
	// Read counters from durable item state, not cached display counters, before authorizing spending.
	e := a.db.QueryRow("SELECT t.id,t.account_id,t.budget_cents,t.max_price_cents,COALESCE((SELECT SUM(i.price_cents) FROM purchase_items i WHERE i.task_id=t.id AND i.status='purchased'),0),t.target_count,(SELECT COUNT(*) FROM purchase_items i WHERE i.task_id=t.id AND i.status='purchased'),t.dry_run,t.status,t.auto_scan,t.simulate,t.auto_renew,t.check_interval,t.success_interval FROM purchase_tasks t WHERE t.id=?", id).Scan(&t.id, &t.account, &t.budget, &t.max, &t.spent, &t.target, &t.success, &t.dry, &t.status, &t.auto, &t.simulate, &t.renew, &t.checkDelay, &t.successDelay)
	return t, e
}
func (a *App) item(i int64, status, reason string, price any) error {
	_, e := a.db.Exec("UPDATE purchase_items SET status=?,reason=?,price_cents=COALESCE(?,price_cents) WHERE id=?", status, reason, price, i)
	return e
}
func (a *App) refreshTask(id int64) {
	_, _ = a.db.Exec("UPDATE purchase_tasks t SET success_count=(SELECT COUNT(*) FROM purchase_items WHERE task_id=t.id AND status IN('purchased','available')),skipped_count=(SELECT COUNT(*) FROM purchase_items WHERE task_id=t.id AND status IN('skipped','unavailable','unsupported','over_budget','not_run')),failed_count=(SELECT COUNT(*) FROM purchase_items WHERE task_id=t.id AND status IN('error','failed')),spent_cents=COALESCE((SELECT SUM(price_cents) FROM purchase_items WHERE task_id=t.id AND status='purchased'),0) WHERE id=?", id)
}

var errTaskStopped = errors.New("任务已暂停或停止")

func (a *App) taskRunning(id int64) bool {
	var status string
	e := a.db.QueryRow("SELECT status FROM purchase_tasks WHERE id=?", id).Scan(&status)
	return e == nil && status == "running"
}
func (a *App) waitTask(id int64, d time.Duration) bool {
	until := time.Now().Add(d)
	for time.Now().Before(until) {
		if !a.taskRunning(id) {
			return false
		}
		remaining := time.Until(until)
		if remaining > time.Second {
			remaining = time.Second
		}
		if remaining > 0 {
			time.Sleep(remaining)
		}
	}
	return a.taskRunning(id)
}
func (a *App) finishPurchase(id int64, message string) {
	tx, e := a.db.Begin()
	if e != nil {
		return
	}
	defer tx.Rollback()
	r, e := tx.Exec("UPDATE purchase_tasks SET status='completed',message=?,finished_at=UTC_TIMESTAMP() WHERE id=? AND status='running'", message, id)
	if e != nil {
		return
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return
	}
	if _, e = tx.Exec("UPDATE purchase_items SET status='not_run',reason=? WHERE task_id=? AND status='pending'", message, id); e != nil {
		return
	}
	if tx.Commit() == nil {
		a.refreshTask(id)
	}
}
func (a *App) reviewTask(tid int64, msg string) {
	_, _ = a.db.Exec("UPDATE purchase_tasks SET status='review',message=? WHERE id=?", msg, tid)
}
func (a *App) processPurchase(tid int64) {
	a.work.Lock()
	defer a.work.Unlock()
	t, e := a.loadTask(tid)
	if e != nil || t.status != "queued" {
		return
	}
	res, e := a.db.Exec("UPDATE purchase_tasks SET status='running' WHERE id=? AND status='queued'", tid)
	if e != nil {
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return
	}
	lastCheck := time.Time{}
	var delayAfterSuccess time.Duration
	for {
		t, e = a.loadTask(tid)
		if e != nil || t.status != "running" {
			return
		}
		if !a.mayRunPurchase(tid) {
			a.pauseError(tid, "任务创建者已失去购买操作权限")
			return
		}
		var inflight int
		if e = a.db.QueryRow("SELECT COUNT(*) FROM purchase_items WHERE task_id=? AND status IN('submitted','review')", tid).Scan(&inflight); e != nil {
			a.pauseError(tid, "待核实记录读取失败")
			return
		}
		if inflight != 0 {
			a.reviewTask(tid, "存在待核实注册，不会继续扣费")
			return
		}
		if !t.dry && t.success >= t.target {
			a.finishPurchase(tid, fmt.Sprintf("已达目标：成功 %d/%d", t.success, t.target))
			return
		}
		if !t.dry && t.spent >= t.budget {
			a.finishPurchase(tid, "任务预算已用完")
			return
		}
		ac, e := a.getAccount(t.account)
		if e != nil || !ac.Enabled || (!t.dry && (!ac.Purchase || (!t.simulate && (!a.live || a.demo)) || (t.simulate && !a.demo))) {
			a.pauseError(tid, "账号不可用或购买未启用")
			return
		}
		if delayAfterSuccess > 0 {
			if !a.waitTask(tid, delayAfterSuccess) {
				return
			}
			delayAfterSuccess = 0
		}
		var iid int64
		var name string
		var quote sql.NullInt64
		e = a.db.QueryRow("SELECT id,domain_name,quoted_cents FROM purchase_items WHERE task_id=? AND status='pending' ORDER BY id LIMIT 1", tid).Scan(&iid, &name, &quote)
		if e == sql.ErrNoRows {
			msg := "候选扫描完成"
			if !t.dry {
				msg = fmt.Sprintf("候选已扫描完，成功 %d/%d", t.success, t.target)
			}
			a.finishPurchase(tid, msg)
			return
		}
		if e != nil {
			a.pauseError(tid, "读取任务明细失败")
			return
		}
		save := func(status, reason string, price any) bool {
			if a.item(iid, status, reason, price) != nil {
				a.pauseError(tid, "任务明细保存失败")
				return false
			}
			a.refreshTask(tid)
			return true
		}
		skip, reason, e := a.skip(name)
		if e != nil {
			a.pauseError(tid, "历史检查失败")
			return
		}
		if skip {
			if !save("skipped", reason, nil) {
				return
			}
			continue
		}
		// Keep sequential checks separated, matching the supplied script. History skips use no API calls.
		wait := time.Until(lastCheck.Add(time.Duration(t.checkDelay) * time.Second))
		if wait > 0 && !a.waitTask(tid, wait) {
			return
		}
		if !a.taskRunning(tid) {
			return
		}
		result, e := readWith429Retry(func() (map[string]CheckResult, error) { lastCheck = time.Now(); return a.check(ac, []string{name}) }, func(delay time.Duration, attempt int) bool {
			_, _ = a.db.Exec("UPDATE purchase_tasks SET message=? WHERE id=? AND status='running'", fmt.Sprintf("查询限流：等待 %s 后重试（%d/4）", delay, attempt), tid)
			return a.waitTask(tid, delay)
		})
		if e != nil {
			if errors.Is(e, errTaskStopped) {
				return
			}
			// Leave the candidate retryable on resume (not permanent skip).
			_ = a.record(name, "error", e.Error(), ac.ID, nil, false)
			_, _ = a.db.Exec("UPDATE purchase_items SET reason=? WHERE id=? AND status='pending'", e.Error(), iid)
			a.pauseError(tid, e.Error())
			return
		}
		_, _ = a.db.Exec("UPDATE purchase_tasks SET message='' WHERE id=? AND status='running'", tid)
		cr, ok := result[name]
		if !ok {
			a.pauseError(tid, "API 未返回当前域名")
			return
		}
		status, reason, price, permanent := classify(cr)
		if e = a.record(name, status, reason, ac.ID, price, permanent); e != nil {
			a.pauseError(tid, "历史记录保存失败")
			return
		}
		if status == "error" {
			_, _ = a.db.Exec("UPDATE purchase_items SET reason=? WHERE id=?", reason, iid)
			a.pauseError(tid, reason)
			return
		}
		if status != "available" {
			if !save(status, reason, price) {
				return
			}
			continue
		}
		if t.dry {
			if !save("available", "仅查询，未购买", price) {
				return
			}
			continue
		}
		var dailyCount int
		var dailySpent int64
		start := time.Now().In(a.loc)
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, a.loc).UTC()
		e = a.db.QueryRow("SELECT COUNT(*),COALESCE(SUM(i.price_cents),0) FROM purchase_items i JOIN purchase_tasks t ON i.task_id=t.id WHERE t.account_id=? AND i.status IN('purchased','submitted','review') AND (i.updated_at>=? OR i.status IN('submitted','review'))", ac.ID, start).Scan(&dailyCount, &dailySpent)
		if e != nil {
			a.pauseError(tid, "预算校验失败")
			return
		}
		if dailyCount >= ac.DailyLimit || dailySpent >= ac.DailyBudget {
			a.finishPurchase(tid, "账号每日购买额度已用完")
			return
		}
		if price == nil || (!t.auto && (!quote.Valid || *price > quote.Int64)) || *price > t.max || *price+t.spent > t.budget || *price+dailySpent > ac.DailyBudget {
			if !save("over_budget", "价格或预算/账号额度超限", price) {
				return
			}
			continue
		}
		// Re-read current account flags before irreversible dispatch.
		fresh, e := a.getAccount(ac.ID)
		if e != nil || !fresh.Enabled || !fresh.Purchase || fresh.DailyLimit <= dailyCount || fresh.DailyBudget < dailySpent+*price {
			a.pauseError(tid, "账号配置或额度已变化")
			return
		}
		if !a.mayRunPurchase(tid) {
			a.pauseError(tid, "任务创建者已失去购买操作权限")
			return
		}
		// A pre-dispatch durable submitted marker prevents a repeated charge after interruption.
		res, e = a.db.Exec("UPDATE purchase_items i JOIN purchase_tasks t ON t.id=i.task_id SET i.status='submitted',i.reason='已提交，等待注册结果',i.price_cents=? WHERE i.id=? AND i.status='pending' AND t.status='running'", *price, iid)
		if e != nil {
			a.pauseError(tid, "提交状态保存失败")
			return
		}
		n, _ = res.RowsAffected()
		if n != 1 {
			return
		}
		if t.simulate {
			// Only demo databases can take this branch. There is no external POST.
			now := time.Now().UTC()
			exp := now.AddDate(1, 0, 0)
			renew := t.renew
			if _, e = a.upsertDomain(ac, Domain{Name: name, Status: "active", Registered: &now, Expires: &exp, AutoRenew: &renew}); e == nil {
				e = a.item(iid, "purchased", "演示模拟成功（未实际扣费）", price)
			}
			if e != nil {
				a.reviewTask(tid, "模拟记录写入异常")
				return
			}
			a.refreshTask(tid)
			delayAfterSuccess = time.Duration(t.successDelay) * time.Second
			continue
		}
		state, e := a.register(fresh, name, t.renew)
		if e == nil && !state.matches(name) {
			e = errors.New("注册响应域名缺失或不匹配")
		}
		if e == nil {
			for tries := 0; !state.Completed && (state.State == "in_progress" || state.State == "pending") && tries < 12; tries++ {
				time.Sleep(5 * time.Second)
				state, e = readWith429Retry(func() (RegistrationState, error) { return a.registrationStatus(fresh, name) }, func(delay time.Duration, _ int) bool {
					_, _ = a.db.Exec("UPDATE purchase_tasks SET message=? WHERE id=?", fmt.Sprintf("注册结果查询限流，等待 %s", delay), tid)
					time.Sleep(delay)
					return true
				})
				if e != nil {
					break
				}
				if !state.matches(name) {
					e = errors.New("注册状态响应域名缺失或不匹配")
					break
				}
			}
		}
		if e == nil && state.State == "succeeded" && state.Completed {
			d := state.Context.Registration.domain()
			if d.Name == "" {
				d, e = a.getRegistration(fresh, name)
			}
			if e == nil && strings.EqualFold(d.Name, name) {
				_, e = a.upsertDomain(ac, d)
				if e == nil {
					e = a.item(iid, "purchased", "注册成功", price)
				}
				if e == nil {
					a.refreshTask(tid)
					delayAfterSuccess = time.Duration(t.successDelay) * time.Second
					continue
				}
			}
		}
		if e == nil && state.State == "failed" && state.Completed {
			if a.item(iid, "failed", "注册商确认失败", price) != nil {
				a.reviewTask(tid, "注册失败记录写入异常")
				return
			}
			a.refreshTask(tid)
			a.pauseError(tid, "注册失败，需检查账号")
			return
		}
		_ = a.item(iid, "review", "注册结果待核实，不自动重试", price)
		a.reviewTask(tid, "注册结果待核实")
		a.refreshTask(tid)
		return
	}
}
func (a *App) pauseError(tid int64, msg string) {
	_, _ = a.db.Exec("UPDATE purchase_tasks SET status='paused',message=? WHERE id=? AND status='running'", msg, tid)
}
func (a *App) reconcile(tid int64) error {
	if a.demo {
		return errors.New("演示任务无外部注册，请查看任务日志")
	}
	t, e := a.loadTask(tid)
	if e != nil || t.status != "review" {
		return errors.New("没有待核实任务")
	}
	ac, e := a.getAccount(t.account)
	if e != nil {
		return e
	}
	rows, e := a.rows("SELECT id,domain_name FROM purchase_items WHERE task_id=? AND status IN('review','submitted')", tid)
	if e != nil {
		return e
	}
	for _, row := range rows {
		n := row["domain_name"].(string)
		i := row["id"].(int64)
		s, e := a.registrationStatus(ac, n)
		if e != nil || !s.matches(n) {
			return errors.New("仍无法核实注册状态，请在 Cloudflare 后台检查")
		}
		if s.State == "succeeded" && s.Completed {
			d := s.Context.Registration.domain()
			if d.Name == "" {
				d, e = a.getRegistration(ac, n)
			}
			if e != nil || !strings.EqualFold(d.Name, n) {
				return errors.New("注册详情未确认")
			}
			if _, e = a.upsertDomain(ac, d); e != nil {
				return e
			}
			if e = a.item(i, "purchased", "注册已核实", nil); e != nil {
				return e
			}
		} else if s.State == "failed" && s.Completed {
			if e = a.item(i, "failed", "注册商确认失败", nil); e != nil {
				return e
			}
		} else {
			return errors.New("注册仍待处理，不会重复购买")
		}
	}
	a.refreshTask(tid)
	_, e = a.db.Exec("UPDATE purchase_tasks SET status='paused',message='已核实，请人工确认后继续' WHERE id=?", tid)
	return e
}

func (a *App) purchaseRecords(w http.ResponseWriter, r *http.Request) {
	a.page(w, r, "purchase_items i JOIN purchase_tasks t ON t.id=i.task_id JOIN accounts a ON a.id=t.account_id", "i.id,i.domain_name,i.status,i.reason,i.price_cents,i.updated_at,t.id AS task_id,t.simulate,a.name AS account_name", "t.dry_run=0 AND i.status IN('purchased','review','submitted','failed')", nil)
}
