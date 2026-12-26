package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"it-ops-tookits/internal/events"
)

// TestSendLogButtonAndList 发送记录：底部动作条「开始发送」旁的「发送记录」按钮 → 点开「发送记录」弹层列表。
// 覆盖：按钮位置（紧挨开始发送）/ 条数 / 空态 / 逐条成功 / 失败 / 高码率批次聚合 / 发送中占位 / 筛选 / 展开 / 清空 / 上限 500。
func TestSendLogButtonAndList(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	tt.Frame()
	tt.Frame()
	ts := app.toolStates[sendToolID]
	st := ts.send

	// —— 页面默认没有底部发送记录条；入口是底部动作条上的按钮 ——
	for _, gone := range []string{"DISPATCH LOG", "脉冲", "列表 ↗", "就绪", "尚未发送"} {
		if tt.HasText(gone) {
			t.Errorf("主界面不应再出现底部发送记录条的内容 %q；texts=%v", gone, tt.Texts())
		}
	}
	if !tt.HasText("发送记录") {
		t.Fatalf("底部动作条缺少「发送记录」按钮；texts=%v", tt.Texts())
	}
	// 「发送记录」紧挨「开始发送」：在同一行、位于开始发送右侧
	startR, ok1 := tt.Find("开始发送")
	recR, ok2 := tt.Find("发送记录")
	if !ok1 || !ok2 {
		t.Fatalf("未找到 开始发送 / 发送记录 按钮：%v %v", ok1, ok2)
	}
	if recR.X < startR.X+startR.W-1 || recR.X > startR.X+startR.W+60 {
		t.Errorf("「发送记录」应紧挨「开始发送」右侧：start=%+v rec=%+v", startR, recR)
	}
	if d := recR.Y - startR.Y; d < -8 || d > 8 {
		t.Errorf("「发送记录」应与「开始发送」在同一行：start=%+v rec=%+v", startR, recR)
	}
	saveOpsShot(t, tt, "impl-send-record-btn.png")

	// —— 模拟一轮发送：5 条成功 + 1 条失败 + 1 个 155 条聚合批次 + 1 条系统事件 ——
	st.beginRun()
	for i := 1; i <= 5; i++ {
		app.applyEvent(events.UiEvent{ToolID: sendToolID, Kind: events.KindPulse, Seq: i, OK: true, Count: 1, Size: 191,
			Digest: "7A72883C", Text: fmt.Sprintf("<134>1 2024-09-10T19:14:55+08:00 fw filterd - - - msg=%d", i)})
	}
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Kind: events.KindPulse, Seq: 6, OK: false, Size: 191,
		Digest: "BADC0FFE", Text: "<134>1 bad msg", Err: "write udp 127.0.0.1:1514: connection refused"})
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Kind: events.KindPulse, Seq: 160, OK: true, Count: 155, Size: 191,
		Digest: "7A72883C", Text: "<134>1 batch tail"})
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Kind: events.KindLog, ViewID: "send-log", Level: "info", Line: "Syslog 发送已启动：127.0.0.1:1514/udp"})
	tt.Frame()
	tt.Frame()

	if okN, failN := st.pulseStats(); okN != 160 || failN != 1 {
		t.Fatalf("读数应为 成功 160（5 + 批次 155）/ 失败 1，得到 %d / %d", okN, failN)
	}
	// 按钮上带记录条数：7 条逐条结果 + 1 条系统事件 = 8；且未打开弹层
	if st.listOpen {
		t.Fatalf("未点击前不应打开发送记录弹层")
	}
	if _, ok := tt.Find("8"); !ok {
		t.Errorf("「发送记录」按钮应显示条数 8；texts=%v", tt.Texts())
	}

	// —— 点「发送记录」→ 打开弹层列表 ——
	if err := tt.Click("发送记录"); err != nil {
		t.Fatalf("点击发送记录失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !st.listOpen {
		t.Fatalf("点「发送记录」应打开发送记录弹层")
	}
	for _, want := range []string{"发送记录", "DISPATCH LOG", "全部", "失败", "系统事件", "自动跟随最新", "复制全部", "关闭 ESC",
		"#0006", "write udp 127.0.0.1:1514: connection refused", "成功 ×155", "SYS", "Syslog 发送已启动：127.0.0.1:1514/udp"} {
		if !tt.HasText(want) {
			t.Errorf("发送记录弹层缺少 %q；texts=%v", want, tt.Texts())
		}
	}
	// 点行展开：显示完整报文 + 参数（目标 / 字节 / 指纹 / 语义）
	expR, ok := tt.Find("#0006")
	if !ok {
		t.Fatalf("未找到 #0006 行")
	}
	tt.ClickAt(expR.X+expR.W/2, expR.Y+expR.H/2)
	tt.Frame()
	tt.Frame()
	if st.listExpand != 6 {
		t.Errorf("点击 #0006 行应展开该条，listExpand=%d", st.listExpand)
	}
	for _, want := range []string{"参数", "指纹 FNV-1A", "原样字节"} {
		if !tt.HasText(want) {
			t.Errorf("展开的报文细节缺少 %q；texts=%v", want, tt.Texts())
		}
	}
	saveOpsShot(t, tt, "impl-send-list.png")

	// 「复制全部」= 纯文本快照：含每一条结果与系统事件
	txt := buildSendLogCopyText(sendLogView{target: "127.0.0.1:1514 / UDP", semantic: "原样字节"}, ts, st)
	for _, want := range []string{"#0001", "#0006", "失败", "成功 ×155", "[SYS INFO]", "connection refused"} {
		if !strings.Contains(txt, want) {
			t.Errorf("复制文本缺少 %q；got=%q", want, txt)
		}
	}

	// —— 筛选：仅失败 ——
	st.listFilter = "fail"
	st.listExpand = 0
	tt.Frame()
	if rows := buildSendLogRows(ts, st); len(rows) != 1 || rows[0].kind != "pulse" || rows[0].p.seq != 6 {
		t.Errorf("仅失败筛选应只剩 #0006，得到 %+v", rows)
	}
	// —— 筛选：系统事件 ——
	st.listFilter = "sys"
	tt.Frame()
	if rows := buildSendLogRows(ts, st); len(rows) != 1 || rows[0].kind != "sys" {
		t.Errorf("系统事件筛选应只剩 1 条 SYS，得到 %+v", rows)
	}
	st.listFilter = ""
	tt.Frame()

	// —— 发送中：按钮带橙点；弹层末尾出现「发送中」占位行 + 头部直接给「停止发送」 ——
	ts.running["start"] = func() {}
	tt.Frame()
	tt.Frame()
	if _, ok := st.inFlight(ts); !ok {
		t.Errorf("running[start] 存在时应合成发送中占位行")
	}
	if !tt.HasText("停止发送") {
		t.Errorf("发送中打开弹层时，头部应直接提供「停止发送」")
	}
	if rows := buildSendLogRows(ts, st); rows[len(rows)-1].kind != "run" {
		t.Errorf("列表末尾应出现 发送中 占位行，得到 %+v", rows[len(rows)-1])
	}
	delete(ts.running, "start")
	tt.Frame()
	if _, ok := st.inFlight(ts); ok {
		t.Errorf("未发送时不应有发送中占位行")
	}

	// —— 清空：逐条结果与系统事件一起清掉 ——
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("点击清空失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if len(st.pulses) != 0 || len(ts.logs["send-log"].lines) != 0 {
		t.Errorf("清空后应无发送记录与系统事件：pulses=%d logs=%d", len(st.pulses), len(ts.logs["send-log"].lines))
	}
	if !st.runStart.IsZero() || !st.runEnd.IsZero() {
		t.Errorf("清空后应重置计时")
	}
	// 空态提示
	if !tt.HasText("尚无发送记录") {
		t.Errorf("清空后弹层应显示空态；texts=%v", tt.Texts())
	}

	// —— 关闭弹层 ——
	if err := tt.Click("关闭 ESC"); err != nil {
		t.Fatalf("点击关闭失败: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.listOpen {
		t.Errorf("点「关闭 ESC」后应关闭弹层")
	}

	// —— 上限 500：超出丢弃最旧的 ——
	for i := 1; i <= 520; i++ {
		st.appendPulse(events.UiEvent{Seq: i, OK: true, Count: 1, Size: 100, Digest: "X", Text: "m"})
	}
	if len(st.pulses) != sendMaxPulses {
		t.Errorf("发送记录应保留最近 %d 条，得到 %d", sendMaxPulses, len(st.pulses))
	}
	if st.pulses[0].seq != 21 || st.pulses[len(st.pulses)-1].seq != 520 {
		t.Errorf("超出上限应丢弃最旧的：#%d..#%d", st.pulses[0].seq, st.pulses[len(st.pulses)-1].seq)
	}

	// —— 开始新一轮发送：beginRun 清零 ——
	st.beginRun()
	if len(st.pulses) != 0 || st.runStart.IsZero() || !st.runEnd.IsZero() {
		t.Errorf("beginRun 应清空发送记录并重新计时")
	}
}

// TestSendLogSyntheticInFlight 发送中占位：seq = 最后一条 + 1；多行系统事件压成一行（不撑高行）。
func TestSendLogSyntheticInFlight(t *testing.T) {
	st := &sendUIState{listFollow: true}
	ts := &toolState{running: map[string]context.CancelFunc{"start": func() {}}}
	if p, ok := st.inFlight(ts); !ok || p.seq != 1 || p.state != "run" {
		t.Errorf("空记录时发送中占位应为 seq=1/run，得到 %+v ok=%v", p, ok)
	}
	st.appendPulse(events.UiEvent{Seq: 7, OK: true, Count: 1, Size: 10, Text: "a"})
	if p, ok := st.inFlight(ts); !ok || p.seq != 8 {
		t.Errorf("发送中占位 seq 应为最后一条 + 1 = 8，得到 %+v", p)
	}
	if got := sendOneLine("line1\r\nline2\nline3"); got != "line1 ⏎ line2 ⏎ line3" {
		t.Errorf("多行文本应压成一行，得到 %q", got)
	}
	if got := sendDurText(1500 * time.Millisecond); got != "1.5s" {
		t.Errorf("用时格式不对: %q", got)
	}
	if got := sendDurText(0); got != "—" {
		t.Errorf("未发送时用时应为 —，得到 %q", got)
	}
}
