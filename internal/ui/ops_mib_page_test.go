package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/model"
)

// seedMibData 往内存库写入历史解析任务（任务 / 文件明细 / OID 条目），供 MIB 仪器台界面测试使用。
// 先写一个旧任务，再写主任务（id 更大 → 默认自动选中主任务）。
func seedMibData(t *testing.T, app *App) (oldID, mainID int64) {
	t.Helper()
	st := app.core.Store

	// 旧任务：#1 单文件成功
	oldID, err := st.CreateParseTask(`D:\mibs\cisco\CISCO-SMI.mib`, "file", true)
	if err != nil {
		t.Fatalf("create old task: %v", err)
	}
	fid, _ := st.InsertParseFile(oldID, "CISCO-SMI.mib", "CISCO-SMI")
	_ = st.FinishParseFile(fid, "success", 1, "")
	_ = st.InsertOidEntries(oldID, fid, "CISCO-SMI", []model.OidEntry{
		{Name: "cisco", Oid: "1.3.6.1.4.1.9", DataType: "Object IDENTIFIER", Description: "cisco root"},
	})
	_ = st.FinishParseTask(oldID, "done", 1, 0, 1)

	// 主任务：#2 目录解析（1 文件成功 + 1 文件失败）
	mainID, err = st.CreateParseTask(`D:\mibs\huawei`, "dir", true)
	if err != nil {
		t.Fatalf("create main task: %v", err)
	}
	f1, _ := st.InsertParseFile(mainID, "IF-MIB.mib", "IF-MIB")
	entries := []model.OidEntry{
		{Name: "ifIndex", Oid: "1.3.6.1.2.1.2.2.1.1", DataType: "Integer32",
			Description: "A unique value, greater than zero, for each interface.", ValueMappingJSON: "[]", IndexFieldsJSON: `["ifIndex"]`},
		{Name: "ifDescr", Oid: "1.3.6.1.2.1.2.2.1.2", DataType: "OCTET STRING",
			Description: "A textual string containing information about the interface.\nThis string should include the name of the manufacturer, the product name and the version of the hardware interface.", ValueMappingJSON: "[]", IndexFieldsJSON: `["ifIndex"]`},
		{Name: "ifType", Oid: "1.3.6.1.2.1.2.2.1.3", DataType: "INTEGER",
			Description: "The type of interface.", ValueMappingJSON: `[{"itemName":"other","itemValue":1},{"itemName":"ethernetCsmacd","itemValue":6},{"itemName":"softwareLoopback","itemValue":24}]`, IndexFieldsJSON: `["ifIndex"]`},
		{Name: "ifOperStatus", Oid: "1.3.6.1.2.1.2.2.1.8", DataType: "INTEGER",
			Description: "The current operational state of the interface.", ValueMappingJSON: `[{"itemName":"up","itemValue":1},{"itemName":"down","itemValue":2},{"itemName":"testing","itemValue":3}]`, IndexFieldsJSON: `["ifIndex"]`},
	}
	if err := st.InsertOidEntries(mainID, f1, "IF-MIB", entries); err != nil {
		t.Fatalf("insert entries: %v", err)
	}
	_ = st.FinishParseFile(f1, "success", len(entries), "")
	f2, _ := st.InsertParseFile(mainID, "RFC-1212.mib", "RFC-1212")
	_ = st.FinishParseFile(f2, "error", 0, "依赖模块 SMIv2-TC 未找到（--no-http 禁止联网下载）\nline 2: import failed")
	_ = st.FinishParseTask(mainID, "done", 1, 1, len(entries))
	return oldID, mainID
}

// waitMib 反复渲染直到条件满足（用于等待后台动作事件写入 UI 状态）。
func waitMib(t *testing.T, tt *ui.Tester, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s；当前文本=%v", what, tt.Texts())
}

// TestMibInstrumentConsoleLayout 仪器台主界面：双栏骨架 + 默认选中最新任务 + 表格 + 状态卡 + 读数盒。
func TestMibInstrumentConsoleLayout(t *testing.T) {
	app, tt, _ := newTestApp(t)
	_, mainID := seedMibData(t, app)

	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatalf("点击 MIB 解析失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-mib-table.png")

	for _, want := range []string{
		"MIB 解析", "MIB PARSE · SMIv1 / SMIv2", "解析台", "历史任务 2", "Python 环境",
		"输入源与解析", "SOURCE · INGEST", "目录 / 文件路径", "选目录", "选文件", "最近",
		"离线解析（--no-http）", "重新解析当前源", "清空", "当前任务读数",
		"结果工作台", "TASK · OID · EXPORT", "OID 表格", "OID 树",
		"OID 条目", "对象名称", "数据类型", "模块", "描述", "导出 CSV", "导出 JSON",
		fmt.Sprintf("任务 #%d 完成 · 部分文件失败", mainID), "失败 1（查看）",
		"ifIndex", "ifDescr", "ifOperStatus", "1.3.6.1.2.1.2.2.1.8", "IF-MIB",
		"每页 50 条", "第 1 / 1 页",
		"节点详情", "解析日志", "文件明细", "开始解析",
	} {
		if !tt.HasText(want) {
			t.Errorf("MIB 仪器台缺少文本 %q", want)
		}
	}
	// 旧的 3 页签内容不应再出现
	for _, gone := range []string{"新建任务", "发起解析", "取消当前解析"} {
		if tt.HasText(gone) {
			t.Errorf("MIB 仪器台不应再出现 %q", gone)
		}
	}

	// 导出 CSV：动作完成后底部显示最近导出路径 + 复制路径
	ts := app.stateFor(app.reg.Get(mibToolID))
	if err := tt.Click("导出 CSV"); err != nil {
		t.Fatalf("点击导出 CSV 失败: %v", err)
	}
	waitMib(t, tt, 5*time.Second, "CSV 导出完成", func() bool {
		return ts.running["export_csv"] == nil && ts.mib.exportPending == "" && strings.HasSuffix(ts.mib.lastExportPath, ".csv")
	})
	tt.Frame()
	csvPath := ts.mib.lastExportPath
	t.Cleanup(func() { _ = os.Remove(csvPath) })
	if _, err := os.Stat(csvPath); err != nil {
		t.Errorf("导出的 CSV 文件不存在: %s (%v)", csvPath, err)
	}
	if !tt.HasText("最近导出："+csvPath) || !tt.HasText("复制路径") {
		t.Errorf("导出后底部应显示最近导出路径与复制路径按钮")
	}
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("点击复制路径失败: %v", err)
	}
	tt.Frame()
	if tt.Clipboard() != csvPath {
		t.Errorf("复制路径应写入剪贴板 %q，实际 %q", csvPath, tt.Clipboard())
	}

	// 深色 + 紧凑窗口（1200×760）下整页仍完整可读
	tt.SetDark(true)
	tt.SetSize(1200, 760)
	tt.Frame()
	tt.Frame()
	saveOpsShot(t, tt, "impl-mib-compact-dark.png")
	for _, want := range []string{"输入源与解析", "结果工作台", "OID 表格", "OID 树", "开始解析", "解析日志", "文件明细"} {
		if !tt.HasText(want) {
			t.Errorf("紧凑深色窗口下缺少文本 %q", want)
		}
	}
}

// TestMibRunningStateShown 解析运行中：左栏不定长进度条 + 当前文件，底部切为「解析中… / 取消解析」。
func TestMibRunningStateShown(t *testing.T) {
	app, tt, _ := newTestApp(t)
	seedMibData(t, app)
	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	ts := app.stateFor(app.reg.Get(mibToolID))
	ts.running["parse"] = func() {}
	ts.mib.runActive = true
	tt.Frame()
	for _, want := range []string{"正在解析 · 已处理 0 个文件", "正在启动 Python 子进程…", "解析中…", "取消解析"} {
		if !tt.HasText(want) {
			t.Errorf("运行中界面缺少文本 %q", want)
		}
	}
	if tt.HasText("开始解析") {
		t.Errorf("运行中应把「开始解析」替换为「解析中…」")
	}
	saveOpsShot(t, tt, "impl-mib-running.png")
	delete(ts.running, "parse")
	tt.Frame()
	if !tt.HasText("开始解析") {
		t.Errorf("取消运行后应恢复「开始解析」")
	}
}

// TestMibDetailTreeAndSearch 点击表格行展开节点详情（完整描述 / 枚举 chips / 索引字段 / 操作按钮），
// OID 树智能聚合（合并段标签 + 展开后定位对象）。
func TestMibDetailTreeAndSearch(t *testing.T) {
	app, tt, _ := newTestApp(t)
	seedMibData(t, app)
	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()

	// 点击表格行 → 展开节点详情
	if err := tt.Click("ifOperStatus"); err != nil {
		t.Fatalf("点击表格行失败: %v", err)
	}
	tt.Frame()
	saveOpsShot(t, tt, "impl-mib-detail.png")
	for _, want := range []string{
		"完整描述", "The current operational state of the interface.",
		"值映射", "up = 1", "down = 2", "testing = 3", "索引字段", "ifIndex",
		"复制 OID", "复制名称", "在树中定位", "表格中查看",
	} {
		if !tt.HasText(want) {
			t.Errorf("节点详情缺少文本 %q", want)
		}
	}

	// 收起节点详情（避免详情标题干扰树节点点击），再切到 OID 树
	if err := tt.Click("节点详情"); err != nil {
		t.Fatalf("收起节点详情失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("OID 树"); err != nil {
		t.Fatalf("切 OID 树失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"OID 前缀树", "智能聚合", "ifEntry", "合并 9 段"} {
		if !tt.HasText(want) {
			t.Errorf("OID 树缺少文本 %q", want)
		}
	}
	// 点击 ifEntry 展开子节点
	if err := tt.Click("ifEntry"); err != nil {
		t.Fatalf("点击 ifEntry 失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"ifIndex", "ifDescr", "ifType", "ifOperStatus"} {
		if !tt.HasText(want) {
			t.Errorf("展开 ifEntry 后缺少文本 %q", want)
		}
	}
	// 关闭智能聚合 → 回到逐段数字弧
	if err := tt.Click("智能聚合"); err != nil {
		t.Fatalf("关闭智能聚合失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("合并 9 段") {
		t.Errorf("关闭智能聚合后不应再出现「合并 9 段」")
	}
	if !tt.HasText("智能聚合") {
		t.Errorf("关闭后仍应保留开关")
	}
	// 重新开启（ifEntry 展开状态保留）→ 点击树中对象节点 → 节点详情出现
	if err := tt.Click("智能聚合"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("ifOperStatus"); err != nil {
		t.Fatalf("点击树节点失败: %v", err)
	}
	tt.Frame()
	saveOpsShot(t, tt, "impl-mib-tree.png")
	if !tt.HasText("在树中定位") || !tt.HasText("up = 1") {
		t.Errorf("点击树中对象节点后应展开节点详情（可选回表格）")
	}

	// 搜索过滤（表格）：通过搜索逻辑只保留命中行（清空搜索 → 4 条；搜 ifOperStatus → 1 条）
	ts := app.stateFor(app.reg.Get(mibToolID))
	st := ts.mib
	if st == nil {
		t.Fatal("mib 状态未初始化")
	}
	st.viewMode = "table"
	mt, ok := app.reg.Get(mibToolID).(*mibparse.Tool)
	if !ok {
		t.Fatal("mib tool 类型不符")
	}
	app.mibApplySearch(mt, st, "ifOperStatus")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("共 1 条") {
		t.Errorf("搜索 ifOperStatus 后应显示 共 1 条，文本=%v", tt.Texts())
	}
	if tt.HasText("ifDescr") && !tt.HasText("ifOperStatus") {
		t.Errorf("搜索结果应包含 ifOperStatus")
	}
	app.mibApplySearch(mt, st, "")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("共 4 条") {
		t.Errorf("清空搜索后应恢复 共 4 条")
	}
}

// TestMibModalsHistoryAndParseValidation 弹层（解析日志 / 文件明细 / Python 环境）+ 历史任务（填入源路径 / 二次确认删除）+ 空源校验。
func TestMibModalsHistoryAndParseValidation(t *testing.T) {
	app, tt, _ := newTestApp(t)
	oldID, mainID := seedMibData(t, app)
	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()

	ts := app.stateFor(app.reg.Get(mibToolID))
	ls := ts.logs["task-log"]
	if ls == nil {
		t.Fatal("缺少 task-log 日志视图")
	}
	ls.append("info", "开始解析任务 #2（dir）: D:\\mibs\\huawei")
	ls.append("ok", "完成: IF-MIB.mib  模块 IF-MIB  提取 4 条 OID")
	ls.append("error", "失败: RFC-1212.mib  模块 RFC-1212  依赖模块 SMIv2-TC 未找到")
	tt.Frame()

	// 解析日志弹层
	if err := tt.Click("解析日志"); err != nil {
		t.Fatalf("打开解析日志失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"缓冲 3 行 · 按级别过滤", "全部", "过程", "成功", "错误", "复制日志", "关闭 ESC", "完成: IF-MIB.mib"} {
		if !tt.HasText(want) {
			t.Errorf("解析日志弹层缺少文本 %q", want)
		}
	}
	saveOpsShot(t, tt, "impl-mib-logs.png")
	if err := tt.Click("错误"); err != nil {
		t.Fatalf("切错误筛选失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("失败: RFC-1212.mib") || tt.HasText("完成: IF-MIB.mib") {
		t.Errorf("错误筛选结果不正确")
	}
	if err := tt.Click("关闭 ESC"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("关闭 ESC") {
		t.Errorf("关闭后日志弹层不应存在")
	}

	// 文件明细弹层（失败优先）
	if err := tt.Click("文件明细"); err != nil {
		t.Fatalf("打开文件明细失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"文件明细", fmt.Sprintf("任务 #%d · parse_files", mainID), "全部 2", "成功 1", "失败 1", "IF-MIB.mib", "RFC-1212.mib", "依赖模块 SMIv2-TC 未找到"} {
		if !tt.HasText(want) {
			t.Errorf("文件明细弹层缺少文本 %q", want)
		}
	}
	saveOpsShot(t, tt, "impl-mib-files.png")
	if err := tt.Click("失败 1"); err != nil {
		t.Fatalf("点失败筛选失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("复制错误信息") || !tt.HasText("在日志中查看") {
		t.Errorf("失败行应展示错误原文与操作按钮")
	}
	if err := tt.Click("在日志中查看"); err != nil {
		t.Fatalf("跳到日志失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("缓冲 3 行 · 按级别过滤") || !tt.HasText("失败: RFC-1212.mib") {
		t.Errorf("从文件明细跳日志后应进入错误筛选的日志弹层")
	}
	if err := tt.Click("关闭 ESC"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Python 环境弹层
	if err := tt.Click("Python 环境"); err != nil {
		t.Fatalf("打开 Python 环境失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Python 运行环境", "MIB 解析子进程依赖", "Python 解释器", "解析服务脚本 mib_service.py", "mib_service.py", "前往设置修改路径"} {
		if !tt.HasText(want) {
			t.Errorf("Python 环境弹层缺少文本 %q", want)
		}
	}
	saveOpsShot(t, tt, "impl-mib-python.png")
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("关闭 Python 环境失败: %v", err)
	}
	tt.Frame()

	// 历史任务页签
	if err := tt.Click("历史任务 2"); err != nil {
		t.Fatalf("打开历史任务失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"解析历史任务", "共 2 个任务 · 数据来自本地 parse_tasks 表", "返回解析台",
		fmt.Sprintf("#%d", mainID), fmt.Sprintf("#%d", oldID), `D:\mibs\huawei`, "查看结果", "填入源路径", "删除"} {
		if !tt.HasText(want) {
			t.Errorf("历史任务页缺少文本 %q", want)
		}
	}
	saveOpsShot(t, tt, "impl-mib-history.png")

	// 过滤到旧任务（#oldID），再点填入源路径 → 回解析台并就地确认
	ts.mib.histFilter = fmt.Sprintf("#%d", oldID)
	tt.Frame()
	if err := tt.Click("填入源路径"); err != nil {
		t.Fatalf("点击填入源路径失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("已填入任务 #") {
		t.Errorf("填入源路径后左栏应显示就地确认提示")
	}
	if ts.mib.source != `D:\mibs\cisco\CISCO-SMI.mib` {
		t.Errorf("填入源路径后 source 应为旧任务路径，实际 %q", ts.mib.source)
	}

	// 空源校验：清空源路径后点「开始解析」→ 左栏就地提示
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("清空源路径失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("开始解析"); err != nil {
		t.Fatalf("点击开始解析失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("请先填写或选择要解析的目录 / 文件路径") {
		t.Errorf("空路径点开始解析应就地提示")
	}

	// 不存在的路径：启动真实动作 → 失败日志写入 task-log，按钮恢复可点
	ts.mib.source = `Z:\definitely-not-exists-mib-dir`
	tt.Frame()
	if err := tt.Click("开始解析"); err != nil {
		t.Fatalf("点击开始解析失败: %v", err)
	}
	waitMib(t, tt, 5*time.Second, "解析失败日志", func() bool {
		if ts.running["parse"] != nil {
			return false
		}
		ls := ts.logs["task-log"]
		if ls == nil {
			return false
		}
		for _, ln := range ls.lines {
			if strings.Contains(ln.Text, "路径不存在") {
				return true
			}
		}
		return false
	})

	// 历史任务二次确认删除（过滤到旧任务，防止误删）
	if err := tt.Click("历史任务 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点击删除失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认删除") {
		t.Fatalf("第一次点删除应变为「确认删除」")
	}
	// 再点一次确认删除（历史过滤仍为 #oldID，只显示旧任务这一行 → 删除旧任务）
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("点击确认删除失败: %v", err)
	}
	waitMib(t, tt, 5*time.Second, "任务列表刷新为 1 条", func() bool {
		return ts.mib.tasksLoaded && len(ts.mib.tasks) == 1 && tt.HasText("历史任务 1")
	})
	if len(ts.mib.tasks) != 1 || ts.mib.tasks[0].ID != mainID {
		t.Errorf("应删除旧任务 #%d，剩主任务 #%d；实际剩余 %+v", oldID, mainID, ts.mib.tasks)
	}
	// 解除过滤后应重新显示主任务
	ts.mib.histFilter = ""
	tt.Frame()
	if !tt.HasText(fmt.Sprintf("#%d", mainID)) {
		t.Errorf("删除旧任务后应仍能看到主任务 #%d", mainID)
	}
}
