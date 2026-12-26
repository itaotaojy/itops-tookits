package store

import (
	"database/sql"
	"fmt"

	"it-ops-tookits/internal/model"
)

// CreateParseTask 新建一条解析任务（status=running），返回任务 ID。
func (s *Store) CreateParseTask(sourcePath, mode string, noHTTP bool) (int64, error) {
	noHTTPInt := 0
	if noHTTP {
		noHTTPInt = 1
	}
	res, err := s.db.Exec(
		`INSERT INTO parse_tasks (source_path, mode, no_http, status, created_at) VALUES (?, ?, ?, 'running', ?)`,
		sourcePath, mode, noHTTPInt, model.NowStamp())
	if err != nil {
		return 0, fmt.Errorf("创建解析任务失败: %w", err)
	}
	return res.LastInsertId()
}

const parseTaskCols = `id, source_path, mode, no_http, status, total_files, success_files, failed_files, total_oids, created_at, COALESCE(finished_at, '')`

func scanParseTask(sc interface{ Scan(...any) error }) (model.ParseTask, error) {
	var t model.ParseTask
	var noHTTP int
	err := sc.Scan(&t.ID, &t.SourcePath, &t.Mode, &noHTTP, &t.Status, &t.TotalFiles, &t.SuccessFiles,
		&t.FailedFiles, &t.TotalOids, &t.CreatedAt, &t.FinishedAt)
	t.NoHTTP = noHTTP != 0
	return t, err
}

// GetParseTask 按 ID 读取解析任务；不存在返回 (nil, nil)。
func (s *Store) GetParseTask(id int64) (*model.ParseTask, error) {
	row := s.db.QueryRow(`SELECT `+parseTaskCols+` FROM parse_tasks WHERE id = ?`, id)
	t, err := scanParseTask(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListParseTasks 分页查询任务列表（按 id 倒序）。search 非空时按 source_path 模糊匹配。
func (s *Store) ListParseTasks(search string, page, size int) ([]model.ParseTask, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	where := ""
	args := []any{}
	if search != "" {
		where = ` WHERE source_path LIKE ?`
		args = append(args, "%"+search+"%")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM parse_tasks`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + parseTaskCols + ` FROM parse_tasks` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, size, (page-1)*size)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.ParseTask{}
	for rows.Next() {
		t, err := scanParseTask(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

// FinishParseTask 收尾解析任务：更新状态与汇总计数。
func (s *Store) FinishParseTask(taskID int64, status string, successFiles, failedFiles, totalOids int) error {
	_, err := s.db.Exec(
		`UPDATE parse_tasks SET status = ?, success_files = ?, failed_files = ?, total_oids = ?, finished_at = ? WHERE id = ?`,
		status, successFiles, failedFiles, totalOids, model.NowStamp(), taskID)
	return err
}

// UpdateParseTaskTotalFiles 设置任务的文件总数（解析启动时可由调用方写入）。
func (s *Store) UpdateParseTaskTotalFiles(taskID int64, total int) error {
	_, err := s.db.Exec(`UPDATE parse_tasks SET total_files = ? WHERE id = ?`, total, taskID)
	return err
}

// DeleteParseTask 删除任务及其 oid_entries / parse_files（与旧客户端 delete_task 一致）。
func (s *Store) DeleteParseTask(taskID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM oid_entries WHERE task_id = ?`,
		`DELETE FROM parse_files WHERE task_id = ?`,
		`DELETE FROM parse_tasks WHERE id = ?`,
	} {
		if _, err := tx.Exec(q, taskID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// InsertParseFile 记录一个正在解析的文件（status=parsing），返回 file_id。
func (s *Store) InsertParseFile(taskID int64, fileName, moduleName string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO parse_files (task_id, file_name, module_name, status) VALUES (?, ?, ?, 'parsing')`,
		taskID, fileName, moduleName)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestParsingFile 取该任务下指定文件名最近一条 parsing 记录；没有返回 0。
func (s *Store) LatestParsingFile(taskID int64, fileName string) (int64, error) {
	var id int64
	err := s.db.QueryRow(
		`SELECT id FROM parse_files WHERE task_id = ? AND file_name = ? ORDER BY id DESC LIMIT 1`,
		taskID, fileName).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// FinishParseFile 更新文件解析结果（成功/失败）。
func (s *Store) FinishParseFile(fileID int64, status string, oidCount int, errMsg string) error {
	_, err := s.db.Exec(`UPDATE parse_files SET status = ?, oid_count = ?, error = ? WHERE id = ?`,
		status, oidCount, errMsg, fileID)
	return err
}

// ListParseFiles 返回任务下全部文件记录。
func (s *Store) ListParseFiles(taskID int64) ([]model.ParseFile, error) {
	rows, err := s.db.Query(
		`SELECT id, task_id, file_name, module_name, status, oid_count, COALESCE(error, '') FROM parse_files WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ParseFile{}
	for rows.Next() {
		var f model.ParseFile
		if err := rows.Scan(&f.ID, &f.TaskID, &f.FileName, &f.ModuleName, &f.Status, &f.OidCount, &f.Error); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

const oidCols = `id, task_id, file_id, mib_module, name, oid, description, data_type, value_mapping_json, index_fields_json, device_type, brand`

func scanOid(sc interface{ Scan(...any) error }) (model.OidEntry, error) {
	var o model.OidEntry
	err := sc.Scan(&o.ID, &o.TaskID, &o.FileID, &o.MibModule, &o.Name, &o.Oid, &o.Description, &o.DataType,
		&o.ValueMappingJSON, &o.IndexFieldsJSON, &o.DeviceType, &o.Brand)
	return o, err
}

// InsertOidEntries 在单事务内批量写入某文件的全部 OID 条目。
func (s *Store) InsertOidEntries(taskID, fileID int64, module string, oids []model.OidEntry) error {
	if len(oids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO oid_entries (task_id, file_id, mib_module, name, oid, description, data_type, value_mapping_json, index_fields_json, device_type, brand)
                             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, o := range oids {
		mod := o.MibModule
		if mod == "" {
			mod = module
		}
		vm := o.ValueMappingJSON
		if vm == "" {
			vm = "[]"
		}
		idx := o.IndexFieldsJSON
		if idx == "" {
			idx = "[]"
		}
		if _, err := stmt.Exec(taskID, fileID, mod, o.Name, o.Oid, o.Description, o.DataType, vm, idx, o.DeviceType, o.Brand); err != nil {
			return fmt.Errorf("写入 OID 条目失败: %w", err)
		}
	}
	return tx.Commit()
}

// QueryOids 分页查询某任务的 OID 条目（按 name 搜索）。返回当页条目与总数。
func (s *Store) QueryOids(taskID int64, search string, page, size int) ([]model.OidEntry, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	where := ` WHERE task_id = ?`
	args := []any{taskID}
	if search != "" {
		where += ` AND (oid LIKE ? OR name LIKE ? OR mib_module LIKE ?)`
		like := "%" + search + "%"
		args = append(args, like, like, like)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM oid_entries`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + oidCols + ` FROM oid_entries` + where + ` ORDER BY id LIMIT ? OFFSET ?`
	args = append(args, size, (page-1)*size)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.OidEntry{}
	for rows.Next() {
		o, err := scanOid(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// AllOids 返回某任务的全部 OID 条目（导出用）。
func (s *Store) AllOids(taskID int64) ([]model.OidEntry, error) {
	rows, err := s.db.Query(`SELECT `+oidCols+` FROM oid_entries WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.OidEntry{}
	for rows.Next() {
		o, err := scanOid(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
