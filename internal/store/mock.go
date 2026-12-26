package store

import (
	"database/sql"
	"fmt"
	"strings"

	"it-ops-tookits/internal/model"
)

const mockProfileCols = `id, name, host, port, community, task_id, include_oids_json, table_rows, auto_system_group, objects_json, created_at, updated_at`

func scanMockProfile(sc interface{ Scan(...any) error }) (model.MockProfile, error) {
	var p model.MockProfile
	var auto int
	err := sc.Scan(&p.ID, &p.Name, &p.Host, &p.Port, &p.Community, &p.TaskID, &p.IncludeOidsJSON,
		&p.TableRows, &auto, &p.ObjectsJSON, &p.CreatedAt, &p.UpdatedAt)
	p.AutoSystemGroup = auto != 0
	return p, err
}

// ListMockProfiles 返回全部 mock 配置档（按 id 升序）。
func (s *Store) ListMockProfiles() ([]model.MockProfile, error) {
	rows, err := s.db.Query(`SELECT ` + mockProfileCols + ` FROM mock_profiles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MockProfile{}
	for rows.Next() {
		p, err := scanMockProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetMockProfile 按 ID 读取配置档；不存在返回 (nil, nil)。
func (s *Store) GetMockProfile(id int64) (*model.MockProfile, error) {
	row := s.db.QueryRow(`SELECT `+mockProfileCols+` FROM mock_profiles WHERE id = ?`, id)
	p, err := scanMockProfile(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SaveMockProfile 保存配置档：ID==0 新建，否则更新。返回配置档 ID。
func (s *Store) SaveMockProfile(p *model.MockProfile) (int64, error) {
	now := model.NowStamp()
	auto := 0
	if p.AutoSystemGroup {
		auto = 1
	}
	if p.Host == "" {
		p.Host = "0.0.0.0"
	}
	if p.Port == 0 {
		p.Port = 1161
	}
	if p.Community == "" {
		p.Community = "public"
	}
	if p.TableRows <= 0 {
		p.TableRows = 3
	}
	if p.IncludeOidsJSON == "" {
		p.IncludeOidsJSON = "[]"
	}
	if p.ObjectsJSON == "" {
		p.ObjectsJSON = "[]"
	}
	if p.ID == 0 {
		res, err := s.db.Exec(
			`INSERT INTO mock_profiles (name, host, port, community, task_id, include_oids_json, table_rows, auto_system_group, objects_json, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.Name, p.Host, p.Port, p.Community, p.TaskID, p.IncludeOidsJSON, p.TableRows, auto, p.ObjectsJSON, now, now)
		if err != nil {
			return 0, fmt.Errorf("新建配置档失败: %w", err)
		}
		p.ID, _ = res.LastInsertId()
		p.CreatedAt, p.UpdatedAt = now, now
		return p.ID, nil
	}
	_, err := s.db.Exec(
		`UPDATE mock_profiles SET name = ?, host = ?, port = ?, community = ?, task_id = ?, include_oids_json = ?, table_rows = ?, auto_system_group = ?, objects_json = ?, updated_at = ? WHERE id = ?`,
		p.Name, p.Host, p.Port, p.Community, p.TaskID, p.IncludeOidsJSON, p.TableRows, auto, p.ObjectsJSON, now, p.ID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, fmt.Errorf("配置档名称 %q 已存在", p.Name)
		}
		return 0, fmt.Errorf("更新配置档失败: %w", err)
	}
	p.UpdatedAt = now
	return p.ID, nil
}

// DeleteMockProfile 删除配置档。
func (s *Store) DeleteMockProfile(id int64) error {
	_, err := s.db.Exec(`DELETE FROM mock_profiles WHERE id = ?`, id)
	return err
}
