package mibparse

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/proc"
	"it-ops-tookits/internal/tool"
)

// actionParse 启动 mib_service.py 解析子进程，消费 NDJSON 事件流并写库。
func (t *Tool) actionParse(ctx context.Context, params map[string]any, sink tool.Sink) error {
	source := strings.TrimSpace(tool.ParamString(params, "source", ""))
	if source == "" {
		return fmt.Errorf("请输入要解析的目录或文件路径")
	}
	source = filepath.Clean(source)
	fi, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("路径不存在: %s", source)
	}
	mode := "dir"
	if !fi.IsDir() {
		mode = "file"
	}
	noHTTP := tool.ParamBool(params, "no_http", false)

	taskID, err := t.st.CreateParseTask(source, mode, noHTTP)
	if err != nil {
		return err
	}
	sink.Status(fmt.Sprintf("解析任务 #%d 运行中", taskID))
	sink.Log("info", fmt.Sprintf("开始解析任务 #%d（%s）: %s", taskID, mode, source))
	sink.Refresh()

	py, err := appinit.ResolvePython(t.st, t.root)
	if err != nil {
		_ = t.st.FinishParseTask(taskID, "failed", 0, 0, 0)
		sink.Log("error", err.Error())
		sink.Refresh()
		return err
	}
	script := t.scriptPath("mib_service.py")
	if !exists(script) {
		_ = t.st.FinishParseTask(taskID, "failed", 0, 0, 0)
		return fmt.Errorf("未找到解析脚本: %s", script)
	}
	args := []string{script, "parse", "--" + mode, source}
	if noHTTP {
		args = append(args, "--no-http")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sink.Log("info", fmt.Sprintf("解释器: %s", py))

	st := &parseStats{}
	p, err := proc.Start(runCtx, proc.Options{
		Program: py,
		Args:    args,
		Dir:     t.root,
		Env:     []string{"PYTHONIOENCODING=utf-8", "PYTHONUTF8=1"},
	}, func(ev proc.Event) {
		t.handleParseEvent(taskID, ev, st, sink)
	})
	if err != nil {
		_ = t.st.FinishParseTask(taskID, "failed", 0, 0, 0)
		sink.Log("error", "启动解析进程失败: "+err.Error())
		sink.Refresh()
		return err
	}
	t.setRunning(p, cancel)
	waitErr := p.Wait()
	t.clearRunning()

	cancelled := p.Killed() || ctx.Err() != nil
	status := "done"
	if cancelled {
		status = "cancelled"
	}
	if err := t.st.FinishParseTask(taskID, status, st.success, st.failed, st.totalOids); err != nil {
		sink.Log("warn", "更新任务汇总失败: "+err.Error())
	}
	t.invalidateTree() // 解析过程中可能已按旧条目建过树，结束后按最新条目重建
	sink.Refresh()
	if cancelled {
		sink.Status("已取消")
		sink.Log("warn", fmt.Sprintf("解析已取消：成功 %d 个文件，失败 %d 个，OID 共 %d 条", st.success, st.failed, st.totalOids))
		sink.Toast("解析已取消", true)
		return nil
	}
	if waitErr != nil {
		tail := proc.TailText(strings.TrimSpace(p.StderrTail()), 400)
		msg := fmt.Sprintf("解析进程异常退出（exit=%d）", p.ExitCode())
		if tail != "" {
			msg += ": " + tail
		}
		sink.Status("解析失败")
		sink.Log("error", msg)
		sink.Toast("解析进程异常退出", false)
		return fmt.Errorf("%s", msg)
	}
	sink.Status(fmt.Sprintf("解析完成：#%d", taskID))
	sink.Log("ok", fmt.Sprintf("解析完成：成功 %d 个文件，失败 %d 个，OID 共 %d 条", st.success, st.failed, st.totalOids))
	sink.Toast(fmt.Sprintf("解析完成：%d 个文件 / %d 条 OID", st.success, st.totalOids), true)
	return nil
}

// parseStats 解析任务的事件计数（由单个 reader goroutine 写，Wait 后由动作 goroutine 读）。
type parseStats struct {
	success, failed, totalOids int
}

// handleParseEvent 处理 mib_service.py 的 NDJSON 事件（字段契约见 runner.rs）。
func (t *Tool) handleParseEvent(taskID int64, ev proc.Event, st *parseStats, sink tool.Sink) {
	eventName, _ := ev["event"].(string)
	file, _ := ev["file"].(string)
	module, _ := ev["module"].(string)
	switch eventName {
	case "file_start":
		fileID, err := t.st.InsertParseFile(taskID, file, module)
		if err != nil {
			sink.Log("warn", "写入 parse_files 失败: "+err.Error())
		}
		plog("parsing", taskID, file, module, fileID, 0, "")
		sink.Log("info", fmt.Sprintf("开始解析: %s %s", file, module))
	case "file_result":
		oidsAny, _ := ev["oids"].([]any)
		entries := make([]model.OidEntry, 0, len(oidsAny))
		for _, o := range oidsAny {
			m, ok := o.(map[string]any)
			if !ok {
				continue
			}
			entries = append(entries, model.OidEntry{
				Name:             str(m["对象名称"]),
				Oid:              str(m["OID值"]),
				Description:      str(m["描述"]),
				DataType:         str(m["数据类型"]),
				ValueMappingJSON: jsonText(m["值映射"]),
				IndexFieldsJSON:  jsonText(m["索引字段"]),
				DeviceType:       str(m["设备类型"]),
				Brand:            str(m["设备品牌"]),
			})
		}
		fileID, err := t.st.LatestParsingFile(taskID, file)
		if err != nil || fileID == 0 {
			fileID, err = t.st.InsertParseFile(taskID, file, module)
			if err != nil {
				sink.Log("warn", "写入 parse_files 失败: "+err.Error())
			}
		}
		if err := t.st.InsertOidEntries(taskID, fileID, module, entries); err != nil {
			sink.Log("warn", fmt.Sprintf("写入 OID 条目失败(%s): %v", file, err))
		}
		if err := t.st.FinishParseFile(fileID, "success", len(entries), ""); err != nil {
			sink.Log("warn", "更新 parse_files 失败: "+err.Error())
		}
		st.success++
		st.totalOids += len(entries)
		plog("success", taskID, file, module, fileID, len(entries), "")
		sink.Log("ok", fmt.Sprintf("完成: %s  模块 %s  提取 %d 条 OID", file, module, len(entries)))
		sink.Progress(st.success+st.failed, 0)
	case "file_error":
		msg := str(ev["error"])
		st.failed++
		fileID, _ := t.st.InsertParseFile(taskID, file, module)
		if fileID > 0 {
			_ = t.st.FinishParseFile(fileID, "error", 0, msg)
		}
		sink.Log("error", fmt.Sprintf("失败: %s  模块 %s  %s", file, module, msg))
	case "done":
		// 汇总以宿主侧统计为准（与 runner.rs 一致）
	}
}

// plog 是占位钩子：保留扩展点（当前不落额外日志表）。
func plog(status string, taskID int64, file, module string, fileID int64, oids int, errMsg string) {
	_, _, _, _, _, _, _ = status, taskID, file, module, fileID, oids, errMsg
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// jsonText 把事件里的值转成 JSON 文本（缺失时返回 "[]"）。
func jsonText(v any) string {
	if v == nil {
		return "[]"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// actionCancel 取消当前解析（杀掉正在运行的子进程树）。
func (t *Tool) actionCancel(ctx context.Context, params map[string]any, sink tool.Sink) error {
	t.runMu.Lock()
	p := t.curP
	cxl := t.curCxl
	t.runMu.Unlock()
	if p == nil {
		sink.Toast("当前没有正在运行的解析任务", false)
		return nil
	}
	_ = p.Stop()
	if cxl != nil {
		cxl()
	}
	sink.Log("warn", "已请求取消解析（正在停止子进程）")
	return nil
}

// actionQuery 设置结果浏览的查询条件（任务 + 搜索词）并刷新表格/树。
func (t *Tool) actionQuery(ctx context.Context, params map[string]any, sink tool.Sink) error {
	taskID := parseTaskID(tool.ParamString(params, "task_id", ""))
	search := tool.ParamString(params, "search", "")
	t.setQuery(taskID, search)
	sink.Log("info", fmt.Sprintf("查询任务 #%d，搜索 %q", taskID, search))
	sink.Refresh()
	return nil
}

// actionExport 导出当前查询结果（CSV 带 BOM / JSON）到 <项目根>/exports/。
func (t *Tool) actionExport(asCSV bool) func(ctx context.Context, params map[string]any, sink tool.Sink) error {
	return func(ctx context.Context, params map[string]any, sink tool.Sink) error {
		taskID := parseTaskID(tool.ParamString(params, "task_id", ""))
		search := strings.TrimSpace(tool.ParamString(params, "search", ""))
		if taskID == 0 {
			return fmt.Errorf("请先选择解析任务")
		}
		t.setQuery(taskID, search)
		all, err := t.st.AllOids(taskID)
		if err != nil {
			return err
		}
		// 应用搜索过滤（与表格 Source 的 LIKE 语义一致：name/oid/module 包含）
		filtered := make([]model.OidEntry, 0, len(all))
		needle := strings.ToLower(search)
		for _, o := range all {
			if needle == "" || strings.Contains(strings.ToLower(o.Name), needle) ||
				strings.Contains(strings.ToLower(o.Oid), needle) ||
				strings.Contains(strings.ToLower(o.MibModule), needle) {
				filtered = append(filtered, o)
			}
		}
		outDir := filepath.Join(t.root, "exports")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return fmt.Errorf("创建导出目录失败: %w", err)
		}
		stamp := time.Now().Format("20060102-150405")
		var path string
		if asCSV {
			path = filepath.Join(outDir, fmt.Sprintf("oid_task%d_%s.csv", taskID, stamp))
			err = writeCSV(path, filtered)
		} else {
			path = filepath.Join(outDir, fmt.Sprintf("oid_task%d_%s.json", taskID, stamp))
			err = writeJSON(path, filtered)
		}
		if err != nil {
			return err
		}
		sink.Log("ok", fmt.Sprintf("已导出 %d 条 OID → %s", len(filtered), path))
		sink.Toast(fmt.Sprintf("已导出 %d 条 → %s", len(filtered), path), true)
		sink.Refresh()
		return nil
	}
}

func writeCSV(path string, entries []model.OidEntry) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// UTF-8 BOM（Excel 直接打开不乱码）
	if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"对象名称", "OID", "数据类型", "模块", "设备类型", "设备品牌", "值映射", "索引字段", "描述"})
	for _, o := range entries {
		_ = w.Write([]string{o.Name, o.Oid, o.DataType, o.MibModule, o.DeviceType, o.Brand, o.ValueMappingJSON, o.IndexFieldsJSON, o.Description})
	}
	w.Flush()
	return w.Error()
}

func writeJSON(path string, entries []model.OidEntry) error {
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
