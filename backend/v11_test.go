package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestOriginalRuleOrder(t *testing.T) {
	p, e := normalizeRule(Pattern{RuleType: "combine", Suffix: ".com", Numbers: "11,22,55,66,77,88,99,18,28,38,58,68,78", Letters: "w,a,s,d,h,k,z,x,c,b,m"})
	if e != nil {
		t.Fatal(e)
	}
	v, e := generateRule(p, "sy", 100000)
	if e != nil || len(v) != 143 || v[0] != "sy11w.com" || v[10] != "sy11m.com" || v[11] != "sy22w.com" || v[142] != "sy78m.com" {
		t.Fatalf("wrong combination: %v %v", len(v), e)
	}
	v, e = generateRule(p, "XB88", 100000)
	if e != nil || v[0] != "xb8811w.com" {
		t.Fatal(e, v[0])
	}
}
func TestRuleValidation(t *testing.T) {
	p, e := normalizeRule(Pattern{RuleType: "combine", Suffix: "com", Numbers: "11,11，22", Letters: "w,a,w"})
	if e != nil {
		t.Fatal(e)
	}
	v, e := generateRule(p, "xb", 100)
	if e != nil || !reflect.DeepEqual(v, []string{"xb11w.com", "xb11a.com", "xb22w.com", "xb22a.com"}) {
		t.Fatal(v, e)
	}
	if _, e = generateRule(p, "x", 100); e == nil {
		t.Fatal("invalid short script prefix accepted")
	}
	if _, e = normalizeRule(Pattern{RuleType: "combine", Suffix: ".com", Numbers: "11,ab", Letters: "w"}); e == nil {
		t.Fatal("invalid number accepted")
	}
	if _, e = normalizeRule(Pattern{RuleType: "regex", Suffix: ".com", Pattern: "[0-9]+"}); e == nil {
		t.Fatal("infinite regex accepted")
	}
	p, e = normalizeRule(Pattern{Pattern: "[0-9]{2}", Suffix: ".net", RuleType: "regex"})
	if e != nil {
		t.Fatal(e)
	}
	v, e = generateRule(p, "vip88", 1000)
	if e != nil || len(v) != 100 || v[0] != "vip8800.net" {
		t.Fatal(v, e)
	}
}
func TestRetryAfterReadOnly(t *testing.T) {
	now := time.Now()
	if retryDelay("7", 0, now) != 7*time.Second || retryDelay("", 2, now) != 120*time.Second {
		t.Fatal("delay")
	}
	calls := 0
	var waits []time.Duration
	v, e := readWith429Retry(func() (string, error) {
		calls++
		if calls < 3 {
			return "", &providerHTTPError{429, "1"}
		}
		return "ok", nil
	}, func(d time.Duration, i int) bool { waits = append(waits, d); return true })
	if e != nil || v != "ok" || calls != 3 || len(waits) != 2 || waits[0] != time.Second {
		t.Fatal(v, e, calls, waits)
	}
	calls = 0
	_, e = readWith429Retry(func() (string, error) { calls++; return "", &providerHTTPError{403, ""} }, func(d time.Duration, i int) bool { t.Fatal("403 should not retry"); return false })
	if e == nil || calls != 1 {
		t.Fatal(e, calls)
	}
	_, e = readWith429Retry(func() (string, error) { return "", &providerHTTPError{429, "1"} }, func(d time.Duration, i int) bool { return false })
	if !errors.Is(e, errTaskStopped) {
		t.Fatal(e)
	}
}
func TestRegistrationDispatchAndIdentity(t *testing.T) {
	calls := 0
	a := App{live: true, client: &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/registrations") {
			t.Fatal(r.URL)
		}
		var m M
		if json.NewDecoder(r.Body).Decode(&m) != nil || m["domain_name"] != "sy11w.com" || m["auto_renew"] != true || m["privacy_mode"] != "redaction" || m["years"] != float64(1) {
			t.Fatal(m)
		}
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"1"}}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}}
	if _, e := a.register(Account{ExternalID: "mock", Cred: Credentials{Token: "mock"}}, "sy11w.com", true); e == nil || calls != 1 {
		t.Fatal("purchase was retried or not rejected", calls, e)
	}
	var state RegistrationState
	_ = json.Unmarshal([]byte(`{"domain_name":"sy11w.com","state":"succeeded","completed":true,"context":{"domain_name":"sy11w.com","registration":{"domain_name":"sy11w.com"}}}`), &state)
	if !state.matches("sy11w.com") || state.matches("other.com") {
		t.Fatal("identity")
	}
	state.Context.Registration.Name = "other.com"
	if state.matches("sy11w.com") {
		t.Fatal("mismatched domain accepted")
	}
}
