package main

import (
	"database/sql"
	"fmt"
)

// Idempotent additive migration. Existing rules and pending tasks retain their old semantics.
func migrateV11(db *sql.DB) error {
	columns := []struct{ table, name, ddl string }{
		{"regex_patterns", "rule_type", "VARCHAR(20) NOT NULL DEFAULT 'regex'"},
		{"regex_patterns", "numbers", "VARCHAR(4000) NOT NULL DEFAULT ''"},
		{"regex_patterns", "letters", "VARCHAR(4000) NOT NULL DEFAULT ''"},
		{"purchase_tasks", "auto_scan", "BOOLEAN NOT NULL DEFAULT FALSE"},
		{"purchase_tasks", "simulate", "BOOLEAN NOT NULL DEFAULT FALSE"},
		{"purchase_tasks", "prefix", "VARCHAR(63) NOT NULL DEFAULT ''"},
		{"purchase_tasks", "rule_snapshot", "JSON NULL"},
		{"purchase_tasks", "auto_renew", "BOOLEAN NOT NULL DEFAULT FALSE"},
		{"purchase_tasks", "check_interval", "INT NOT NULL DEFAULT 2"},
		{"purchase_tasks", "success_interval", "INT NOT NULL DEFAULT 10"},
	}
	for _, c := range columns {
		var n int
		if e := db.QueryRow("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?", c.table, c.name).Scan(&n); e != nil {
			return e
		}
		if n == 0 {
			if _, e := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.name, c.ddl)); e != nil {
				return e
			}
		}
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.Exec("INSERT IGNORE INTO settings(name,value) VALUES('v11_default_rule_seeded','true')")
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n == 1 { // User can delete this preset; it must not be recreated on restart.
		if _, e = tx.Exec("INSERT IGNORE INTO regex_patterns(name,pattern,suffix,remark,enabled,rule_type,numbers,letters) VALUES(?,?,?,?,1,'combine',?,?)", "双数字 + 指定字母", "", ".com", "原脚本组合顺序：13 组数字 × 11 个字母", "11,22,55,66,77,88,99,18,28,38,58,68,78", "w,a,s,d,h,k,z,x,c,b,m"); e != nil {
			return e
		}
	}
	return tx.Commit()
}
