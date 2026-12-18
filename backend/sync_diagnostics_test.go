package main

import (
	"fmt"
	"github.com/go-sql-driver/mysql"
	"testing"
)

func TestSyncNormalizeIDN(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"EXAMPLE.COM.", "example.com"},
		{"例子.测试", "xn--fsqu00a.xn--0zwm56d"},
		{"bücher.de", "xn--bcher-kva.de"},
	} {
		got, e := normalizeSyncDomain(c.in)
		if e != nil || got != c.want {
			t.Fatalf("%q got %q err %v", c.in, got, e)
		}
	}
	for _, s := range []string{"", "bad name.com", "https://a.com", "-test.com", "abc"} {
		if _, e := normalizeSyncDomain(s); e == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}
func TestSyncIssueClassification(t *testing.T) {
	code, reason, skip := syncWriteIssue(&ownershipConflict{Domain: "name.com", OwnerID: 3, Registrar: "godaddy"})
	if code != "ownership_conflict" || reason == "" || !skip {
		t.Fatal(code, reason, skip)
	}
	code, reason, skip = syncWriteIssue(fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1406, Message: "secret must not be shown"}))
	if code != "db_too_long" || reason == "" || skip {
		t.Fatal(code, reason, skip)
	}
	if len(clampText("测试域名", 2)) != len("测试") {
		t.Fatal("clamping")
	}
}
