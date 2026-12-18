package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type CFRegistration struct {
	Name        string   `json:"domain_name"`
	Status      string   `json:"status"`
	Created     string   `json:"created_at"`
	Expires     string   `json:"expires_at"`
	AutoRenew   *bool    `json:"auto_renew"`
	Nameservers []string `json:"nameservers"`
}
type CFEnvelope struct {
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Info    struct {
		Cursor string `json:"cursor"`
	} `json:"result_info"`
}
type CheckResult struct {
	Name        string `json:"name"`
	Registrable bool   `json:"registrable"`
	Tier        string `json:"tier"`
	Reason      string `json:"reason"`
	Pricing     struct {
		Currency string `json:"currency"`
		Cost     string `json:"registration_cost"`
	} `json:"pricing"`
}
type RegistrationState struct {
	Name      string `json:"domain_name"`
	State     string `json:"state"`
	Completed bool   `json:"completed"`
	Context   struct {
		Name         string         `json:"domain_name"`
		Registration CFRegistration `json:"registration"`
	} `json:"context"`
}

func (s RegistrationState) matches(name string) bool {
	matched := false
	for _, v := range []string{s.Name, s.Context.Name, s.Context.Registration.Name} {
		if v != "" {
			if !strings.EqualFold(v, name) {
				return false
			}
			matched = true
		}
	}
	return matched
}

type providerHTTPError struct {
	Status     int
	RetryAfter string
}

func (e *providerHTTPError) Error() string {
	return fmt.Sprintf("外部 API HTTP %d（请检查权限、额度或限流）", e.Status)
}
func retryDelay(header string, attempt int, now time.Time) time.Duration {
	if n, e := strconv.Atoi(strings.TrimSpace(header)); e == nil && n >= 0 && n <= 86400 {
		return time.Duration(n) * time.Second
	}
	if at, e := http.ParseTime(header); e == nil && at.After(now) {
		return at.Sub(now)
	}
	return 30 * time.Second * time.Duration(1<<attempt)
}

// Only safe read operations are passed to this helper. No POST registration is retried.
func readWith429Retry[T any](op func() (T, error), wait func(time.Duration, int) bool) (T, error) {
	for attempt := 0; ; attempt++ {
		v, e := op()
		if e == nil {
			return v, nil
		}
		var status *providerHTTPError
		if !errors.As(e, &status) || status.Status != 429 || attempt >= 4 {
			return v, e
		}
		delay := retryDelay(status.RetryAfter, attempt, time.Now())
		if delay > 10*time.Minute {
			return v, errors.New("限流要求等待超过10分钟，已停止，请稍后继续")
		}
		if !wait(delay, attempt+1) {
			return v, errTaskStopped
		}
	}
}
func parseDate(s string) *time.Time {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02", "01/02/2006", "2006-01-02T15:04:05"} {
		if t, e := time.Parse(f, s); e == nil {
			return &t
		}
	}
	return nil
}
func (d CFRegistration) domain() Domain {
	return Domain{d.Name, d.Status, parseDate(d.Created), parseDate(d.Expires), d.AutoRenew, d.Nameservers}
}
func (a *App) request(method, endpoint, auth string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		rd = bytes.NewReader(b)
	}
	req, e := http.NewRequest(method, endpoint, rd)
	if e != nil {
		return nil, errors.New("注册商请求构建失败")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, e := a.client.Do(req)
	if e != nil {
		return nil, errors.New("外部 API 网络异常或超时")
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if e != nil {
		return nil, errors.New("读取外部 API 响应失败")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, &providerHTTPError{res.StatusCode, res.Header.Get("Retry-After")}
	}
	return b, nil
}
func (a *App) cf(ac Account, method, path string, body any, v any) (string, error) {
	b, e := a.request(method, "https://api.cloudflare.com/client/v4/accounts/"+url.PathEscape(ac.ExternalID)+"/registrar/"+path, "Bearer "+ac.Cred.Token, body)
	if e != nil {
		return "", e
	}
	var env CFEnvelope
	if json.Unmarshal(b, &env) != nil || !env.Success {
		return "", errors.New("Cloudflare 返回失败或无法解析")
	}
	if e = json.Unmarshal(env.Result, v); e != nil {
		return "", errors.New("Cloudflare 返回格式异常")
	}
	return env.Info.Cursor, nil
}
func (a *App) listPage(ac Account, cursor string) ([]Domain, string, error) {
	if a.demo {
		if cursor != "" {
			return nil, "", nil
		}
		out := []Domain{}
		for i, d := range []int{121, 79, 7, 3, -5, 300} {
			name := fmt.Sprintf("demo-%d-%02d.example", ac.ID, i+1)
			n := time.Now().UTC().Truncate(time.Hour)
			exp := n.AddDate(0, 0, d)
			reg := exp.AddDate(-1, 0, 0)
			renew := i%2 == 0
			status := "active"
			if d < 0 {
				status = "expired"
			}
			out = append(out, Domain{name, status, &reg, &exp, &renew, []string{"ns1.example", "ns2.example"}})
		}
		return out, "", nil
	}
	out := []Domain{}
	switch ac.Registrar {
	case "cloudflare":
		var rows []CFRegistration
		p := "registrations"
		if cursor != "" {
			p += "?cursor=" + url.QueryEscape(cursor)
		}
		next, e := a.cf(ac, "GET", p, nil, &rows)
		if e != nil {
			return nil, "", e
		}
		for _, d := range rows {
			out = append(out, d.domain())
		}
		return out, next, nil
	case "godaddy":
		auth := "Bearer " + ac.Cred.Token
		if ac.Cred.Token == "" {
			auth = "sso-key " + ac.Cred.Key + ":" + ac.Cred.Secret
		}
		p := "https://api.godaddy.com/v1/domains?limit=100"
		if cursor != "" {
			p += "&marker=" + url.QueryEscape(cursor)
		}
		b, e := a.request("GET", p, auth, nil)
		if e != nil {
			return nil, "", e
		}
		var rows []struct {
			Domain      string
			Status      string
			CreatedAt   string
			Expires     string
			RenewAuto   *bool
			NameServers []string
		}
		if json.Unmarshal(b, &rows) != nil {
			return nil, "", errors.New("GoDaddy 返回格式异常")
		}
		for _, d := range rows {
			out = append(out, Domain{d.Domain, strings.ToLower(d.Status), parseDate(d.CreatedAt), parseDate(d.Expires), d.RenewAuto, d.NameServers})
		}
		next := ""
		if len(rows) >= 100 {
			next = rows[len(rows)-1].Domain
		}
		return out, next, nil
	case "namecheap":
		page := 1
		if cursor != "" {
			page, _ = strconv.Atoi(cursor)
		}
		q := url.Values{"ApiUser": {ac.Cred.APIUser}, "ApiKey": {ac.Cred.Key}, "UserName": {ac.Cred.Username}, "ClientIp": {ac.Cred.ClientIP}, "Command": {"namecheap.domains.getList"}, "Page": {strconv.Itoa(page)}, "PageSize": {"100"}}
		b, e := a.request("GET", "https://api.namecheap.com/xml.response?"+q.Encode(), "", nil)
		if e != nil {
			return nil, "", e
		}
		var x struct {
			Status string `xml:"Status,attr"`
			Result []struct {
				Name      string `xml:"Name,attr"`
				Created   string `xml:"Created,attr"`
				Expires   string `xml:"Expires,attr"`
				Expired   bool   `xml:"IsExpired,attr"`
				AutoRenew bool   `xml:"AutoRenew,attr"`
			} `xml:"CommandResponse>DomainGetListResult>Domain"`
			Total int `xml:"CommandResponse>Paging>TotalItems"`
		}
		if xml.Unmarshal(b, &x) != nil || x.Status != "OK" {
			return nil, "", errors.New("Namecheap API 失败，请检查 API 权限及 IP 白名单")
		}
		for _, d := range x.Result {
			status := "active"
			if d.Expired {
				status = "expired"
			}
			renew := d.AutoRenew
			out = append(out, Domain{d.Name, status, parseDate(d.Created), parseDate(d.Expires), &renew, nil})
		}
		next := ""
		if page*100 < x.Total {
			next = strconv.Itoa(page + 1)
		}
		return out, next, nil
	}
	return nil, "", errors.New("未知注册商")
}
func (a *App) check(ac Account, names []string) (map[string]CheckResult, error) {
	results := map[string]CheckResult{}
	if a.demo {
		for _, name := range names {
			r := CheckResult{Name: name, Registrable: !strings.Contains(name, "9"), Tier: "standard"}
			if !r.Registrable {
				r.Reason = "domain_unavailable"
			}
			r.Pricing.Currency = "USD"
			r.Pricing.Cost = "9.50"
			results[name] = r
		}
		return results, nil
	}
	var v struct {
		Domains []CheckResult `json:"domains"`
	}
	_, e := a.cf(ac, "POST", "domain-check", M{"domains": names}, &v)
	if e != nil {
		return nil, e
	}
	for _, r := range v.Domains {
		results[strings.ToLower(r.Name)] = r
	}
	return results, nil
}
func (a *App) register(ac Account, name string, autoRenew bool) (RegistrationState, error) {
	var s RegistrationState
	if !a.live || a.demo {
		return s, errors.New("真实购买关闭")
	}
	_, e := a.cf(ac, "POST", "registrations", M{"domain_name": name, "auto_renew": autoRenew, "privacy_mode": "redaction", "years": 1}, &s)
	return s, e
}
func (a *App) registrationStatus(ac Account, name string) (RegistrationState, error) {
	var s RegistrationState
	_, e := a.cf(ac, "GET", "registrations/"+url.PathEscape(name)+"/registration-status", nil, &s)
	return s, e
}
func (a *App) getRegistration(ac Account, name string) (Domain, error) {
	var d CFRegistration
	_, e := a.cf(ac, "GET", "registrations/"+url.PathEscape(name), nil, &d)
	if e == nil && d.Name == "" {
		e = errors.New("注册结果未确认")
	}
	return d.domain(), e
}
