package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

const adminOnly = "__admin__"

var menuKeys = []string{"dashboard", "domains", "purchase", "patterns", "history", "accounts", "sync", "telegram", "audit", "settings"}

func validRole(role string) bool {
	return role == "admin" || role == "operator" || role == "viewer"
}

func normalizeMenus(in []string) ([]string, error) {
	seen := map[string]bool{}
	for _, key := range in {
		known := false
		for _, k := range menuKeys {
			if key == k {
				known = true
				break
			}
		}
		if !known {
			return nil, errors.New("无效或受保护的菜单权限")
		}
		seen[key] = true
	}
	out := []string{}
	for _, key := range menuKeys {
		if seen[key] {
			out = append(out, key)
		}
	}
	return out, nil
}

func decodeMenus(raw string) ([]string, error) {
	var menus []string
	if err := json.Unmarshal([]byte(raw), &menus); err != nil {
		return nil, err
	}
	return normalizeMenus(menus)
}

func permitted(u User, menu string, write bool) bool {
	if !validRole(u.Role) {
		return false
	}
	if menu == "" {
		return true
	} // authenticated self-service
	if u.Role == "admin" {
		return true
	}
	if menu == adminOnly {
		return false
	}
	found := false
	for _, key := range u.Menus {
		if key == menu {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	if !write {
		return true
	}
	if u.Role != "operator" {
		return false
	}
	// Operators may not manage credentials, change account spending limits or
	// perform system/user administration even when viewing their menus.
	switch menu {
	case "domains", "purchase", "patterns", "history", "sync", "telegram":
		return true
	default:
		return false
	}
}

func migrateV12(db *sql.DB) error {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='users' AND column_name='menu_permissions'").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec("ALTER TABLE users ADD COLUMN menu_permissions JSON NULL"); err != nil {
			return err
		}
	}
	// Existing V1.1 viewers retain the previously available business read
	// menus. New users are always explicitly saved with [] unless granted.
	legacy, _ := json.Marshal(menuKeys)
	if _, err := db.Exec("UPDATE users SET menu_permissions=? WHERE role='viewer' AND menu_permissions IS NULL", string(legacy)); err != nil {
		return err
	}
	_, err := db.Exec("UPDATE users SET menu_permissions='[]' WHERE menu_permissions IS NULL")
	return err
}

func (a *App) loadTaskCreator(tid int64) (User, error) {
	var u User
	var raw string
	err := a.db.QueryRow("SELECT u.id,u.username,u.role,COALESCE(u.menu_permissions,'[]') FROM purchase_tasks t JOIN users u ON u.id=t.created_by WHERE t.id=? AND u.enabled=1", tid).Scan(&u.ID, &u.Username, &u.Role, &raw)
	if err != nil {
		return u, err
	}
	u.Menus, err = decodeMenus(raw)
	return u, err
}
func (a *App) mayRunPurchase(tid int64) bool {
	u, err := a.loadTaskCreator(tid)
	return err == nil && permitted(u, "purchase", true)
}

func (a *App) domainAccountChoices(w http.ResponseWriter, r *http.Request) {
	a.data(w, "SELECT id,name,registrar FROM accounts WHERE deleted_at IS NULL ORDER BY id")
}
func (a *App) purchaseAccountChoices(w http.ResponseWriter, r *http.Request) {
	a.data(w, "SELECT id,name,registrar,enabled,purchase_enabled FROM accounts WHERE deleted_at IS NULL AND registrar='cloudflare' AND enabled=1 ORDER BY id")
}
func (a *App) purchaseRuleChoices(w http.ResponseWriter, r *http.Request) {
	a.data(w, "SELECT id,name,pattern,suffix,rule_type,numbers,letters,enabled FROM regex_patterns WHERE enabled=1 ORDER BY id DESC")
}
