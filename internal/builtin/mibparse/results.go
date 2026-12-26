package mibparse

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/tool"
)

// sourceTaskEntries 任务卡片数据源：按源路径 / 任务号模糊过滤。
func (t *Tool) sourceTaskEntries(filter string) ([]tool.ProfileEntry, error) {
	tasks, _, err := t.st.ListParseTasks(filter, 1, 200)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	out := make([]tool.ProfileEntry, 0, len(tasks))
	for _, tk := range tasks {
		title := fmt.Sprintf("任务 #%d", tk.ID)
		if needle != "" && !strings.Contains(strings.ToLower(tk.SourcePath), needle) &&
			!strings.Contains(strings.ToLower(title), needle) {
			continue
		}
		out = append(out, tool.ProfileEntry{
			ID:     fmt.Sprint(tk.ID),
			Title:  title,
			Sub:    tk.SourcePath,
			Status: tool.NormalizeRunStatus(tk.Status),
			Meta: []string{
				fmt.Sprintf("成功 %d / 失败 %d", tk.SuccessFiles, tk.FailedFiles),
				fmt.Sprintf("OID %d", tk.TotalOids),
				tk.CreatedAt,
			},
		})
	}
	return out, nil
}

// LoadEntry 按任务 ID 回填查询表单（实现 tool.ProfileLoader）。
func (t *Tool) LoadEntry(id string) (map[string]any, error) {
	taskID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || taskID <= 0 {
		return nil, fmt.Errorf("任务 ID 非法: %s", id)
	}
	return map[string]any{"task_id": strconv.FormatInt(taskID, 10)}, nil
}

// actionDeleteTask 删除任务及其 OID 条目 / 文件记录（行内动作按 _entry_id 定位）。
func (t *Tool) actionDeleteTask(ctx context.Context, params map[string]any, sink tool.Sink) error {
	id := strings.TrimSpace(tool.ParamString(params, "_entry_id", ""))
	if id == "" {
		id = strings.TrimSpace(tool.ParamString(params, "task_id", ""))
	}
	taskID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || taskID <= 0 {
		return fmt.Errorf("任务 ID 不能为空")
	}
	if err := t.st.DeleteParseTask(taskID); err != nil {
		return err
	}
	t.invalidateTree()
	sink.Log("ok", fmt.Sprintf("任务 #%d 已删除", taskID))
	sink.Toast("任务已删除", true)
	sink.Refresh()
	return nil
}

// sourceOids 结果表格数据源（分页 50）：按当前任务 + 搜索词查询 OID 条目。
// 表格筛选框（filter）优先于表单搜索词。
func (t *Tool) sourceOids(page int, filter string) (rows [][]string, total int, err error) {
	taskID, search := t.query()
	if taskID == 0 {
		return nil, 0, nil
	}
	q := search
	if filter != "" {
		q = filter
	}
	oids, total, err := t.st.QueryOids(taskID, q, page, 50)
	if err != nil {
		return nil, 0, err
	}
	for _, o := range oids {
		rows = append(rows, []string{
			o.Name,
			o.Oid,
			o.DataType,
			o.MibModule,
			truncate(o.Description, 120),
		})
	}
	return rows, total, nil
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

var _ = model.OidEntry{}
var _ = tool.ViewTable
