package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/builtin/ipmi"
	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/builtin/snmpmock"
	"it-ops-tookits/internal/builtin/syslog"
	"it-ops-tookits/internal/plugin"
	"it-ops-tookits/internal/store"
	"it-ops-tookits/internal/tool"
)

// newTestApp 用内存数据库 + 全部内置工具装配一个真实 App（不创建窗口），用 ui.NewTester 离屏驱动。
func newTestApp(t *testing.T) (*App, *ui.Tester, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	core := &appinit.Core{
		Store:     st,
		DataDir:   t.TempDir(),
		DBPath:    ":memory:",
		RootDir:   root,
		PythonDir: filepath.Join(root, "python"),
	}
	reg := tool.NewRegistry()
	for _, tl := range []tool.Tool{
		mibparse.New(st, root),
		syslog.NewParseTool(st, root),
		syslog.NewTemplateTool(st, root),
		ipmi.NewParseTool(st, root),
		snmpmock.New(st, root),
		syslog.NewSendTool(st, root),
		ipmi.NewMockTool(st, root),
	} {
		if err := reg.Register(tl); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	pl := plugin.NewManager(filepath.Join(t.TempDir(), "plugins"), reg)
	app := NewApp(core, reg, pl, "test")
	tt := ui.NewTester(app.view, 1400, 900)
	tt.Frame()
	return app, tt, root
}

// TestNavGroupsAndTools 默认落在首页：顶部应用栏（首页 / 工具矩阵 / 最近配置 / 设置）+ 首页的最近配置与工具矩阵
// 展示全部工具与分组（左侧菜单栏已移除）。
func TestNavGroupsAndTools(t *testing.T) {
	_, tt, _ := newTestApp(t)

	for _, want := range []string{
		"IT Ops Toolkit", "首页", "工具矩阵", "最近配置", "设置",
		"IT 运维工具箱", "数据解析", "模拟服务", "插件工具",
		"MIB 解析", "SNMP Mock", "Syslog 发送", "IPMI Mock",
		"暂无已启用插件", "Syslog 发送 · 原样字节 / 模板回放",
	} {
		if !tt.HasText(want) {
			t.Errorf("首页缺少文本 %q\n实际文本: %v", want, tt.Texts())
		}
	}
	for _, gone := range []string{"Syslog 解析", "Syslog 模板", "IPMI 解析"} {
		if tt.HasText(gone) {
			t.Errorf("首页工具矩阵不应再展示 %q", gone)
		}
	}
	if !tt.HasText("还没有保存过配置档") {
		t.Errorf("没有配置档时首页应给出最近配置的空态提示")
	}
}

// TestSwitchEachTool 从首页工具矩阵点开每个工具 → 标签页内是列表态（新建按钮 + 日志）→ 进入详情态（表单标题 + 按钮）
// → 点顶部「首页」回到首页，再打开下一个工具。
func TestSwitchEachTool(t *testing.T) {
	_, tt, _ := newTestApp(t)

	cases := []struct {
		nav    string
		list   []string
		detail []string
		newBtn string
	}{
		{"SNMP Mock", []string{"新建配置", "运行 / 请求日志"}, []string{"Mock 配置", "启动", "停止", "测试 GET"}, "新建配置"},
		{"Syslog 发送", []string{"新建配置", "共 0 条"}, []string{"发送配置", "发送的数据", "开始发送", "发送记录", "自检"}, "新建配置"},
		{"IPMI Mock", []string{"新建配置", "实时值 / 告警日志"}, []string{"模拟配置（传感器状态机）", "启动模拟", "越限告警转发 syslog"}, "新建配置"},
	}
	for _, c := range cases {
		if err := tt.Click(c.nav); err != nil {
			t.Fatalf("在首页工具矩阵点击 %q 失败: %v", c.nav, err)
		}
		tt.Frame()
		for _, want := range c.list {
			if !tt.HasText(want) {
				t.Errorf("打开 %q 后缺少列表文本 %q", c.nav, want)
			}
		}
		if err := tt.Click(c.newBtn); err != nil {
			t.Fatalf("点击 %q 失败: %v", c.newBtn, err)
		}
		tt.Frame()
		for _, want := range c.detail {
			if !tt.HasText(want) {
				t.Errorf("详情态 %q 缺少文本 %q", c.nav, want)
			}
		}
		if err := tt.Click("首页"); err != nil {
			t.Fatalf("点击顶部首页失败: %v", err)
		}
		tt.Frame()
		if !tt.HasText("IT 运维工具箱") {
			t.Fatalf("点击首页后应回到首页")
		}
	}

	// MIB 解析已改为「F 精密仪器」整页：打开即进入双栏解析台（无旧列表 / 新建任务按钮）。
	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatalf("在首页工具矩阵点击 MIB 解析失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"输入源与解析", "结果工作台", "开始解析", "解析日志", "历史任务 0", "Python 环境"} {
		if !tt.HasText(want) {
			t.Errorf("打开 MIB 解析后缺少整页文本 %q", want)
		}
	}
	if tt.HasText("新建任务") {
		t.Errorf("MIB 解析整页不应再出现旧列表态「新建任务」")
	}
}

// TestSettingsPage 点击「设置」→ 设置页渲染 Python/ipmitool/插件管理/外观 卡片。
func TestSettingsPage(t *testing.T) {
	_, tt, _ := newTestApp(t)
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("点击设置失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Python 运行环境", "IPMI 工具链（ipmitool）", "插件管理", "外观", "目录与关于"} {
		if !tt.HasText(want) {
			t.Errorf("设置页缺少文本 %q", want)
		}
	}
	// 回到工具页：顶部「首页」→ 工具矩阵卡片
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("MIB 解析"); err != nil {
		t.Fatalf("点击工具矩阵卡片 MIB 解析失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("开始解析") {
		t.Errorf("从设置返回工具页失败")
	}
}

// TestPluginInstallRunDisableUninstallThroughUI 插件全流程（T08 验收）：
// 设置页输入源目录 → 安装 → 导航出现「批量 Ping」→ 填 hosts → 开始 Ping → 表格出现 RTT 结果
// → 设置页禁用 → 导航消失 → 卸载 → 插件列表清空。
func TestPluginInstallRunDisableUninstallThroughUI(t *testing.T) {
	app, tt, root := newTestApp(t)
	src := filepath.Join(root, "examples", "ping-batch")
	exeName := "ping-batch.exe"
	if runtime.GOOS != "windows" {
		exeName = "ping-batch-linux-amd64"
	}
	if _, err := os.Stat(filepath.Join(src, "bin", exeName)); err != nil {
		t.Skipf("示例插件未构建（%v），先运行 package.ps1", err)
	}

	// 1) 设置页安装（等价于在「插件源目录」输入框填入路径后点「安装并启用」）
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("插件管理") {
		t.Fatal("设置页未显示插件管理")
	}
	app.settings.installDir = src
	tt.Frame()
	if err := tt.Click("安装并启用"); err != nil {
		t.Fatalf("点击安装并启用失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("运行中") || !tt.HasText("ping-batch") {
		t.Fatalf("安装后设置页应显示 ping-batch 运行中；文本=%v", tt.Texts())
	}
	if !app.reg.Has("ping-batch") {
		t.Fatal("安装后 ToolRegistry 应包含 ping-batch")
	}

	// 2) 首页工具矩阵出现插件工具（Group=plugins）
	tt.Frame()
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("批量 Ping") {
		t.Fatalf("首页工具矩阵未出现插件工具「批量 Ping」；文本=%v", tt.Texts())
	}
	if err := tt.Click("批量 Ping"); err != nil {
		t.Fatalf("点击工具矩阵「批量 Ping」失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"探测配置", "开始 Ping", "探测结果", "Ping 日志"} {
		if !tt.HasText(want) {
			t.Errorf("插件页缺少文本 %q", want)
		}
	}

	// 3) 填 hosts → 点「开始 Ping」→ 等插件返回表格
	ts := app.toolStates["ping-batch"]
	if ts == nil {
		t.Fatal("未找到 ping-batch 工具状态")
	}
	fs := ts.forms["ping-form"]
	if fs == nil {
		t.Fatal("未找到 ping-form 表单状态")
	}
	fs.text["hosts"] = "127.0.0.1"
	fs.text["count"] = "1"
	fs.text["timeout_ms"] = "1000"
	tt.Frame()
	if err := tt.Click("开始 Ping"); err != nil {
		t.Fatalf("点击开始 Ping 失败: %v", err)
	}
	ok := false
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		tt.Frame()
		if ts.running["run"] == nil && tt.HasText("批量 Ping 完成") {
			ok = true
			break
		}
	}
	if !ok {
		t.Fatalf("20 秒内插件未完成；文本=%v", tt.Texts())
	}
	if !tt.HasText("127.0.0.1") || !tt.HasText("在线") {
		t.Errorf("结果表格未出现 127.0.0.1 / 在线；文本=%v", tt.Texts())
	}
	if !tt.HasText("开始批量 Ping") {
		t.Errorf("日志视图未收到插件日志通知")
	}

	// 4) 禁用 → 导航消失、插件区出现「暂无已启用插件」
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("禁用"); err != nil {
		t.Fatalf("点击禁用失败: %v", err)
	}
	tt.Frame()
	if app.reg.Has("ping-batch") {
		t.Error("禁用后注册表不应再有 ping-batch")
	}
	// 回到首页再看：插件卡片消失，它的标签页也被清理（设置页里「已禁用」行仍含插件名，不能直接判断）
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("禁用后点击首页失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if tt.HasText("批量 Ping") {
		t.Errorf("禁用后首页工具矩阵与标签页都不应再显示「批量 Ping」；文本=%v", tt.Texts())
	}
	if app.tabForTool("ping-batch") >= 0 {
		t.Errorf("插件被禁用后对应标签页应被清理")
	}

	// 5) 返回设置页卸载 → 插件列表清空、目录删除
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("卸载"); err != nil {
		t.Fatalf("点击卸载失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("（未安装任何插件）") {
		t.Errorf("卸载后应显示（未安装任何插件）；文本=%v", tt.Texts())
	}
	if _, err := os.Stat(filepath.Join(app.pl.Dir(), "ping-batch")); !os.IsNotExist(err) {
		t.Errorf("卸载后插件目录应被删除")
	}
}

// TestSyslogParseThroughUI 通过界面驱动真实动作：填表单 → 点「开始解析」→ 后台 goroutine + 事件泵 → 日志/表格刷新。
// 这是对规约 R1（主线程独占 + queue 封送）与工具容器（toolhost）的端到端回归。
func TestSyslogParseThroughUI(t *testing.T) {
	app, tt, root := newTestApp(t)
	sample := filepath.Join(root, "python", "samples", "syslog", "mixed.log")
	if _, err := os.Stat(sample); err != nil {
		t.Fatalf("样例不存在: %v", err)
	}
	// Syslog 解析已从工具矩阵隐藏，按工具 ID 直接打开（最近配置 / 脚本入口仍可进入）
	app.openToolTab("syslog-parse")
	tt.Frame()

	// 进入详情态（新建任务），再写入表单状态（等价于用户在输入框里输入）
	ts := app.toolStates["syslog-parse"]
	if ts == nil {
		t.Fatal("未找到 syslog-parse 工具状态")
	}
	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("点击新建任务失败: %v", err)
	}
	tt.Frame()
	fs := ts.forms["parse-form"]
	if fs == nil {
		t.Fatal("未找到 parse-form 表单状态")
	}
	fs.text["source"] = sample
	tt.Frame()

	if err := tt.Click("开始解析"); err != nil {
		t.Fatalf("点击开始解析失败: %v", err)
	}
	// 轮询：后台动作完成后事件经 pump → queue → drain 进入 UI 状态，下一帧表格重载
	done := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		// 注意：表单 Note 里也有「解析完成后自动切到…」字样，所以用带结果数的日志文本判定（底部浮动提示已移除）
		if tt.HasText("有效 7 条") {
			done = true
			break
		}
	}
	if !done {
		t.Fatalf("15 秒内未看到「解析完成」；当前文本=%v", tt.Texts())
	}
	// 日志视图出现运行批次记录
	if !tt.HasText("开始解析批次") {
		t.Errorf("日志视图缺少「开始解析批次」")
	}
	// 表格刷新：7 条有效记录，内容含 BGP Established
	if !tt.HasText("共 7 条") {
		t.Errorf("表格未刷新为 7 条，文本=%v", tt.Texts())
	}
	if !tt.HasText("Established") {
		t.Errorf("表格未显示 BGP Established 行")
	}
	// 状态归位：长动作已从 running 移除
	if ts.running["parse"] != nil {
		t.Errorf("动作完成后 running 句柄未清理")
	}
}

// TestSyslogSendImportAndPreviewThroughUI 端到端：粘贴现场报文 → 点「解析并填充」→ 表单回填 → 点「预览报文」按消息内容生成。
func TestSyslogSendImportAndPreviewThroughUI(t *testing.T) {
	app, tt, _ := newTestApp(t)
	if err := tt.Click("Syslog 发送"); err != nil {
		t.Fatalf("点击 Syslog 发送失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("新建配置"); err != nil {
		t.Fatalf("点击新建配置失败: %v", err)
	}
	tt.Frame()

	ts := app.toolStates["syslog-send"]
	if ts == nil {
		t.Fatal("未找到 syslog-send 工具状态")
	}
	fs := ts.forms["send-form"]
	if fs == nil {
		t.Fatal("未找到 send-form 表单状态")
	}

	// 用户粘贴现场防火墙报文并点击「解析并填充」
	sample := "<134>1 2024-09-10T19:14:55.000002+08:00 出口防火墙 出口防火墙 9828 - - " +
		"\ufeffdevid=\"3\" dname=\"出口防火墙\" type=\"dns\" severity=\"info\" dns_domain=\"self.events.data.microsoft.com\" dns_len=\"48\" time=\"1725966895\""
	fs.text["sample_raw"] = sample
	tt.Frame()
	if err := tt.Click("解析并填充"); err != nil {
		t.Fatalf("点击解析并填充失败: %v", err)
	}

	backfilled := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if fs.text["hostname"] == "出口防火墙" && tt.HasText("已填充到表单配置") {
			backfilled = true
			break
		}
	}
	if !backfilled {
		t.Fatalf("解析后未回填表单或缺少就地确认；当前 hostname=%q 文本=%v", fs.text["hostname"], tt.Texts())
	}
	if fs.text["format"] != "RFC 5424（推荐）" {
		t.Errorf("format 应回填为 RFC 5424，得到 %q", fs.text["format"])
	}
	if fs.text["procid"] != "9828" || fs.text["tag"] != "出口防火墙" {
		t.Errorf("procid/tag 回填错误: procid=%q tag=%q", fs.text["procid"], fs.text["tag"])
	}
	if fs.text["facility"] == "" || fs.text["facility"][:2] != "16" {
		t.Errorf("facility 应回填为 local0(16)，得到 %q", fs.text["facility"])
	}
	if !fs.flag["bom"] {
		t.Errorf("检测到正文 BOM 时应开启 bom 开关")
	}
	// 反馈方式：页面内就地确认（状态条 + 按钮短暂确认态），不再弹突兀的全局 toast 浮层。
	if !tt.HasText("已填充 ✓") {
		t.Errorf("按钮应显示「已填充 ✓」短暂确认态；文本=%v", tt.Texts())
	}
	if ok, active := app.actFlash(sendToolID, "import_sample", ""); !active || !ok {
		t.Errorf("解析并填充成功后按钮应短暂高亮（成功绿），得到 ok=%v active=%v", ok, active)
	}

	// 预览条数 = 消息内容行数：当前只有 1 条正文 → 预览生成 1 条（不再固定 10 条）。
	// 表单较长，放大离屏窗口使消息内容区的内联「预览报文」按钮在可视范围内。
	tt.SetSize(1400, 1700)
	tt.Frame()
	if err := tt.Click("预览报文"); err != nil {
		t.Fatalf("点击预览报文失败: %v", err)
	}
	previewed := false
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if tt.HasText("#1 [") {
			previewed = true
			break
		}
	}
	if !previewed {
		t.Fatalf("预览应生成 1 条；文本=%v", tt.Texts())
	}
	if tt.HasText("#2 [") {
		t.Errorf("单行消息不应生成第 2 条预览")
	}
}
