package ui

import (
	"net"
	"os"
	"path/filepath"
	"strings"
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
	syseng "it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// newRecvTestApp 与 newTestApp 同构，但额外注册 Syslog 接收工具（真实应用由 cmd/toolbox 注册）。
// 测试用独立临时根目录（导出 / 配置档均落在 TempDir，不污染工作区）。
func newRecvTestApp(t *testing.T) (*App, *ui.Tester, *syslog.RecvTool, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	root := t.TempDir()
	core := &appinit.Core{
		Store:     st,
		DataDir:   root,
		DBPath:    ":memory:",
		RootDir:   root,
		PythonDir: filepath.Join(root, "python"),
	}
	recvTool := syslog.NewRecvTool(st, root)
	reg := tool.NewRegistry()
	for _, tl := range []tool.Tool{
		mibparse.New(st, root),
		syslog.NewParseTool(st, root),
		syslog.NewTemplateTool(st, root),
		ipmi.NewParseTool(st, root),
		snmpmock.New(st, root),
		syslog.NewSendTool(st, root),
		recvTool,
		ipmi.NewMockTool(st, root),
	} {
		if err := reg.Register(tl); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	pl := plugin.NewManager(filepath.Join(t.TempDir(), "plugins"), reg)
	app := NewApp(core, reg, pl, "test")
	tt := ui.NewTester(app.view, 1400, 1000)
	tt.Frame()
	return app, tt, recvTool, root
}

// enterRecvConsole 进入 Syslog 接收 → 新建配置（仪器台详情态）。
func enterRecvConsole(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Syslog 接收"); err != nil {
		t.Fatalf("点击 Syslog 接收失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("新建配置"); err != nil {
		t.Fatalf("点击新建配置失败: %v", err)
	}
	tt.Frame()
}

func waitRecv(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s；当前文本=%v", what, tt.Texts())
}

// TestRecvInstrumentConsoleLayout 仪器台主界面：两栏骨架 + 监听配置 + 实时报文 + 动作条 + 日志细栏（亮 / 暗）。
func TestRecvInstrumentConsoleLayout(t *testing.T) {
	app, tt, _, _ := newRecvTestApp(t)
	enterRecvConsole(t, tt)
	saveOpsShot(t, tt, "impl-recv-empty.png")

	for _, want := range []string{
		"Syslog 接收", "FIELD CAPTURE · UDP / TCP / TLS", "接收台", "配置档 0",
		"01", "监听配置", "LISTEN · ENDPOINT", "配置名称", "name", "未保存",
		"LISTEN ENDPOINT · 生效监听端点", "STANDBY 待机", "0.0.0.0:1514",
		"UDP · 内存保留 1000 条", "未监听", "0.0.0.0 = 接收所有网卡",
		"监听地址", "0.0.0.0 · 所有网卡", "127.0.0.1 · 仅本机回环",
		"监听端口", "1514", "514 需管理员", "传输协议", "UDP", "TCP", "TLS",
		"内存保留条数", "500", "5000", "10000", "超出后丢弃最旧报文，防止内存无限增长。",
		"怎么用", "127.0.0.1:1514",
		"02", "实时报文", "CAPTURE · STREAM", "0 条 · STANDBY",
		"RECEIVED · 已接收", "可解析", "未解析", "速率", "0/s",
		"级别分布 SEVERITY", "等待报文", "暂无报文 · 启动监听后自动统计",
		"运行时长", "00:00:00", "启动于", "—", "内存保留",
		"全部", "err+", "warning", "info", "debug", "自动滚屏",
		"等待报文…", "收到报文后，这里会显示字段解析与原始内容",
		"清空已接收", "导出 CSV", "导出 JSON", "启动监听", "停止", "保存配置档", "删除配置档", "接收日志",
		"运行 / 接收日志", "就绪", "0 行",
	} {
		if !tt.HasText(want) {
			t.Errorf("仪器台缺少文本 %q", want)
		}
	}
	// recv-form 的 7 个动作按钮全部在场
	form := recvFormSpec(app.reg.Get(recvToolID))
	if form == nil {
		t.Fatal("未找到 recv-form 规格")
	}
	if len(form.Fields) != 5 {
		t.Fatalf("recv-form 字段数应为 5，得到 %d", len(form.Fields))
	}
	for _, b := range form.Buttons {
		if !tt.HasText(b.Label) {
			t.Errorf("缺少动作按钮 %q", b.Label)
		}
	}
	// 新建配置默认基线：未保存（不 dirty）
	ts := app.toolStates[recvToolID]
	if st := ts.recv; st == nil || st.savedName != "" || st.dirty {
		t.Errorf("新建配置应为未保存且非 dirty，得到 %+v", ts.recv)
	}
	// 快捷 chip 改写监听地址
	if err := tt.Click("127.0.0.1 · 仅本机回环"); err != nil {
		t.Fatalf("点击监听地址 chip 失败: %v", err)
	}
	tt.Frame()
	fs := ts.forms["recv-form"]
	if fs.text["host"] != "127.0.0.1" {
		t.Errorf("chip 应把 host 写回表单，得到 %q", fs.text["host"])
	}
	if st := ts.recv; !st.dirty {
		t.Errorf("改了配置应进入待保存态")
	}
	if !tt.HasText("待保存") || !tt.HasText("127.0.0.1:1514") {
		t.Errorf("应显示待保存与 127.0.0.1:1514；文本=%v", tt.Texts())
	}
	// 端口非法 → 端点屏配置有误、启动按钮禁用、提示错误
	fs.text["port"] = "70000"
	tt.Frame()
	if !tt.HasText("— 配置有误 —") || !tt.HasText("端口需为 0-65535 的整数") {
		t.Errorf("非法端口应就地提示配置有误；文本=%v", tt.Texts())
	}
	fs.text["port"] = "1514"
	tt.Frame()

	// 暗色主题核验
	app.themePref = "dark"
	tt.Frame()
	saveOpsShot(t, tt, "impl-recv-dark.png")
	app.themePref = "light"
	tt.Frame()
}

// TestRecvLiveReceive 真实 UDP 收包：启动监听 → 收 3 条（5424 / 3164 / 未解析）→ 列表 / 统计 / 详情 → 停止。
func TestRecvLiveReceive(t *testing.T) {
	app, tt, recvTool, root := newRecvTestApp(t)
	enterRecvConsole(t, tt)
	ts := app.toolStates[recvToolID]
	fs := ts.forms["recv-form"]
	fs.text["name"] = "本机回环验证"
	fs.text["host"] = "127.0.0.1"
	fs.text["port"] = "0"
	fs.text["transport"] = "udp"
	fs.text["max_events"] = "100"
	tt.Frame()

	if err := tt.Click("启动监听"); err != nil {
		t.Fatalf("点击启动监听失败: %v", err)
	}
	var addr string
	waitRecv(t, tt, 5*time.Second, func() bool {
		addr = recvTool.ListenAddr()
		return addr != "" && tt.HasText("LISTENING 监听中") && tt.HasText("正在监听")
	}, "监听启动")
	if recvTool.Status() != "running" {
		t.Fatalf("工具状态应为 running，得到 %q", recvTool.Status())
	}

	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatalf("Dial UDP: %v", err)
	}
	defer conn.Close()
	lines := []string{
		`<134>1 2026-12-24T10:21:33.123456+08:00 出口防火墙 出口防火墙 9828 - - action="permit" appname="DNS" rule="VPN_测试"`,
		`<38>Dec 24 10:21:35 core-sw-01 sshd[912]: Accepted publickey for ops from 10.0.0.8`,
		`not a syslog line at all`,
	}
	for _, ln := range lines {
		if _, err := conn.Write([]byte(ln)); err != nil {
			t.Fatalf("Write UDP: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
	}

	waitRecv(t, tt, 5*time.Second, func() bool {
		return len(ts.recv.msgs) == 3 && tt.HasText("出口防火墙") && tt.HasText("core-sw-01") && tt.HasText("not a syslog line at all")
	}, "收到 3 条报文")
	tt.Frame()
	if tt.HasText("等待报文…") {
		t.Errorf("收到报文后不应再显示空态")
	}
	for _, want := range []string{"3", "3 条 · LISTENING", "info / notice", "未解析", "共 3 条 · 最严重 info", "2", "监听中…", "正在监听 127.0.0.1:"} {
		if !tt.HasText(want) {
			t.Errorf("运行态缺少文本 %q", want)
		}
	}
	// 默认选中最后一条（未解析）→ 详情警示条 + 原文
	if !tt.HasText("未能解析为标准 Syslog 头") || !tt.HasText("RAW · 已接收原文 ·") {
		t.Errorf("未解析报文详情应显示警示条与原文；文本=%v", tt.Texts())
	}
	saveOpsShot(t, tt, "impl-recv-live-unparsed.png")

	// 点选 RFC 5424 报文 → 结构色条（PRI/VER/TS/HOST/APP/PID/MSGID/SD/MSG）
	if err := tt.Click(`action="permit" appname="DNS" rule="VPN_测试"`); err != nil {
		t.Fatalf("点击 5424 报文行失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"RFC 5424", "PRI", "VER", "TS", "HOST", "APP", "PID", "MSGID", "SD", "MSG", "local0 / info", "9828"} {
		if !tt.HasText(want) {
			t.Errorf("5424 详情缺少 %q；文本=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("复制原文"); err != nil {
		t.Fatalf("点击复制原文失败: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != lines[0] {
		t.Errorf("复制原文内容不符：得到 %q", got)
	}

	// 点选 RFC 3164 报文
	if err := tt.Click("Accepted publickey for ops from 10.0.0.8"); err != nil {
		t.Fatalf("点击 3164 报文行失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"RFC 3164", "TAG", "sshd[912]", "core-sw-01"} {
		if !tt.HasText(want) {
			t.Errorf("3164 详情缺少 %q", want)
		}
	}
	saveOpsShot(t, tt, "impl-recv-live-5424.png")

	// 级别筛选：切到未解析 chip → 列表只剩未解析 1 条
	ts.recv.filterSev = "unparsed"
	tt.Frame()
	if got := recvFilterMsgs(ts.recv.msgs, "", ts.recv.filterSev); len(got) != 1 || got[0].Parsed {
		t.Errorf("未解析筛选应只剩 1 条未解析报文，得到 %+v", got)
	}
	if err := tt.Click("not a syslog line at all"); err != nil {
		t.Fatalf("筛选后点击未解析报文失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("RAW · 已接收原文 · 24 字节") || tt.HasText("Accepted publickey for ops from 10.0.0.8") {
		t.Errorf("未解析筛选后应只剩未解析报文；文本=%v", tt.Texts())
	}
	// 点「全部」chip 恢复
	if err := tt.Click("全部"); err != nil {
		t.Fatalf("点击全部 chip 失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Accepted publickey for ops from 10.0.0.8") {
		t.Errorf("切回全部应恢复全部报文")
	}

	// 展开底部日志细栏
	if err := tt.Click("接收日志"); err != nil {
		t.Fatalf("点击接收日志失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("收起 ↓") || !tt.HasText("Syslog 接收已启动") {
		t.Errorf("展开日志应显示启动日志与「收起 ↓」；文本=%v", tt.Texts())
	}
	saveOpsShot(t, tt, "impl-recv-log-open.png")

	// 导出 CSV / JSON（写到 <root>/exports/syslog_recv_*.csv|json）与日志导出
	if err := tt.Click("导出 CSV"); err != nil {
		t.Fatalf("点击导出 CSV 失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		m, _ := filepath.Glob(filepath.Join(root, "exports", "syslog_recv_*.csv"))
		return len(m) == 1
	}, "导出 CSV")
	csvPath, _ := filepath.Glob(filepath.Join(root, "exports", "syslog_recv_*.csv"))
	if b, err := os.ReadFile(csvPath[0]); err != nil || !strings.Contains(string(b), "core-sw-01") {
		t.Errorf("CSV 导出内容不符: %v %q", err, string(b))
	}
	if err := tt.Click("导出 JSON"); err != nil {
		t.Fatalf("点击导出 JSON 失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		m, _ := filepath.Glob(filepath.Join(root, "exports", "syslog_recv_*.json"))
		return len(m) == 1
	}, "导出 JSON")
	if err := tt.Click("导出"); err != nil {
		t.Fatalf("点击日志导出失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		m, _ := filepath.Glob(filepath.Join(root, "exports", "syslog_recv_log_*.txt"))
		return len(m) == 1
	}, "导出运行日志")

	// 清空已接收
	if err := tt.Click("清空已接收"); err != nil {
		t.Fatalf("点击清空已接收失败: %v", err)
	}
	waitRecv(t, tt, 4*time.Second, func() bool {
		return len(ts.recv.msgs) == 0 && tt.HasText("等待报文…")
	}, "清空已接收")

	// 停止监听
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("点击停止失败: %v", err)
	}
	waitRecv(t, tt, 4*time.Second, func() bool {
		return recvTool.Status() == "stopped" && ts.running["start"] == nil && tt.HasText("STANDBY 待机")
	}, "停止监听")
	saveOpsShot(t, tt, "impl-recv-stopped.png")
}

// TestRecvProfileSaveRenameListDelete 配置档保存 / 列表表格 / 载入 / 改名 / 删除 / 最近配置。
func TestRecvProfileSaveRenameListDelete(t *testing.T) {
	app, tt, _, _ := newRecvTestApp(t)
	enterRecvConsole(t, tt)
	ts := app.toolStates[recvToolID]
	fs := ts.forms["recv-form"]
	fs.text["name"] = "本机回环验证"
	fs.text["host"] = "127.0.0.1"
	fs.text["port"] = "1514"
	fs.text["transport"] = "udp"
	fs.text["max_events"] = "2000"
	tt.Frame()
	if !tt.HasText("待保存") {
		t.Errorf("修改配置后应显示待保存")
	}

	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		tl := app.reg.Get(recvToolID)
		entries, _ := tl.(tool.ProfileLoader).LoadEntry("本机回环验证")
		return entries != nil && tt.HasText("已保存") && tt.HasText("配置档 1")
	}, "保存配置档")
	if st := ts.recv; st.savedName != "本机回环验证" || st.dirty {
		t.Errorf("保存后应记为已保存且非 dirty: %+v", st)
	}

	// 切到配置档列表
	if err := tt.Click("配置档 1"); err != nil {
		t.Fatalf("点击配置档分段失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"配置档", "1 个", "新建配置", "配置名称", "监听端点", "协议", "内存保留", "状态", "操作",
		"本机回环验证", "127.0.0.1:1514", "UDP", "2000 条", "待机", "启动", "删除",
		"保存配置档后，可在首页「最近配置」或这里一键载入 / 启动；点击任意一行可把它载入接收台。"} {
		if !tt.HasText(want) {
			t.Errorf("配置档列表缺少文本 %q；文本=%v", want, tt.Texts())
		}
	}
	saveOpsShot(t, tt, "impl-recv-profiles.png")

	// 点击行名称载入接收台（回到详情态）
	if err := tt.Click("本机回环验证"); err != nil {
		t.Fatalf("点击配置档行失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("监听配置") || !tt.HasText("已保存") {
		t.Errorf("载入配置档后应回到接收台并显示已保存；文本=%v", tt.Texts())
	}

	// 改名保存（_old_name 原地重命名）
	fs.text["name"] = "回环-改名"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("改名保存点击失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		return !tt.HasText("待保存") && tt.HasText("已保存") && ts.recv.savedName == "回环-改名"
	}, "改名保存")
	// 最近配置里旧名已被替换，只剩新名
	if err := tt.Click("首页"); err != nil {
		t.Fatalf("点击首页失败: %v", err)
	}
	tt.Frame()
	if tt.HasText("本机回环验证") || !tt.HasText("回环-改名") {
		t.Errorf("首页最近配置应只显示改名后的配置档；文本=%v", tt.Texts())
	}
	// 回接收页从列表删除
	if err := tt.Click("回环-改名"); err != nil {
		t.Fatalf("从最近配置打开失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	// 配置档标签页切换
	if err := tt.Click("配置档 1"); err != nil {
		t.Fatalf("点击配置档分段失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("点击删除失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		return tt.HasText("0 个") && tt.HasText("暂无配置档")
	}, "删除配置档")
	if tt.HasText("回环-改名") && tt.HasText("1 个") {
		t.Errorf("删除后列表不应再有该配置档；文本=%v", tt.Texts())
	}
	if st := ts.recv; st.savedName != "" || st.deleting != "" {
		t.Errorf("删除后应解除关联: %+v", st)
	}
}

// TestRecvProfileRowStartStop 配置档列表行内一键启动 / 停止（监听中行状态高亮 + ListenAddr 实际端口）。
func TestRecvProfileRowStartStop(t *testing.T) {
	app, tt, recvTool, _ := newRecvTestApp(t)
	enterRecvConsole(t, tt)
	ts := app.toolStates[recvToolID]
	fs := ts.forms["recv-form"]
	fs.text["name"] = "本机回环验证"
	fs.text["host"] = "127.0.0.1"
	fs.text["port"] = "0"
	fs.text["transport"] = "udp"
	fs.text["max_events"] = "100"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("保存配置档失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		return tt.HasText("已保存") && tt.HasText("配置档 1")
	}, "保存配置档")

	if err := tt.Click("配置档 1"); err != nil {
		t.Fatalf("切到配置档列表失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("待机") || !tt.HasText("启动") {
		t.Fatalf("列表行初始应为待机 + 启动；文本=%v", tt.Texts())
	}
	if err := tt.Click("启动"); err != nil {
		t.Fatalf("行内启动失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		return recvTool.ListenAddr() != "" && recvTool.Status() == "running" && tt.HasText("监听中") && tt.HasText("停止")
	}, "行内启动监听")
	if ts.mode != "list" {
		t.Errorf("行内启动后应停留在配置档列表，mode=%q", ts.mode)
	}
	if got := ts.recv.activeProfile; got != "本机回环验证" {
		t.Errorf("activeProfile 应指向启动的配置档，得到 %q", got)
	}
	// 后台确实在收包：发一条 UDP，工具快照应 +1
	conn, err := net.Dial("udp", recvTool.ListenAddr())
	if err != nil {
		t.Fatalf("Dial UDP: %v", err)
	}
	_, _ = conn.Write([]byte(`<38>Dec 24 10:21:35 core-sw-01 sshd[912]: row-start-ok`))
	_ = conn.Close()
	waitRecv(t, tt, 5*time.Second, func() bool {
		msgs, _ := recvTool.Snapshot()
		return len(msgs) == 1 && strings.Contains(msgs[0].Raw, "row-start-ok") && msgs[0].Parsed
	}, "行内启动后收包")
	saveOpsShot(t, tt, "impl-recv-profiles-running.png")

	if err := tt.Click("停止"); err != nil {
		t.Fatalf("行内停止失败: %v", err)
	}
	waitRecv(t, tt, 5*time.Second, func() bool {
		return recvTool.Status() == "stopped" && ts.running["start"] == nil && tt.HasText("待机") && tt.HasText("启动")
	}, "行内停止监听")
	if ts.recv.activeProfile != "" {
		t.Errorf("停止后 activeProfile 应清空，得到 %q", ts.recv.activeProfile)
	}
	// 停止后快照仍保留已接收报文
	if msgs, _ := recvTool.Snapshot(); len(msgs) != 1 {
		t.Errorf("停止后快照应保留 1 条报文，得到 %d", len(msgs))
	}
}

// TestRecvHelpers 过滤 / 级别分组 / 头部切分纯函数。
func TestRecvHelpers(t *testing.T) {
	m5424 := sysengMsg(1, true, 20, 6, "出口防火墙", "DNS", `action="permit"`, `<134>1 2026-12-24T10:21:33.123456+08:00 出口防火墙 出口防火墙 9828 - - action="permit"`)
	m3164 := sysengMsg(2, true, 4, 4, "core-sw-01", "sshd", "Accepted publickey", `<38>Dec 24 10:21:35 core-sw-01 sshd[912]: Accepted publickey`)
	mBad := sysengMsg(3, false, -1, -1, "", "", "", `oops`)

	all := []syseng.RecvMsg{m5424, m3164, mBad}
	if got := recvFilterMsgs(all, "", ""); len(got) != 3 {
		t.Errorf("全部应 3 条，得到 %d", len(got))
	}
	if got := recvFilterMsgs(all, "", "high"); len(got) != 0 {
		t.Errorf("err+ 应 0 条，得到 %d", len(got))
	}
	if got := recvFilterMsgs(all, "", "warn"); len(got) != 1 || got[0].Seq != 2 {
		t.Errorf("warn 应命中 #2，得到 %+v", got)
	}
	if got := recvFilterMsgs(all, "", "info"); len(got) != 1 || got[0].Seq != 1 {
		t.Errorf("info 应命中 #1，得到 %+v", got)
	}
	if got := recvFilterMsgs(all, "", "unparsed"); len(got) != 1 || got[0].Seq != 3 {
		t.Errorf("未解析应命中 #3，得到 %+v", got)
	}
	if got := recvFilterMsgs(all, "sshd", ""); len(got) != 1 || got[0].Seq != 2 {
		t.Errorf("搜索 sshd 应命中 #2，得到 %+v", got)
	}
	if got := recvFilterMsgs(all, "出口", ""); len(got) != 1 || got[0].Seq != 1 {
		t.Errorf("搜索中文应命中 #1，得到 %+v", got)
	}
	cnt := recvCountSevs(all)
	if cnt.All != 3 || cnt.High != 0 || cnt.Warn != 1 || cnt.Info != 1 || cnt.Unp != 1 {
		t.Errorf("级别统计不符: %+v", cnt)
	}
	if recvFmtLabel(m5424) != "RFC 5424" || recvFmtLabel(m3164) != "RFC 3164" || recvFmtLabel(mBad) != "未解析" {
		t.Errorf("格式徽标不符: %q / %q / %q", recvFmtLabel(m5424), recvFmtLabel(m3164), recvFmtLabel(mBad))
	}
	h := recvParseHead(m5424.Raw)
	if !h.OK || h.Fmt != "RFC 5424" || h.Pri != 134 || h.Host != "出口防火墙" || h.Pid != "9828" || h.Msgid != "-" || h.SD != "-" {
		t.Errorf("5424 头部切分不符: %+v", h)
	}
	h2 := recvParseHead(m3164.Raw)
	if !h2.OK || h2.Fmt != "RFC 3164" || h2.Pri != 38 || h2.App != "sshd" || h2.Pid != "912" || h2.Msg != "Accepted publickey" {
		t.Errorf("3164 头部切分不符: %+v", h2)
	}
	if got := recvShort("中文测试字符串", 4); got != "中文测…" {
		t.Errorf("recvShort 不符: %q", got)
	}
	if got := recvDur(3661); got != "01:01:01" {
		t.Errorf("recvDur 不符: %q", got)
	}
	if got := recvConfigKey(nil); got != "" {
		t.Errorf("nil 表单键应为空，得到 %q", got)
	}
	fs := &formState{text: map[string]string{"name": " a ", "host": "0.0.0.0", "port": "514", "transport": "udp", "max_events": "10"}}
	st := newRecvUIState()
	st.bindProfile("p", fs)
	st.syncDirty(fs)
	if st.dirty || st.savedName != "p" {
		t.Errorf("绑定后应干净: %+v", st)
	}
	fs.text["port"] = "515"
	st.syncDirty(fs)
	if !st.dirty {
		t.Errorf("改动字段后应 dirty")
	}
	if lbl, kind := st.saveState(); lbl != "待保存" || kind != "dirty" {
		t.Errorf("保存状态不符: %q %q", lbl, kind)
	}
	if recvCfgErr(fs) != "" {
		t.Errorf("合法配置不应报错")
	}
	fs.text["max_events"] = "0"
	if recvCfgErr(fs) == "" {
		t.Errorf("max_events=0 应报错")
	}
}

func sysengMsg(seq int64, parsed bool, fac, sev int, host, tag, content, raw string) syseng.RecvMsg {
	return syseng.RecvMsg{Seq: seq, Received: "2026-12-24T10:21:35+08:00", Peer: "127.0.0.1:50000",
		Host: host, Facility: fac, Severity: sev, Tag: tag, Content: content, Raw: raw, Parsed: parsed}
}
