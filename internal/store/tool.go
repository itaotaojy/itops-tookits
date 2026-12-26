package store

import (
	"database/sql"
	"fmt"

	"it-ops-tookits/internal/model"
)

// CreateToolRun 新建一条工具运行记录（status=running），返回 run_id。
func (s *Store) CreateToolRun(toolID, sourcePath string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO tool_runs (tool_id, source_path, status, created_at) VALUES (?, ?, 'running', ?)`,
		toolID, sourcePath, model.NowStamp())
	if err != nil {
		return 0, fmt.Errorf("创建工具运行记录失败: %w", err)
	}
	return res.LastInsertId()
}

// FinishToolRun 收尾工具运行记录。
func (s *Store) FinishToolRun(runID int64, status string, total, success, failed int) error {
	_, err := s.db.Exec(
		`UPDATE tool_runs SET status = ?, total = ?, success = ?, failed = ?, finished_at = ? WHERE id = ?`,
		status, total, success, failed, model.NowStamp(), runID)
	return err
}

const toolRunCols = `id, tool_id, source_path, status, total, success, failed, created_at, COALESCE(finished_at, '')`

func scanToolRun(sc interface{ Scan(...any) error }) (model.ToolRun, error) {
	var r model.ToolRun
	err := sc.Scan(&r.ID, &r.ToolID, &r.SourcePath, &r.Status, &r.Total, &r.Success, &r.Failed, &r.CreatedAt, &r.FinishedAt)
	return r, err
}

// ListToolRuns 分页查询某工具的运行记录（按 id 倒序）。
func (s *Store) ListToolRuns(toolID string, page, size int) ([]model.ToolRun, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tool_runs WHERE tool_id = ?`, toolID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT `+toolRunCols+` FROM tool_runs WHERE tool_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`,
		toolID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.ToolRun{}
	for rows.Next() {
		r, err := scanToolRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// GetToolRun 读取单条运行记录；不存在返回 (nil, nil)。
func (s *Store) GetToolRun(runID int64) (*model.ToolRun, error) {
	row := s.db.QueryRow(`SELECT `+toolRunCols+` FROM tool_runs WHERE id = ?`, runID)
	r, err := scanToolRun(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// DeleteToolRun 删除运行记录及其结果数据。
func (s *Store) DeleteToolRun(runID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM syslog_events WHERE run_id = ?`,
		`DELETE FROM ipmi_records WHERE run_id = ?`,
		`DELETE FROM tool_runs WHERE id = ?`,
	} {
		if _, err := tx.Exec(q, runID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- syslog_events ----------

// InsertSyslogEvents 单事务批量写入 syslog 事件。
func (s *Store) InsertSyslogEvents(runID int64, events []model.SyslogEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO syslog_events (run_id, ts, host, facility, severity, tag, content, raw) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range events {
		if _, err := stmt.Exec(runID, e.Ts, e.Host, e.Facility, e.Severity, e.Tag, e.Content, e.Raw); err != nil {
			return fmt.Errorf("写入 syslog 事件失败: %w", err)
		}
	}
	return tx.Commit()
}

// QuerySyslogEvents 分页查询某次运行的 syslog 事件。severity < 0 表示不过滤；search 匹配 host/tag/content。
func (s *Store) QuerySyslogEvents(runID int64, severity int, search string, page, size int) ([]model.SyslogEvent, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	where := ` WHERE run_id = ?`
	args := []any{runID}
	if severity >= 0 {
		where += ` AND severity = ?`
		args = append(args, severity)
	}
	if search != "" {
		where += ` AND (host LIKE ? OR tag LIKE ? OR content LIKE ?)`
		like := "%" + search + "%"
		args = append(args, like, like, like)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM syslog_events`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT id, run_id, ts, host, facility, severity, tag, content, raw FROM syslog_events` + where + ` ORDER BY id LIMIT ? OFFSET ?`
	args = append(args, size, (page-1)*size)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.SyslogEvent{}
	for rows.Next() {
		var e model.SyslogEvent
		if err := rows.Scan(&e.ID, &e.RunID, &e.Ts, &e.Host, &e.Facility, &e.Severity, &e.Tag, &e.Content, &e.Raw); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// ---------- ipmi_records ----------

// InsertIpmiRecords 单事务批量写入 IPMI 解析记录。
func (s *Store) InsertIpmiRecords(runID int64, recs []model.IpmiRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO ipmi_records (run_id, record_kind, name, value, units, status, entity, raw) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range recs {
		if _, err := stmt.Exec(runID, r.RecordKind, r.Name, r.Value, r.Units, r.Status, r.Entity, r.Raw); err != nil {
			return fmt.Errorf("写入 IPMI 记录失败: %w", err)
		}
	}
	return tx.Commit()
}

// QueryIpmiRecords 分页查询某次运行的 IPMI 记录（kind 为空不过滤；search 匹配 name/value）。
func (s *Store) QueryIpmiRecords(runID int64, kind, search string, page, size int) ([]model.IpmiRecord, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	where := ` WHERE run_id = ?`
	args := []any{runID}
	if kind != "" {
		where += ` AND record_kind = ?`
		args = append(args, kind)
	}
	if search != "" {
		where += ` AND (name LIKE ? OR value LIKE ?)`
		like := "%" + search + "%"
		args = append(args, like, like)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ipmi_records`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT id, run_id, record_kind, name, value, units, status, entity, raw FROM ipmi_records` + where + ` ORDER BY id LIMIT ? OFFSET ?`
	args = append(args, size, (page-1)*size)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.IpmiRecord{}
	for rows.Next() {
		var r model.IpmiRecord
		if err := rows.Scan(&r.ID, &r.RunID, &r.RecordKind, &r.Name, &r.Value, &r.Units, &r.Status, &r.Entity, &r.Raw); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ---------- tool_profiles（通用配置档：syslog 发送器 / ipmi mock 等） ----------

// ListToolProfiles 返回某工具的全部配置档。
func (s *Store) ListToolProfiles(toolID string) ([]model.ToolProfile, error) {
	rows, err := s.db.Query(`SELECT id, tool_id, name, config_json, created_at, updated_at FROM tool_profiles WHERE tool_id = ? ORDER BY id`, toolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ToolProfile{}
	for rows.Next() {
		var p model.ToolProfile
		if err := rows.Scan(&p.ID, &p.ToolID, &p.Name, &p.ConfigJSON, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveToolProfile 保存通用配置档（同 tool_id 下按 name 唯一）。
func (s *Store) SaveToolProfile(p *model.ToolProfile) (int64, error) {
	now := model.NowStamp()
	if p.ConfigJSON == "" {
		p.ConfigJSON = "{}"
	}
	if p.ID == 0 {
		res, err := s.db.Exec(`INSERT INTO tool_profiles (tool_id, name, config_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			p.ToolID, p.Name, p.ConfigJSON, now, now)
		if err != nil {
			return 0, fmt.Errorf("保存配置档失败: %w", err)
		}
		p.ID, _ = res.LastInsertId()
		p.CreatedAt, p.UpdatedAt = now, now
		return p.ID, nil
	}
	_, err := s.db.Exec(`UPDATE tool_profiles SET name = ?, config_json = ?, updated_at = ? WHERE id = ? AND tool_id = ?`,
		p.Name, p.ConfigJSON, now, p.ID, p.ToolID)
	if err != nil {
		return 0, fmt.Errorf("更新配置档失败: %w", err)
	}
	p.UpdatedAt = now
	return p.ID, nil
}

// DeleteToolProfile 删除通用配置档。
func (s *Store) DeleteToolProfile(toolID string, id int64) error {
	_, err := s.db.Exec(`DELETE FROM tool_profiles WHERE id = ? AND tool_id = ?`, id, toolID)
	return err
}
