// Package store 是 SQLite 持久化层。
//
// 关键约束（见 docs 设计文档）：
//   - 旧 5 表（parse_tasks/parse_files/oid_entries/settings/mock_profiles）的 DDL 与旧 Tauri 客户端
//     app/src-tauri/src/db.rs 一字不改，保证旧库（%APPDATA%\com.whst-t.mib-parser\mib_parser.db）直接打开。
//   - 新 4 表（tool_runs/syslog_events/ipmi_records/tool_profiles）全部 IF NOT EXISTS 幂等创建。
//   - 建表/迁移错误必须上抛并记录，不允许静默吞掉（规约 R12）。
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Store 持有数据库连接。SQLite 单写者：连接池上限 1（与 db.rs 的 max_connections(1) 一致）。
type Store struct {
	db   *sql.DB
	path string
}

// Open 打开（或创建）数据库文件并执行建表迁移（幂等）。path 可为 ":memory:" 供测试。
func Open(path string) (*Store, error) {
	dsn := path
	if path == ":memory:" {
		dsn = "file::memory:?_pragma=busy_timeout(5000)"
	} else {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("创建数据库目录失败: %w", err)
			}
		}
		dsn = "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// DB 返回底层连接（供测试或高级查询使用）。
func (s *Store) DB() *sql.DB { return s.db }

// Path 返回数据库文件路径。
func (s *Store) Path() string { return s.path }

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// schemaStatements 是全部建表/建索引语句。
// 前 5 张表与旧客户端 db.rs 完全一致（零改动红线）；后 4 张为工具箱新域表。
var schemaStatements = []string{
	// ---------- 旧 5 表（与 app/src-tauri/src/db.rs 逐字一致） ----------
	`CREATE TABLE IF NOT EXISTS parse_tasks (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            source_path TEXT NOT NULL,
            mode TEXT NOT NULL,
            no_http INTEGER NOT NULL DEFAULT 0,
            status TEXT NOT NULL DEFAULT 'running',
            total_files INTEGER NOT NULL DEFAULT 0,
            success_files INTEGER NOT NULL DEFAULT 0,
            failed_files INTEGER NOT NULL DEFAULT 0,
            total_oids INTEGER NOT NULL DEFAULT 0,
            created_at TEXT NOT NULL,
            finished_at TEXT
        )`,
	`CREATE TABLE IF NOT EXISTS parse_files (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            task_id INTEGER NOT NULL REFERENCES parse_tasks(id),
            file_name TEXT NOT NULL,
            module_name TEXT NOT NULL DEFAULT '',
            status TEXT NOT NULL DEFAULT 'pending',
            oid_count INTEGER NOT NULL DEFAULT 0,
            error TEXT
        )`,
	`CREATE TABLE IF NOT EXISTS oid_entries (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            task_id INTEGER NOT NULL REFERENCES parse_tasks(id),
            file_id INTEGER NOT NULL REFERENCES parse_files(id),
            mib_module TEXT NOT NULL DEFAULT '',
            name TEXT NOT NULL,
            oid TEXT NOT NULL DEFAULT '',
            description TEXT NOT NULL DEFAULT '',
            data_type TEXT NOT NULL DEFAULT '',
            value_mapping_json TEXT NOT NULL DEFAULT '[]',
            index_fields_json TEXT NOT NULL DEFAULT '[]',
            device_type TEXT NOT NULL DEFAULT '',
            brand TEXT NOT NULL DEFAULT ''
        )`,
	`CREATE TABLE IF NOT EXISTS settings (
            key TEXT PRIMARY KEY,
            value TEXT NOT NULL
        )`,
	`CREATE TABLE IF NOT EXISTS mock_profiles (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            name TEXT NOT NULL UNIQUE,
            host TEXT NOT NULL DEFAULT '0.0.0.0',
            port INTEGER NOT NULL DEFAULT 1161,
            community TEXT NOT NULL DEFAULT 'public',
            task_id INTEGER NOT NULL DEFAULT 0,
            include_oids_json TEXT NOT NULL DEFAULT '[]',
            table_rows INTEGER NOT NULL DEFAULT 3,
            auto_system_group INTEGER NOT NULL DEFAULT 1,
            objects_json TEXT NOT NULL DEFAULT '[]',
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
        )`,
	// ---------- 新 4 表（工具箱扩展） ----------
	`CREATE TABLE IF NOT EXISTS tool_runs (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            tool_id TEXT NOT NULL,
            source_path TEXT NOT NULL,
            status TEXT NOT NULL DEFAULT 'running',
            total INTEGER NOT NULL DEFAULT 0,
            success INTEGER NOT NULL DEFAULT 0,
            failed INTEGER NOT NULL DEFAULT 0,
            created_at TEXT NOT NULL,
            finished_at TEXT NOT NULL DEFAULT ''
        )`,
	`CREATE TABLE IF NOT EXISTS syslog_events (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            run_id INTEGER NOT NULL,
            ts TEXT NOT NULL DEFAULT '',
            host TEXT NOT NULL DEFAULT '',
            facility INTEGER NOT NULL DEFAULT 0,
            severity INTEGER NOT NULL DEFAULT 0,
            tag TEXT NOT NULL DEFAULT '',
            content TEXT NOT NULL DEFAULT '',
            raw TEXT NOT NULL DEFAULT ''
        )`,
	`CREATE TABLE IF NOT EXISTS ipmi_records (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            run_id INTEGER NOT NULL,
            record_kind TEXT NOT NULL,
            name TEXT NOT NULL DEFAULT '',
            value TEXT NOT NULL DEFAULT '',
            units TEXT NOT NULL DEFAULT '',
            status TEXT NOT NULL DEFAULT '',
            entity TEXT NOT NULL DEFAULT '',
            raw TEXT NOT NULL DEFAULT ''
        )`,
	`CREATE TABLE IF NOT EXISTS tool_profiles (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            tool_id TEXT NOT NULL,
            name TEXT NOT NULL,
            config_json TEXT NOT NULL DEFAULT '{}',
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            UNIQUE(tool_id, name)
        )`,
	// ---------- 索引（IF NOT EXISTS 幂等） ----------
	`CREATE INDEX IF NOT EXISTS idx_oid_entries_task ON oid_entries(task_id)`,
	`CREATE INDEX IF NOT EXISTS idx_oid_entries_oid ON oid_entries(oid)`,
	`CREATE INDEX IF NOT EXISTS idx_oid_entries_name ON oid_entries(name)`,
	`CREATE INDEX IF NOT EXISTS idx_parse_files_task ON parse_files(task_id)`,
	`CREATE INDEX IF NOT EXISTS idx_tool_runs_tool ON tool_runs(tool_id)`,
	`CREATE INDEX IF NOT EXISTS idx_syslog_run ON syslog_events(run_id)`,
	`CREATE INDEX IF NOT EXISTS idx_syslog_sev ON syslog_events(severity)`,
	`CREATE INDEX IF NOT EXISTS idx_ipmi_run ON ipmi_records(run_id)`,
	`CREATE INDEX IF NOT EXISTS idx_ipmi_kind ON ipmi_records(record_kind)`,
}

// migrate 建表 + 建索引，全部幂等；任一失败直接返回错误（R12）。
func (s *Store) migrate() error {
	for _, stmt := range schemaStatements {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("数据库迁移失败 [%s]: %w", firstLine(stmt), err)
		}
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
