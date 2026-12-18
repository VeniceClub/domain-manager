package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

type Pattern struct {
	Name     string `json:"name"`
	Pattern  string `json:"pattern"`
	Suffix   string `json:"suffix"`
	Remark   string `json:"remark"`
	Enabled  bool   `json:"enabled"`
	RuleType string `json:"rule_type"`
	Numbers  string `json:"numbers"`
	Letters  string `json:"letters"`
}

var scriptPrefix = regexp.MustCompile("^[a-z]{2,3}[0-9]*$")
var flexiblePrefix = regexp.MustCompile("^[a-z0-9][a-z0-9-]*$")
var numberPart = regexp.MustCompile("^[0-9]{1,16}$")
var letterPart = regexp.MustCompile("^[a-z]{1,16}$")

func splitParts(raw string, allowed *regexp.Regexp) ([]string, error) {
	if len(raw) > 4000 {
		return nil, errors.New("组合列表过长")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool { return r == ',' || r == '，' || r == '\n' || r == '\r' || r == '\t' || r == ' ' }) {
		part = strings.TrimSpace(part)
		if !allowed.MatchString(part) {
			return nil, fmt.Errorf("组合项格式不合法：%s", part)
		}
		if !seen[part] {
			out = append(out, part)
			seen[part] = true
		}
	}
	if len(out) == 0 || len(out) > 200 {
		return nil, errors.New("每组组合需要 1–200 个不同的值")
	}
	return out, nil
}
func normalizeRule(p Pattern) (Pattern, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Suffix = "." + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p.Suffix)), ".")
	if len(p.Suffix) > 80 || len(p.Suffix) < 2 {
		return p, errors.New("请输入有效域名后缀")
	}
	if _, e := normalizeDomain("prefix" + p.Suffix); e != nil {
		return p, errors.New("域名后缀格式无效")
	}
	if p.RuleType == "" {
		p.RuleType = "regex"
	}
	switch p.RuleType {
	case "combine":
		n, e := splitParts(p.Numbers, numberPart)
		if e != nil {
			return p, e
		}
		l, e := splitParts(p.Letters, letterPart)
		if e != nil {
			return p, e
		}
		p.Numbers = strings.Join(n, ",")
		p.Letters = strings.Join(l, ",")
		p.Pattern = ""
	case "regex":
		if _, e := generate(p.Pattern, p.Suffix, 100); e != nil {
			return p, e
		}
		p.Numbers = ""
		p.Letters = ""
	default:
		return p, errors.New("未知生成方式")
	}
	return p, nil
}
func generateRule(p Pattern, prefix string, limit int) ([]string, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if len(prefix) > 50 || limit < 1 || limit > 100000 {
		return nil, errors.New("前缀或候选数量超限")
	}
	if p.RuleType == "combine" {
		if !scriptPrefix.MatchString(prefix) {
			return nil, errors.New("组合规则前缀需要 2–3 个字母，后面可选数字，例如 sy 或 xb88")
		}
		numbers, e := splitParts(p.Numbers, numberPart)
		if e != nil {
			return nil, e
		}
		letters, e := splitParts(p.Letters, letterPart)
		if e != nil {
			return nil, e
		}
		out := []string{}
		seen := map[string]bool{}
		for _, num := range numbers {
			for _, letter := range letters {
				n, e := normalizeDomain(prefix + num + letter + p.Suffix)
				if e != nil {
					return nil, errors.New("候选域名过长或格式无效，请缩短前缀")
				}
				if !seen[n] {
					out = append(out, n)
					seen[n] = true
				}
				if len(out) >= limit {
					return out, nil
				}
			}
		}
		return out, nil
	}
	if prefix != "" && !flexiblePrefix.MatchString(prefix) {
		return nil, errors.New("正则前缀仅允许字母、数字及连字符")
	}
	return generate(regexp.QuoteMeta(prefix)+p.Pattern, p.Suffix, limit)
}
func (a *App) loadRule(id int64) (Pattern, error) {
	var p Pattern
	e := a.db.QueryRow("SELECT name,pattern,suffix,remark,enabled,rule_type,numbers,letters FROM regex_patterns WHERE id=? AND enabled=1", id).Scan(&p.Name, &p.Pattern, &p.Suffix, &p.Remark, &p.Enabled, &p.RuleType, &p.Numbers, &p.Letters)
	if e != nil {
		return p, errors.New("请选择已启用的生成规则")
	}
	return normalizeRule(p)
}
func (a *App) patterns(w http.ResponseWriter, r *http.Request) {
	a.data(w, "SELECT * FROM regex_patterns ORDER BY id DESC")
}
func (a *App) savePattern(w http.ResponseWriter, r *http.Request) {
	var p Pattern
	if !bind(w, r, &p) {
		return
	}
	var e error
	p, e = normalizeRule(p)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if p.Name == "" || len(p.Name) > 100 || len(p.Remark) > 500 {
		fail(w, 400, "规则名称或备注无效")
		return
	}
	args := []any{p.Name, p.Pattern, p.Suffix, p.Remark, p.Enabled, p.RuleType, p.Numbers, p.Letters}
	if id(r) == 0 {
		if a.exec(w, "INSERT INTO regex_patterns(name,pattern,suffix,remark,enabled,rule_type,numbers,letters) VALUES(?,?,?,?,?,?,?,?)", args...) {
			a.audit(r, "新增生成规则", p.Name)
		}
	} else {
		args = append(args, id(r))
		if a.exec(w, "UPDATE regex_patterns SET name=?,pattern=?,suffix=?,remark=?,enabled=?,rule_type=?,numbers=?,letters=? WHERE id=?", args...) {
			a.audit(r, "编辑生成规则", p.Name)
		}
	}
}
func (a *App) deletePattern(w http.ResponseWriter, r *http.Request) {
	if a.exec(w, "DELETE FROM regex_patterns WHERE id=?", id(r)) {
		a.audit(r, "删除生成规则", fmt.Sprint(id(r)))
	}
}
func (a *App) rulePreview(w http.ResponseWriter, r *http.Request) {
	var x struct {
		Pattern
		Prefix string `json:"prefix"`
	}
	if !bind(w, r, &x) {
		return
	}
	p, e := normalizeRule(x.Pattern)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	all, e := generateRule(p, x.Prefix, 100000)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	n := len(all)
	if n > 20 {
		all = all[:20]
	}
	reply(w, 200, M{"items": all, "total": n, "capped": n == 100000})
}
