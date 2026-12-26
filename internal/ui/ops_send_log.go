package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// 本文件实现 Syslog 发送页的「发送记录」：底部动作条上「开始发送」旁的按钮 + 可打开的「发送记录」弹层列表。
// - 入口：底部动作条「开始发送」右侧的「发送记录」按钮（带条数；发送中显示橙点），点击打开弹层，不改页面布局。
// - 列表：弹层（1020 宽纸面卡片），虚拟滚动，支持筛选（全部 / 失败 / 系统事件）、点击行展开完整报文、复制全部、清空；
//   高码率（>200 条/s）时引擎按 100ms 批次聚合，列表里显示为「成功 ×N」。

// ---------- 嵌板配色（深色，两套主题都保持深色材质） ----------

type sendBezelPalette struct {
	BG   ui.Color
	Line ui.Color

	Ink ui.Color
	Dim ui.Color

	Ok   ui.Color
	Fail ui.Color
	Run  ui.Color
	Zero ui.Color
}

func sendBezelFor(dark bool) sendBezelPalette {
	if dark {
		return sendBezelPalette{
			BG: ui.Hex("#0F1114"), Line: ui.Hex("#272B33"),
			Ink: ui.Hex("#F2F1EC"), Dim: ui.Hex("#7F8691"),
			Ok: ui.Hex("#2FD27D"), Fail: ui.Hex("#F0655A"), Run: ui.Hex("#7C8088"), Zero: ui.Hex("#5A616D"),
		}
	}
	return sendBezelPalette{
		BG: ui.Hex("#191B1F"), Line: ui.Hex("#31353D"),
		Ink: ui.Hex("#F2F1EC"), Dim: ui.Hex("#8C919B"),
		Ok: ui.Hex("#2FD27D"), Fail: ui.Hex("#F0655A"), Run: ui.Hex("#7C8088"), Zero: ui.Hex("#5A616D"),
	}
}

// sendOneLine 把多行文本压成一行（系统事件里可能带 \n），换行用「 ⏎ 」表示。
func sendOneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\n", " ⏎ ")
	return s
}

// ---------- 底部动作条「发送记录」按钮 ----------

// sendLogBtn 底部动作条上的「发送记录」按钮，紧挨「开始发送」：点击打开「发送记录」弹层列表。
// 有记录时在按钮上带条数（有失败时条数标红），发送中左侧显示橙点。
func (a *App) sendLogBtn(c *ui.Context, o opsPalette, ts *toolState, st *sendUIState) {
	_, failN := st.pulseStats()
	sysN := 0
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		sysN = len(ls.lines)
	}
	total := len(st.pulses) + sysN
	live := ts.running["start"] != nil

	b := ui.ButtonBase(c.Key("send-logrec-btn")).Padding(5, 10).Radius(5).AlignItems(ui.Center).Justify(ui.Center).Gap(6).
		Background(o.Card).TextColor(o.Ink).Border(1, o.Line2).FontSize(11.5).Shrink(0)
	if st.listOpen {
		b.Background(o.Plate2).BorderColor(o.Ink3)
	} else if b.Hovered() {
		b.Background(o.Plate2).BorderColor(o.Ink3)
	}
	b.Children(func() {
		if live {
			ui.Box(c.Key("send-logrec-live")).Size(7, 7).Radius(4).Background(o.Accent).Shrink(0)
		}
		ui.Text(c, "发送记录").FontSize(11.5).FontWeight(600).SingleLine()
		if total > 0 {
			numCol := o.Ink3
			if failN > 0 {
				numCol = o.Err
			}
			ui.Text(c, fmt.Sprint(total)).FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(numCol).SingleLine()
		}
	})
	if b.Clicked() {
		st.listOpen = true
		st.listFilter = ""
		st.listExpand = 0
	}
}

// ---------- 发送日志（列表弹层） ----------

// sendLogRow 是列表中的一行：逐条发送结果（脉冲）/ 正在发送占位 / 系统事件。
type sendLogRow struct {
	kind  string // pulse | run | sys
	key   string
	p     sendPulse
	level string
	text  string
	at    time.Time
}

// buildSendLogRows 按当前筛选合并「逐条发送结果」与「系统事件」，按时间升序；同一毫秒内系统事件在前。
func buildSendLogRows(ts *toolState, st *sendUIState) []sendLogRow {
	var rows []sendLogRow
	ls := ts.logs[ts.firstLogView(ts.pageID)]
	if st.listFilter != "sys" {
		for _, p := range st.pulses {
			if st.listFilter == "fail" && p.state != "fail" {
				continue
			}
			rows = append(rows, sendLogRow{kind: "pulse", p: p, at: p.at})
		}
		if p, ok := st.inFlight(ts); ok && st.listFilter != "fail" {
			rows = append(rows, sendLogRow{kind: "run", p: p, at: p.at})
		}
	}
	if st.listFilter != "fail" && ls != nil {
		for _, ln := range ls.lines {
			rows = append(rows, sendLogRow{kind: "sys", level: ln.Level, text: ln.Text, at: ln.At})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].at, rows[j].at
		if a.Equal(b) {
			// 同一时刻：系统事件排在前面（它描述的是「开始 / 结束」这类上下文）。
			return rows[i].kind == "sys" && rows[j].kind != "sys"
		}
		return a.Before(b)
	})
	for i := range rows {
		r := &rows[i]
		switch r.kind {
		case "sys":
			r.key = fmt.Sprintf("%d-sys", i)
		default:
			r.key = fmt.Sprintf("%d-%d-%s", i, r.p.seq, r.p.state)
		}
	}
	return rows
}

// sendLogView 是列表渲染需要的只读上下文。
type sendLogView struct {
	o        opsPalette
	bz       sendBezelPalette
	target   string // 目标 host:port / TRANSPORT
	rate     string // 速率上限（原样文本，可为空）
	semantic string // 发送语义（原样字节 / 重新生成报文头）
	live     bool   // 是否正在发送
}

// sendLogText 生成「复制全部」的纯文本：系统事件与逐条结果按时间顺序，一行一条。
func buildSendLogCopyText(v sendLogView, ts *toolState, st *sendUIState) string {
	var b strings.Builder
	for _, r := range buildSendLogRows(ts, st) {
		switch r.kind {
		case "sys":
			fmt.Fprintf(&b, "%s  [SYS %s] %s\n", r.at.Format("15:04:05.000"), strings.ToUpper(r.level), r.text)
		case "run":
			fmt.Fprintf(&b, "%s  #%04d  发送中\n", r.at.Format("15:04:05.000"), r.p.seq)
		default:
			p := r.p
			stTxt := "成功"
			if p.state == "fail" {
				stTxt = "失败"
			} else if p.count > 1 {
				stTxt = fmt.Sprintf("成功 ×%d", p.count)
			}
			fmt.Fprintf(&b, "%s  #%04d  %s  %d B  FNV %s  %s\n", p.at.Format("15:04:05.000"), p.seq, stTxt, p.bytes, dashText(p.digest), sendOneLine(p.text))
			if p.state == "fail" {
				fmt.Fprintf(&b, "    错误: %s\n", sendOneLine(p.err))
			}
		}
	}
	return b.String()
}

func dashText(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// sendLogListModal 「发送记录」弹层：读数字带 + 筛选 + 虚拟滚动列表 + 行内展开。
func (a *App) sendLogListModal(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	if !st.listOpen {
		return
	}
	bz := sendBezelFor(o.Dark)
	ls := ts.logs[ts.firstLogView(ts.pageID)]
	sysN := 0
	if ls != nil {
		sysN = len(ls.lines)
	}
	okN, failN := st.pulseStats()
	runN := 0
	if ts.running["start"] != nil {
		runN = 1
	}
	allN := len(st.pulses) + runN + sysN

	// 目标 / 速率上限 / 语义：从表单当前值取（只读展示）。
	target := "—"
	rate := ""
	semantic := "原样字节"
	if fs != nil {
		h := strings.TrimSpace(fs.text["host"])
		pt := strings.TrimSpace(fs.text["port"])
		tr := strings.ToUpper(strings.TrimSpace(fs.text["transport"]))
		if h != "" || pt != "" {
			target = h + ":" + pt + " / " + tr
		}
		if r := strings.TrimSpace(fs.text["max_rate"]); r != "" {
			rate = r + " 条/s"
		}
	}
	if st.mode == sendModeRegen {
		semantic = "重新生成报文头"
	}
	v := sendLogView{o: o, bz: bz, target: target, rate: rate, semantic: semantic, live: runN > 0}

	rows := buildSendLogRows(ts, st)
	st.listState.FollowEnd = st.listFollow
	st.listState.Key = func(i int) any {
		if i >= 0 && i < len(rows) {
			return rows[i].key
		}
		return i
	}

	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c.Key("ll-root")).Width(1020).Children(func() {
			// —— 头部 ——
			ui.Row(c.Key("ll-hd")).FillWidth().Height(52).Padding(0, 14, 0, 16).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "03").FontSize(11).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
				ui.Text(c, "发送记录").FontSize(15).FontWeight(700).TextColor(o.Ink).SingleLine()
				sub := "DISPATCH LOG"
				subCol := o.Ink3
				if v.live {
					sub = "DISPATCH LOG · LIVE"
					subCol = o.Accent
				}
				ui.Text(c, sub).FontSize(10).FontWeight(600).Font(o.Mono).TextColor(subCol).SingleLine()
				ui.Box(c).Grow(1)
				// 发送中没有被弹层挡住：弹层头部直接给「停止发送」，不用先关弹层再找按钮。
				if v.live && fs != nil && t != nil {
					if act := findAction(t.Actions(), "stop"); act != nil {
						if opsBtn(c, o, "ll-stop", "停止发送", opsBtnDanger, true, ts.running["stop"] != nil).Clicked() && ts.running["stop"] == nil {
							a.startAction(ts, t, act, fs.params())
						}
					}
				}
				if opsBtn(c, o, "ll-copy", "复制全部", a.sendFlashKind("send|ll-copy", opsBtnCard), true, false).Clicked() {
					c.Services().WriteClipboard(buildSendLogCopyText(v, ts, st))
					a.flashBtn("send|ll-copy", true)
				}
				if opsBtn(c, o, "ll-clear", "清空", opsBtnGhost, true, len(st.pulses) == 0 && sysN == 0).Clicked() {
					st.clearLog(ts)
				}
				if opsBtn(c, o, "ll-close", "关闭 ESC", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})

			// —— 读数字带（黑底） ——
			ui.Column(c.Key("ll-ro-wrap")).FillWidth().Padding(12, 16, 0, 16).Children(func() {
				ui.Row(c.Key("ll-readout")).FillWidth().Height(44).Background(bz.BG).Border(1, bz.Line).Radius(6).
					Padding(0, 14).AlignItems(ui.Center).Gap(16).Children(func() {
					ro := func(label, val string, col ui.Color) {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
							ui.Text(c, label).FontSize(10.5).TextColor(bz.Dim).SingleLine()
							ui.Text(c, val).FontSize(13.5).FontWeight(700).Font(o.Mono).TextColor(col).SingleLine()
						})
					}
					sep := func() {
						ui.Box(c).Width(1).Height(16).Background(bz.Line).Shrink(0)
					}
					okCol := bz.Zero
					if okN > 0 {
						okCol = bz.Ok
					}
					failCol := bz.Zero
					if failN > 0 {
						failCol = bz.Fail
					}
					runCol := bz.Zero
					if runN > 0 {
						runCol = ui.Hex("#D7DBE2")
					}
					ro("成功", fmt.Sprint(okN), okCol)
					sep()
					ro("失败", fmt.Sprint(failN), failCol)
					sep()
					ro("进行中", fmt.Sprint(runN), runCol)
					sep()
					ro("共", fmt.Sprintf("%d 条", okN+failN), bz.Ink)
					sep()
					ro("用时", sendDurText(st.runDur(time.Now())), bz.Ink)
					if v.rate != "" {
						sep()
						ro("速率上限", v.rate, bz.Ink)
					}
					ui.Box(c).Grow(1)
					ro("目标", v.target, ui.Hex("#E6E6E2"))
				})
			})

			// —— 筛选 chips + 自动跟随 ——
			ui.Row(c.Key("ll-filters")).FillWidth().Height(46).Padding(0, 16).AlignItems(ui.Center).Gap(6).Children(func() {
				a.sendFilterChip(c, o, st, "all", "全部", allN)
				a.sendFilterChip(c, o, st, "fail", "失败", failN)
				a.sendFilterChip(c, o, st, "sys", "系统事件", sysN)
				ui.Box(c).Grow(1)
				a.sendCheckToggle(c, o, "ll-follow", "自动跟随最新", st.listFollow, func(on bool) {
					st.listFollow = on
					if on {
						st.listState.ScrollToEnd()
					}
				})
			})

			// —— 列头 ——
			ui.Row(c.Key("ll-cols")).FillWidth().Height(30).Padding(0, 18).AlignItems(ui.Center).
				Background(o.Plate).BorderWidth(1, 0, 1, 0).BorderColor(o.Line).Children(func() {
				colHd := func(label string, w float32) {
					t := ui.Text(c, label).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					if w > 0 {
						t.Width(w)
					} else {
						t.Grow(1)
					}
				}
				colHd("SEQ", 66)
				colHd("时间", 108)
				colHd("状态", 98)
				colHd("字节", 62)
				colHd("指纹 FNV", 92)
				colHd("报文 / 系统事件", 0)
			})

			// —— 虚拟滚动列表 ——
			ui.Column(c.Key("ll-rows")).FillWidth().Height(430).Background(o.Card).Children(func() {
				if len(rows) == 0 {
					msg := "尚无发送记录 · 点「开始发送」后，每成功 / 失败一条报文都会记录在这里"
					if st.listFilter == "fail" && len(st.pulses) > 0 {
						msg = "本轮没有失败的报文"
					} else if st.listFilter == "sys" && sysN == 0 {
						msg = "暂无系统事件"
					}
					ui.Column(c.Key("ll-empty")).FillWidth().FillHeight().AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
						ui.Text(c, "—").FontSize(16).Font(o.Mono).TextColor(o.Ink3)
						ui.Text(c, msg).FontSize(11.5).TextColor(o.Ink3).SingleLine()
					})
					return
				}
				ui.List(c.Key("send-log-list"), &st.listState, len(rows), func(i int) {
					if i < 0 || i >= len(rows) {
						return
					}
					r := rows[i]
					switch r.kind {
					case "sys":
						a.sendLogSysRow(c, v, r)
					case "run":
						a.sendLogPulseItem(c, v, st, r, true)
					default:
						a.sendLogPulseItem(c, v, st, r, false)
					}
				}).FillWidth().Grow(1)
			})

			// —— 页脚 ——
			ui.Row(c.Key("ll-ft")).FillWidth().Height(36).Padding(0, 18).AlignItems(ui.Center).Gap(8).
				Background(o.Plate).BorderWidth(1, 0, 0, 0).BorderColor(o.Line).Children(func() {
				ui.Text(c, "最近 500 条 · 更早的已丢弃").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, "·").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, "列表虚拟滚动，只渲染可见行").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, "·").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, "高于 200 条/s 按 100ms 批次聚合（×N = 一批条数）").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				ui.Text(c, "点击行展开 / 收起完整报文").FontSize(10.5).TextColor(o.Ink3).SingleLine()
			})
		})
	})
	if !open {
		st.listOpen = false
	}
}

// sendDurText 用时格式化：<1s 显示毫秒，否则 3.2s / 1m02s。
func sendDurText(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// sendFilterChip 筛选 chip：选中 = 纸白底黑字，未选 = 透明描边。
func (a *App) sendFilterChip(c *ui.Context, o opsPalette, st *sendUIState, val, label string, n int) {
	active := (val == "all" && st.listFilter == "") || st.listFilter == val
	b := ui.ButtonBase(c.Key("ll-chip-"+val)).Padding(4, 10).Radius(12).AlignItems(ui.Center).Gap(5).Shrink(0)
	if active {
		b.Background(o.Ink).TextColor(o.Card)
	} else {
		b.Background(o.Card).Border(1, o.Line).TextColor(o.Ink2)
		if b.Hovered() {
			b.BorderColor(o.Line2)
			b.Background(o.Plate2)
		}
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(600).SingleLine()
		numCol := o.Ink3
		if active {
			numCol = o.Card
		}
		ui.Text(c, fmt.Sprint(n)).FontSize(10).FontWeight(700).Font(o.Mono).TextColor(numCol).SingleLine()
	})
	if b.Clicked() {
		if val == "all" {
			st.listFilter = ""
		} else {
			st.listFilter = val
		}
		st.listExpand = 0
		st.listState.ScrollTo(0, ui.Start)
	}
}

// sendLogPulseItem 列表中的一条发送结果（成功 / 失败 / 发送中占位）；点击展开 / 收起报文细节。
func (a *App) sendLogPulseItem(c *ui.Context, v sendLogView, st *sendUIState, r sendLogRow, inflight bool) {
	p := r.p
	sel := !inflight && st.listExpand == p.seq
	bg := v.o.Card
	hb := v.o.Plate
	h := float32(36)
	if p.state == "fail" {
		bg, hb, h = v.o.ErrSoft, v.o.ErrSoft, 56
	}
	if sel {
		bg, hb = v.o.Plate2, v.o.Plate2
	}
	btn := ui.ButtonBase(c.Key("lrb-" + r.key)).FillWidth().Height(h).AlignItems(ui.Center)
	if p.state == "fail" {
		btn.Padding(0, 18).BorderWidth(0, 0, 0, 2).BorderColor(v.o.Err)
	} else {
		btn.Padding(0, 18)
	}
	btn.Background(bg)
	if btn.Hovered() && p.state != "fail" && !sel {
		btn.Background(hb)
	}
	btn.Children(func() {
		if p.state == "fail" {
			ui.Column(c.Key("lrc-" + r.key)).FillWidth().Grow(1).Children(func() {
				ui.Row(c.Key("lrr-" + r.key)).FillWidth().Height(34).AlignItems(ui.Center).Children(func() {
					a.sendLogPulseCells(c, v, r.key, p, false)
				})
				ui.Text(c, "└ 错误  "+sendOneLine(p.err)).FillWidth().FontSize(10.5).Font(v.o.Mono).TextColor(v.o.Err).SingleLine()
			})
		} else {
			ui.Row(c.Key("lrr-" + r.key)).FillWidth().Height(34).AlignItems(ui.Center).Children(func() {
				a.sendLogPulseCells(c, v, r.key, p, inflight)
			})
		}
	})
	if btn.Clicked() && !inflight {
		if st.listExpand == p.seq {
			st.listExpand = 0
		} else {
			st.listExpand = p.seq
		}
	}
	if sel {
		a.sendLogDetail(c, v, p)
	}
}

// sendLogPulseCells 一行发送结果的各列：SEQ / 时间 / 状态 / 字节 / 指纹 / 报文。
func (a *App) sendLogPulseCells(c *ui.Context, v sendLogView, key string, p sendPulse, inflight bool) {
	o := v.o
	ui.Text(c, fmt.Sprintf("#%04d", p.seq)).Width(66).FontSize(11).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()

	ui.Text(c, p.at.Format("15:04:05.000")).Width(108).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()

	stTxt, stCol, dotCol := "成功", o.Ok, v.bz.Ok
	switch p.state {
	case "fail":
		stTxt, stCol, dotCol = "失败", o.Err, v.bz.Fail
	case "run":
		stTxt, stCol, dotCol = "发送中", o.Ink3, v.bz.Run
	default:
		if p.count > 1 {
			stTxt = fmt.Sprintf("成功 ×%d", p.count)
		}
	}
	ui.Row(c.Key("lrs-" + key)).Width(98).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
		ui.Box(c).Size(7, 7).Radius(4).Background(dotCol).Shrink(0)
		ui.Text(c, stTxt).FontSize(11).FontWeight(650).TextColor(stCol).SingleLine()
	})

	bytesTxt := "—"
	if p.bytes > 0 {
		bytesTxt = fmt.Sprintf("%d B", p.bytes)
	}
	ui.Text(c, bytesTxt).Width(62).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()

	ui.Text(c, dashText(p.digest)).Width(92).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()

	msg := sendOneLine(p.text)
	if inflight {
		msg = "正在写入 socket…"
	}
	if msg == "" {
		msg = "—"
	}
	ui.Text(c, msg).Grow(1).FontSize(11.5).Font(o.Mono).TextColor(o.Ink).SingleLine()
}

// sendLogDetail 展开在行下方的细节块：完整报文（可换行）+ 目标 / 字节 / 指纹 / 语义。
func (a *App) sendLogDetail(c *ui.Context, v sendLogView, p sendPulse) {
	o := v.o
	ui.Column(c.Key(fmt.Sprintf("lld-%d", p.seq))).FillWidth().Background(o.Plate2).
		BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Padding(10, 18, 11, 84).Gap(6).Children(func() {
		if p.text != "" {
			ui.Row(c.Key(fmt.Sprintf("lld-msg-%d", p.seq))).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
				ui.Text(c, "报文").Width(44).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				ui.Text(c, p.text).Grow(1).FontSize(11.5).Font(o.Mono).TextColor(o.Ink)
			})
		}
		bytesTxt := "—"
		if p.bytes > 0 {
			bytesTxt = fmt.Sprintf("%d B", p.bytes)
		}
		meta := fmt.Sprintf("目标 %s    字节 %s    指纹 FNV-1A %s    语义 %s", v.target, bytesTxt, dashText(p.digest), v.semantic)
		ui.Row(c.Key(fmt.Sprintf("lld-meta-%d", p.seq))).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			ui.Text(c, "参数").Width(44).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Text(c, meta).Grow(1).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).SingleLine()
		})
		if p.count > 1 {
			lo := p.seq - p.count + 1
			if lo < 0 {
				lo = 0
			}
			ui.Text(c, fmt.Sprintf("本批 %d 条按 100ms 聚合（seq #%04d–#%04d），报文为末条样本", p.count, lo, p.seq)).
				FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		}
	})
}

// sendLogSysRow 列表中的系统事件行（SYS 徽标 + 时间 + 文本）。
func (a *App) sendLogSysRow(c *ui.Context, v sendLogView, r sendLogRow) {
	o := v.o
	ui.Row(c.Key("lrsys-"+r.key)).FillWidth().Height(30).Padding(0, 18).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(66).Shrink(0).Children(func() {
			pill := ui.Box(c.Key("syspill-"+r.key)).Padding(1.5, 6).Radius(3).Border(1, o.Accent.Alpha(0.45)).Shrink(0)
			pill.Children(func() {
				ui.Text(c, "SYS").FontSize(9).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			})
		})
		ui.Text(c, r.at.Format("15:04:05.000")).Width(108).FontSize(11).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		ui.Box(c).Width(98).Shrink(0)
		ui.Box(c).Width(62).Shrink(0)
		ui.Box(c).Width(92).Shrink(0)
		ui.Text(c, sendOneLine(r.text)).Grow(1).FontSize(11).Font(o.Mono).TextColor(sendLogColor(o, r.level)).SingleLine()
	})
}
