// Package mibparse 是内置工具「MIB 解析」：解析任务页（spawn mib_service.py）+ 结果浏览（表格/树/导出）。
//
// Python 后端（python/mib_service.py 等）零改动复用：事件契约见 docs/design（C1-C8）。
package mibparse

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

// Tool 是 MIB 解析工具实例（持有当前选择的查询条件与运行中的子进程句柄）。
type Tool struct {
	st   *store.Store
	root string

	mu     sync.Mutex
	taskID int64  // 结果浏览/树当前选中的任务
	search string // 结果浏览当前搜索词

	runMu  sync.Mutex
	curP   *proc.Proc
	curCxl context.CancelFunc

	// OID 树内存缓存（按任务 ID 构建一次；懒加载子节点）
	treeMu     sync.Mutex
	treeTaskID int64
	treeRoot   *oidTrie
}

// New 创建 MIB 解析工具。
func New(st *store.Store, projectRoot string) *Tool {
	return &Tool{st: st, root: projectRoot}
}

// Descriptor 工具描述：3 个页签（解析任务 / 结果浏览 / OID 树）。
func (t *Tool) Descriptor() tool.Descriptor {
	return tool.Descriptor{
		ID:    "mib-parse",
		Group: tool.GroupParse,
		Name:  "MIB 解析",
		Icon:  "mib",
		Kind:  "builtin",
		Order: 1,
		Pages: []tool.Page{
			{
				ID:    "tasks",
				Title: "解析任务",
				Views: []tool.ViewSpec{
					{
						ID: "task-form", Kind: tool.ViewForm, Title: "发起解析",
						Form: &tool.FormSpec{
							Note: "输入 MIB 文件目录（递归解析 *.mib / *.txt 等）或单个文件路径。Python 解释器在设置页配置。",
							Fields: []tool.Field{
								{Key: "source", Label: "目录 / 文件路径", Kind: "text", Placeholder: `例如 mib-parser\tmp\all_mibs`},
								{Key: "no_http", Label: "禁止网络下载依赖（--no-http）", Kind: "bool", Default: "true"},
							},
							Buttons: []tool.Button{
								{ActionID: "parse", Label: "开始解析", Primary: true},
								{ActionID: "cancel", Label: "取消当前解析", Danger: true},
							},
						},
					},
					{
						ID: "profiles", Kind: tool.ViewProfiles, Title: "解析任务",
						Profiles: &tool.ProfilesSpec{
							Source:   t.sourceTaskEntries,
							Empty:    "（暂无解析任务；点击「新建任务」填写 MIB 路径并开始解析）",
							NewLabel: "新建任务",
							Actions: []tool.ProfileAction{
								{ActionID: "query", Label: "查看结果", Primary: true, LoadEntry: true},
								{ActionID: "delete_task", Label: "删除", Danger: true},
							},
						},
					},
					{
						ID: "task-log", Kind: tool.ViewLog, Title: "解析日志",
						Log: &tool.LogSpec{Title: "解析日志"},
					},
				},
			},
			{
				ID:    "results",
				Title: "结果浏览",
				Views: []tool.ViewSpec{
					{
						ID: "result-form", Kind: tool.ViewForm, Title: "查询条件",
						Form: &tool.FormSpec{
							Fields: []tool.Field{
								{Key: "task_id", Label: "解析任务", Kind: "enum", OptionsFn: t.taskOptions},
								{Key: "search", Label: "搜索（名称 / OID / 模块）", Kind: "text", Placeholder: "例如 ifType"},
							},
							Buttons: []tool.Button{
								{ActionID: "query", Label: "查询", Primary: true},
								{ActionID: "export_csv", Label: "导出 CSV"},
								{ActionID: "export_json", Label: "导出 JSON"},
							},
						},
					},
					{
						ID: "result-table", Kind: tool.ViewTable, Title: "OID 条目",
						Table: &tool.TableSpec{
							PageSize: 50,
							Empty:    "（先在上方选择任务并点击查询；或该任务没有匹配的 OID）",
							Columns: []tool.Column{
								{Title: "对象名称", Width: 240},
								{Title: "OID", Width: 220},
								{Title: "数据类型", Width: 100},
								{Title: "模块", Width: 110},
								{Title: "描述"},
							},
							Source: t.sourceOids,
						},
					},
				},
			},
			{
				ID:    "tree",
				Title: "OID 树",
				Views: []tool.ViewSpec{
					{
						ID: "tree-form", Kind: tool.ViewForm, Title: "选择任务",
						Form: &tool.FormSpec{
							Fields: []tool.Field{
								{Key: "task_id", Label: "解析任务", Kind: "enum", OptionsFn: t.taskOptions},
							},
							Buttons: []tool.Button{{ActionID: "query", Label: "加载树", Primary: true}},
						},
					},
					{
						ID: "oid-tree", Kind: tool.ViewTree, Title: "OID 树",
						Tree: &tool.TreeSpec{
							Title:      "OID 前缀树",
							Selectable: true,
							Root:       t.treeRoots,
							Children:   t.treeChildren,
						},
					},
				},
			},
		},
	}
}

// Actions 动作清单。
func (t *Tool) Actions() []tool.Action {
	return []tool.Action{
		{ID: "parse", Label: "开始解析", PageID: "tasks", LongRunning: true, Run: t.actionParse},
		{ID: "cancel", Label: "取消解析", PageID: "tasks", Run: t.actionCancel},
		// query / export_* 统一归属 tasks 页：F 仪器台固定停在 tasks 页（日志视图 task-log），
		// 否则 startAction 会因 PageID 不一致强制切换页签并使日志写入空视图。
		{ID: "query", Label: "查询", PageID: "tasks", Run: t.actionQuery},
		{ID: "export_csv", Label: "导出 CSV", PageID: "tasks", Run: t.actionExport(true)},
		{ID: "export_json", Label: "导出 JSON", PageID: "tasks", Run: t.actionExport(false)},
		{ID: "delete_task", Label: "删除任务", PageID: "tasks", Run: t.actionDeleteTask},
	}
}

// taskOptions 动态枚举：解析任务列表（"ID · 源路径"）。
func (t *Tool) taskOptions() []string {
	tasks, _, err := t.st.ListParseTasks("", 1, 200)
	if err != nil || len(tasks) == 0 {
		return []string{"（暂无任务）"}
	}
	out := make([]string, 0, len(tasks))
	for _, tk := range tasks {
		name := tk.SourcePath
		if len(name) > 60 {
			name = "…" + name[len(name)-59:]
		}
		out = append(out, fmt.Sprintf("%d · %s", tk.ID, name))
	}
	return out
}

// parseTaskID 从枚举值 "12 · xxx" 解析出任务 ID；失败返回 0。
func parseTaskID(v string) int64 {
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " · "); i > 0 {
		v = v[:i]
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// setQuery 记录结果浏览当前查询条件（query 动作调用）。
func (t *Tool) setQuery(taskID int64, search string) {
	t.mu.Lock()
	t.taskID = taskID
	t.search = strings.TrimSpace(search)
	t.mu.Unlock()
}

func (t *Tool) query() (int64, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.taskID, t.search
}

// setRunning 记录当前解析子进程句柄（供取消）。
func (t *Tool) setRunning(p *proc.Proc, cxl context.CancelFunc) {
	t.runMu.Lock()
	t.curP = p
	t.curCxl = cxl
	t.runMu.Unlock()
}

func (t *Tool) clearRunning() {
	t.runMu.Lock()
	t.curP = nil
	t.curCxl = nil
	t.runMu.Unlock()
}

// scriptPath 返回 python 目录下的脚本路径。
func (t *Tool) scriptPath(name string) string {
	return filepath.Join(t.root, "python", name)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var (
	_ tool.Tool          = (*Tool)(nil)
	_ tool.ProfileLoader = (*Tool)(nil)
)
