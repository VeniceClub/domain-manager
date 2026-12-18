package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/net/idna"
)

type ownershipConflict struct {
	Domain    string
	OwnerID   int64
	Registrar string
}

func (e *ownershipConflict) Error() string {
	return fmt.Sprintf("域名 %s 已归属其他账号（ID %d），保留原归属", e.Domain, e.OwnerID)
}

func normalizeSyncDomain(raw string) (string, error) {
	// Registrars may return internationalized domain names as Unicode rather
	// than their ASCII/Punycode representation. Canonicalize only sync input.
	raw = strings.TrimSuffix(strings.TrimSpace(raw), ".")
	ascii, err := idna.Lookup.ToASCII(raw)
	if err != nil {
		return "", errors.New("域名格式无效，无法转换为 Punycode")
	}
	return normalizeDomain(ascii)
}

func syncWriteIssue(err error) (code, reason string, skip bool) {
	var conflict *ownershipConflict
	if errors.As(err, &conflict) {
		return "ownership_conflict", fmt.Sprintf("已归属其他账号 ID %d（%s），保留原数据，未覆盖归属。", conflict.OwnerID, conflict.Registrar), true
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		// Do not expose SQL statements, credentials or untrusted raw payloads.
		switch me.Number {
		case 1062:
			return "db_duplicate", "数据库唯一键冲突（1062）", false
		case 1406:
			return "db_too_long", "字段内容超过数据库长度（1406）", false
		case 1292:
			return "db_invalid_value", "数据库字段的日期或数值无效（1292）", false
		case 1452:
			return "db_foreign_key", "数据库关联记录不存在（1452）", false
		case 1205, 1213:
			return "db_lock", fmt.Sprintf("数据库锁等待或死锁（%d）", me.Number), false
		default:
			return "db_write", fmt.Sprintf("数据库写入失败（MySQL %d）", me.Number), false
		}
	}
	return "db_write", "数据库操作失败，请检查后端日志及数据库连接", false
}

func clampText(s string, max int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func migrateV121(db *sql.DB) error {
	for _, col := range []string{"skipped_count", "failed_count"} {
		var n int
		if e := db.QueryRow("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='sync_runs' AND column_name=?", col).Scan(&n); e != nil {
			return e
		}
		if n == 0 {
			if _, e := db.Exec("ALTER TABLE sync_runs ADD COLUMN " + col + " INT NOT NULL DEFAULT 0"); e != nil {
				return e
			}
		}
	}
	_, e := db.Exec(`CREATE TABLE IF NOT EXISTS sync_issues (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		run_id BIGINT NOT NULL,
		domain_name VARCHAR(253) NOT NULL DEFAULT '',
		code VARCHAR(40) NOT NULL,
		reason VARCHAR(500) NOT NULL,
		skipped BOOLEAN NOT NULL DEFAULT FALSE,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		INDEX(run_id,id),
		FOREIGN KEY(run_id) REFERENCES sync_runs(id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`)
	return e
}
