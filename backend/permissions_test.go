package main

import (
	"reflect"
	"testing"
)

func TestMenuPermissionMatrix(t *testing.T) {
	cases := []struct {
		role, menu  string
		grants      []string
		write, want bool
	}{
		{"admin", adminOnly, nil, true, true},
		{"admin", "purchase", nil, true, true},
		{"operator", "domains", []string{"domains"}, false, true},
		{"operator", "domains", []string{"domains"}, true, true},
		{"operator", "purchase", []string{"domains"}, false, false},
		{"operator", "purchase", []string{"purchase"}, true, true},
		{"operator", "accounts", []string{"accounts"}, false, true},
		{"operator", "accounts", []string{"accounts"}, true, false},
		{"operator", adminOnly, []string{adminOnly}, false, false},
		{"operator", adminOnly, []string{adminOnly}, true, false},
		{"viewer", "domains", []string{"domains"}, false, true},
		{"viewer", "domains", []string{"domains"}, true, false},
		{"viewer", "purchase", []string{"purchase"}, true, false},
		{"viewer", "purchase", []string{}, false, false},
		{"viewer", "", []string{}, true, true},
		{"invalid", "", nil, false, false},
	}
	for _, c := range cases {
		if got := permitted(User{Role: c.role, Menus: c.grants}, c.menu, c.write); got != c.want {
			t.Errorf("%s / %s / write=%v got %v want %v", c.role, c.menu, c.write, got, c.want)
		}
	}
}
func TestMenuGrantValidation(t *testing.T) {
	m, e := normalizeMenus([]string{"purchase", "domains", "domains"})
	if e != nil || !reflect.DeepEqual(m, []string{"domains", "purchase"}) {
		t.Fatal(m, e)
	}
	for _, bad := range []string{"users", "roles", "__admin__", "*", "__proto__", ""} {
		if _, e := normalizeMenus([]string{bad}); e == nil {
			t.Fatal("invalid accepted", bad)
		}
	}
	m, e = decodeMenus("[]")
	if e != nil || m == nil || len(m) != 0 {
		t.Fatal(m, e)
	}
	if _, e = decodeMenus("{\"purchase\":true}"); e == nil {
		t.Fatal("invalid json accepted")
	}
}
