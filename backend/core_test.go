package main

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestGenerate(t *testing.T) {
	tests := []struct {
		pat, suf string
		n        int
		first    string
	}{{"abc[0-9]{3}", ".com", 1000, "abc000.com"}, {"(abc|vip)[0-9]{2}", "net", 200, "abc00.net"}, {"[a-z]{4}", ".com", 100000, "aaaa.com"}, {"foo[0-9]{1,2}", ".net", 110, "foo0.net"}}
	for _, x := range tests {
		v, e := generate(x.pat, x.suf, 100000)
		if e != nil || len(v) != x.n || v[0] != x.first {
			t.Fatalf("%s got %d %v", x.pat, len(v), e)
		}
	}
	for _, p := range []string{"a*", "a+", "a.", "abc[0-9]{100}"} {
		if _, e := generate(p, ".com", 100); e == nil {
			t.Fatalf("accepted %s", p)
		}
	}
}
func TestNormalize(t *testing.T) {
	if v, e := normalizeDomain(" EXAMPLE.COM. "); e != nil || v != "example.com" {
		t.Fatal(v, e)
	}
	for _, n := range []string{"x", "a..com", "-a.com", "a-.com", "a_1.com", "https://a.com"} {
		if _, e := normalizeDomain(n); e == nil {
			t.Fatal(n)
		}
	}
}
func TestPricing(t *testing.T) {
	var r CheckResult
	_ = json.Unmarshal([]byte(`{"name":"a.com","registrable":true,"tier":"standard","pricing":{"currency":"USD","registration_cost":"8.57"}}`), &r)
	status, _, p, skip := classify(r)
	if status != "available" || p == nil || *p != 857 || skip {
		t.Fatal(r)
	}
	r.Registrable = false
	r.Reason = "domain_unavailable"
	s, _, _, sk := classify(r)
	if s != "unavailable" || !sk {
		t.Fatal(s)
	}
	r.Reason = "unexpected"
	s, _, _, sk = classify(r)
	if s != "error" || sk {
		t.Fatal(s)
	}
}
func TestEncryption(t *testing.T) {
	b, _ := aes.NewCipher(make([]byte, 32))
	c, _ := cipher.NewGCM(b)
	a := App{crypt: c}
	enc, e := a.seal(Credentials{Token: "secret-token"})
	if e != nil || strings.Contains(string(enc), "secret-token") {
		t.Fatal("encryption")
	}
	var out Credentials
	if e = a.unseal(enc, &out); e != nil || out.Token != "secret-token" {
		t.Fatal("decrypt")
	}
	enc[len(enc)-1] ^= 1
	if a.unseal(enc, &out) == nil {
		t.Fatal("tamper accepted")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func testClient(t *testing.T, body string, check func(*http.Request)) *http.Client {
	return &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		check(r)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
}
func TestCloudflareList(t *testing.T) {
	a := App{client: testClient(t, `{"success":true,"result":[{"domain_name":"abc.com","status":"active","expires_at":"2027-01-01T00:00:00Z","auto_renew":false}],"result_info":{"cursor":"N"}}`, func(r *http.Request) {
		if r.URL.Path != "/client/v4/accounts/id/registrar/registrations" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal(r.URL)
		}
	})}
	d, next, e := a.listPage(Account{Registrar: "cloudflare", ExternalID: "id", Cred: Credentials{Token: "test"}}, "")
	if e != nil || len(d) != 1 || d[0].Name != "abc.com" || next != "N" || d[0].Expires == nil {
		t.Fatal(d, next, e)
	}
}
func TestNamecheapList(t *testing.T) {
	a := App{client: testClient(t, `<ApiResponse Status="OK"><CommandResponse><DomainGetListResult><Domain Name="abc.net" Created="01/01/2025" Expires="01/01/2027" IsExpired="false" AutoRenew="true"/></DomainGetListResult><Paging><TotalItems>150</TotalItems></Paging></CommandResponse></ApiResponse>`, func(r *http.Request) {
		if r.URL.Query().Get("Command") != "namecheap.domains.getList" {
			t.Fatal(r.URL)
		}
	})}
	d, next, e := a.listPage(Account{Registrar: "namecheap"}, "")
	if e != nil || len(d) != 1 || next != "2" || d[0].AutoRenew == nil || !*d[0].AutoRenew {
		t.Fatal(d, next, e)
	}
}
func TestGoDaddyList(t *testing.T) {
	a := App{client: testClient(t, `[{"domain":"abc.org","status":"ACTIVE","expires":"2027-01-01T00:00:00Z","renewAuto":true}]`, func(r *http.Request) {
		if r.URL.Path != "/v1/domains" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal(r.URL)
		}
	})}
	d, next, e := a.listPage(Account{Registrar: "godaddy", Cred: Credentials{Token: "test"}}, "")
	if e != nil || len(d) != 1 || next != "" || d[0].Status != "active" {
		t.Fatal(d, next, e)
	}
}
func TestReminderDays(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 12, 17, 23, 0, 0, 0, loc)
	end := time.Date(2026, 12, 18, 1, 0, 0, 0, loc)
	if daysUntil(end, now, loc) != 1 {
		t.Fatal("calendar days")
	}
}
