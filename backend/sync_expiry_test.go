package main

import (
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSyncExpiryCutoff(t *testing.T) {
	loc := time.FixedZone("CST", 8*60*60)
	now := time.Date(2026, 12, 18, 15, 43, 0, 0, loc)
	cutoff := syncExpiryCutoff(now, loc)
	want := time.Date(2025, 12, 18, 0, 0, 0, 0, loc)
	if !cutoff.Equal(want) {
		t.Fatal(cutoff, want)
	}
	for _, c := range []struct {
		expires *time.Time
		skip    bool
	}{
		{nil, false},
		{ptrTime(cutoff.Add(-time.Second)), true},
		{ptrTime(cutoff), false},
		{ptrTime(cutoff.Add(time.Hour)), false},
		{ptrTime(now.AddDate(0, -2, 0)), false},
		{ptrTime(now.AddDate(1, 0, 0)), false},
	} {
		if got := expiredOverOneYear(c.expires, cutoff); got != c.skip {
			t.Fatalf("expiry %v skip=%v, want %v", c.expires, got, c.skip)
		}
	}
	leap := syncExpiryCutoff(time.Date(2024, 2, 29, 14, 0, 0, 0, loc), loc)
	if leap.Format("2006-01-02") != "2023-02-28" {
		t.Fatal(leap)
	}
}
func ptrTime(t time.Time) *time.Time { return &t }

// Opt-in DB integration: run ONLY against a fresh disposable DB whose name
// contains _test. The registrar HTTP response is mocked; no external request.
func TestSyncExpiryIntegration(t *testing.T) {
	dsn := os.Getenv("SYNC_EXPIRY_TEST_DSN")
	if dsn == "" {
		t.Skip("set SYNC_EXPIRY_TEST_DSN for disposable DB integration")
	}
	db, e := sql.Open("mysql", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow("SELECT DATABASE()").Scan(&name); e != nil || !strings.HasSuffix(name, "_test") {
		t.Fatal("must use an isolated *_test database", e)
	}
	block, _ := aes.NewCipher(make([]byte, 32))
	crypt, _ := cipher.NewGCM(block)
	loc := time.FixedZone("CST", 8*60*60)
	a := App{db: db, crypt: crypt, loc: loc}
	cred, e := a.seal(Credentials{Token: "mock-only"})
	if e != nil {
		t.Fatal(e)
	}
	res, e := db.Exec("INSERT INTO accounts(name,registrar,external_id,credentials,enabled,sync_enabled) VALUES('expiry-test','godaddy','mock-only',?,1,1)", cred)
	if e != nil {
		t.Fatal(e)
	}
	aid, _ := res.LastInsertId()
	ac, e := a.getAccount(aid)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().In(loc)
	cutoff := syncExpiryCutoff(now, loc)
	old := cutoff.AddDate(0, 0, -2)
	oldExisting := "old-existing-expiry-test.example"
	oldNew := "old-new-expiry-test.example"
	boundary := "boundary-expiry-test.example"
	young := "young-expiry-test.example"
	unknown := "unknown-expiry-test.example"
	renewed := "renewed-expiry-test.example"
	for _, n := range []string{oldExisting, renewed} {
		if _, e = a.upsertDomain(ac, Domain{Name: n, Status: "expired", Expires: &old}); e != nil {
			t.Fatal(e)
		}
	}
	_, e = db.Exec("UPDATE domains SET usage_status='abandoned',remark='preserve-expiry-fixture',last_sync_at='2020-01-01 00:00:00' WHERE domain_name=?", oldExisting)
	if e != nil {
		t.Fatal(e)
	}
	// Mimic a GoDaddy response with an ancient record, exactly one-year,
	// recent expiry, missing expiry and a renewed previously-old domain.
	v := []map[string]any{
		{"domain": oldNew, "status": "EXPIRED", "expires": old.Format(time.RFC3339)},
		{"domain": oldExisting, "status": "EXPIRED", "expires": old.AddDate(0, 0, -1).Format(time.RFC3339)},
		{"domain": boundary, "status": "EXPIRED", "expires": cutoff.Format(time.RFC3339)},
		{"domain": young, "status": "EXPIRED", "expires": cutoff.AddDate(0, 0, 10).Format(time.RFC3339)},
		{"domain": unknown, "status": "ACTIVE"},
		{"domain": renewed, "status": "ACTIVE", "expires": now.AddDate(1, 0, 0).Format(time.RFC3339)},
	}
	body, _ := json.Marshal(v)
	a.client = testClient(t, string(body), func(r *http.Request) {
		if r.URL.Host != "api.godaddy.com" || r.URL.Path != "/v1/domains" || r.Header.Get("Authorization") != "Bearer mock-only" {
			t.Fatal("unexpected mocked request")
		}
	})
	res, e = db.Exec("INSERT INTO sync_runs(account_id,source) VALUES(?,'manual')", aid)
	if e != nil {
		t.Fatal(e)
	}
	tid, _ := res.LastInsertId()
	a.processSync(tid)
	var status string
	var added, updated, unchanged, skipped, failed int
	e = db.QueryRow("SELECT status,added,updated,unchanged,skipped_count,failed_count FROM sync_runs WHERE id=?", tid).Scan(&status, &added, &updated, &unchanged, &skipped, &failed)
	if e != nil || status != "success" || added != 3 || updated != 1 || unchanged != 0 || skipped != 2 || failed != 0 {
		t.Fatal(status, added, updated, unchanged, skipped, failed, e)
	}
	var count int
	if e = db.QueryRow("SELECT COUNT(*) FROM domains WHERE domain_name=?", oldNew).Scan(&count); e != nil || count != 0 {
		t.Fatal("expired domain inserted", count, e)
	}
	if e = db.QueryRow("SELECT COUNT(*) FROM domain_history WHERE domain_name=?", oldNew).Scan(&count); e != nil || count != 0 {
		t.Fatal("expired domain inserted in history", count, e)
	}
	var usage, remark string
	var expires, lastSync time.Time
	e = db.QueryRow("SELECT usage_status,remark,expires_at,last_sync_at FROM domains WHERE domain_name=?", oldExisting).Scan(&usage, &remark, &expires, &lastSync)
	if e != nil || usage != "abandoned" || remark != "preserve-expiry-fixture" || !expires.Equal(old.UTC()) || lastSync.Year() != 2020 {
		t.Fatal("existing expired domain changed", usage, remark, expires, lastSync, e)
	}
	if e = db.QueryRow("SELECT COUNT(*) FROM sync_issues WHERE run_id=? AND code='expired_over_one_year' AND skipped=1", tid).Scan(&count); e != nil || count != 2 {
		t.Fatal("skip details", count, e)
	}
	for _, n := range []string{boundary, young, unknown, renewed} {
		if e = db.QueryRow("SELECT COUNT(*) FROM domains WHERE domain_name=?", n).Scan(&count); e != nil || count != 1 {
			t.Fatal("eligible domain missing", n, count, e)
		}
	}
}
