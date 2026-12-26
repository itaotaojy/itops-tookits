package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// 本文件实现 Syslog 接收页底部的「运行 / 接收日志」细栏（深色，两套主题下保持同一材质）：
// 收起时 34px 一行（标题 + 条数 + 最新一条 + 行数 + 复制 / 导出 / 清空 / 展开），展开时 198px 显示完整日志流。
// 与发送页「发送记录」弹层不同，接收页按原型把日志做成始终可见的底部细栏，点击「接收日志」按钮或细栏左侧区域展开 / 收起。

const (
	recvLogStripH     float32 = 34
	recvLogStripOpenH float32 = 198
	recvLogStripBG            = "#17191D"
	recvLogStripLine2         = "#282C34"
	recvLogBtnLine            = "#343943"
	recvLogBtnHover           = "#5A616E"
)

// recvLogs 取接收页的运行日志流（recv-log）。
func recvLogs(ts *toolState) *logState {
	if ts == nil {
		return nil
	}
	if id := ts.firstLogView("console"); id != "" {
		if ls := ts.logs[id]; ls != nil {
			return ls
		}
	}
	return ts.logs["recv-log"]
}

// recvLogColor 日志级别 → 深色细栏里的文字颜色。
func recvLogColor(level string) ui.Color {
	switch level {
	case "ok":
		return ui.Hex("#6EE7A8")
	case "warn", "alert":
		return ui.Hex("#FCD37D")
	case "error":
		return ui.Hex("#FF8A7A")
	default:
		return ui.Hex("#C9CED8")
	}
}

// recvLogLineText 一行日志的展示文本（时刻 + 级别 + 内容）。
func recvLogLineText(ln logLine) string {
	lvl := strings.ToUpper(strings.TrimSpace(ln.Level))
	if lvl == "" {
		lvl = "INFO"
	}
	return fmt.Sprintf("%s  [%s] %s", ln.At.Format("15:04:05"), lvl, ln.Text)
}

// recvLogCopyText 复制 / 导出的整段日志文本。
func recvLogCopyText(ls *logState) string {
	if ls == nil || len(ls.lines) == 0 {
		return ""
	}
	var b strings.Builder
	for _, ln := range ls.lines {
		b.WriteString(recvLogLineText(ln))
		b.WriteByte('\n')
	}
	return b.String()
}

// recvFlashText 深色小按钮在完成高亮态下的文字色（成功绿 / 失败红）；无高亮返回 false。
func (a *App) recvFlashText(key string) (ui.Color, bool) {
	ok, active := a.btnFlashing(key)
	if !active {
		return ui.Color{}, false
	}
	if ok {
		return ui.Hex("#6EE7A8"), true
	}
	return ui.Hex("#FF8A7A"), true
}

// recvLogBtn 深色细栏里的小按钮（复制 / 导出 / 清空 / 展开）。
func (a *App) recvLogBtn(c *ui.Context, o opsPalette, key, label, flashKey string, disabled bool, onClick func()) {
	fg := ui.Hex("#B9BEC7")
	if col, active := a.recvFlashText(flashKey); active {
		fg = col
	}
	if disabled {
		fg = ui.Hex("#5A616D")
	}
	b := ui.ButtonBase(c.Key(key)).Padding(1, 8).Height(22).Radius(4).Background(ui.Transparent).
		Border(1, ui.Hex(recvLogBtnLine)).TextColor(fg).FontSize(11).Shrink(0).AlignItems(ui.Center).Justify(ui.Center)
	if disabled {
		b.Disabled(true)
	} else if b.Hovered() {
		b.BorderColor(ui.Hex(recvLogBtnHover))
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(fg).SingleLine()
	})
	if b.Clicked() && !disabled {
		onClick()
	}
}

// recvLogStrip 底部日志细栏。
func (a *App) recvLogStrip(c *ui.Context, o opsPalette, ts *toolState, st *recvUIState) {
	ls := recvLogs(ts)
	if ls == nil {
		return
	}
	n := len(ls.lines)
	h := recvLogStripH
	if st.logOpen {
		h = recvLogStripOpenH
	}
	ui.Column(c.Key("recv-logstrip")).FillWidth().Height(h).Shrink(0).Background(ui.Hex(recvLogStripBG)).
		BorderWidth(1, 0, 0, 0).BorderColor(ui.Hex("#0D0E11")).Children(func() {
		// 细栏行
		ui.Row(c.Key("recv-logbar")).FillWidth().Height(33).Shrink(0).Padding(0, 14).AlignItems(ui.Center).Gap(10).Children(func() {
			// 左侧：标题 + 条数 + 最新一条 + 行数（整块可点击展开 / 收起）
			toggle := ui.ButtonBase(c.Key("recv-log-toggle")).Grow(1).Height(33).Padding(0, 0).AlignItems(ui.Center).
				Background(ui.Transparent).Border(0, ui.Transparent)
			toggle.Children(func() {
				ui.Row(c.Key("recv-logbar-left")).Grow(1).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, "运行 / 接收日志").FontSize(11.5).FontWeight(600).TextColor(ui.Hex("#F0EFEA")).SingleLine()
					ui.Box(c.Key("recv-log-cnt")).Padding(0, 6).Radius(8).Background(ui.Hex("#2B2F36")).Shrink(0).Children(func() {
						ui.Text(c, fmt.Sprint(n)).FontSize(10).Font(o.Mono).TextColor(ui.Hex("#BFC4CE")).SingleLine()
					})
					latest := "就绪"
					latestCol := ui.Hex("#A7B0BC")
					if n > 0 {
						ln := ls.lines[n-1]
						latest = recvShort(recvLogLineText(ln), 140)
						latestCol = recvLogColor(ln.Level)
					}
					ui.Text(c, latest).FontSize(11).Font(o.Mono).TextColor(latestCol).Grow(1).SingleLine()
					ui.Text(c, fmt.Sprintf("%d 行", n)).FontSize(10).Font(o.Mono).TextColor(ui.Hex("#7C8088")).SingleLine()
				})
			})
			if toggle.Clicked() {
				st.logOpen = !st.logOpen
			}

			// 右侧：复制 / 导出 / 清空 / 展开收起
			a.recvLogBtn(c, o, "recv-log-copy", "复制", "recv|recv-log-copy", n == 0, func() {
				c.Services().WriteClipboard(recvLogCopyText(ls))
				a.flashBtn("recv|recv-log-copy", true)
			})
			a.recvLogBtn(c, o, "recv-log-export", "导出", "recv|recv-log-export", n == 0, func() {
				path, err := a.recvExportText("syslog_recv_log_"+recvStamp()+".txt", recvLogCopyText(ls))
				if err != nil {
					a.recvSetFootNote(st, "导出日志失败: "+err.Error())
					a.flashBtn("recv|recv-log-export", false)
				} else {
					_ = path
					a.flashBtn("recv|recv-log-export", true)
				}
			})
			a.recvLogBtn(c, o, "recv-log-clear", "清空", "recv|recv-log-clear", n == 0, func() {
				ls.lines = nil
				ls.list = ui.ListState{}
				a.flashBtn("recv|recv-log-clear", true)
			})
			toggleLabel := "展开 ↑"
			if st.logOpen {
				toggleLabel = "收起 ↓"
			}
			a.recvLogBtn(c, o, "recv-log-expand", toggleLabel, "", false, func() {
				st.logOpen = !st.logOpen
			})
		})

		// 展开后的日志流
		if !st.logOpen {
			return
		}
		ui.Column(c.Key("recv-logbody")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Padding(6, 14, 10, 14).
			BorderWidth(1, 0, 0, 0).BorderColor(ui.Hex(recvLogStripLine2)).Children(func() {
			if n == 0 {
				ui.Text(c, "（暂无日志）").FontSize(11).Font(o.Mono).TextColor(ui.Hex("#7C8088")).SingleLine()
				return
			}
			ls.list.FollowEnd = true
			ui.List(c.Key("recv-log-lines"), &ls.list, n, func(i int) {
				ln := ls.lines[i]
				ui.Text(c, recvLogLineText(ln)).FontSize(11).Font(o.Mono).TextColor(recvLogColor(ln.Level)).
					SingleLine().Padding(1, 0)
			}).Grow(1).FillWidth()
		})
	})
}

// 防止 time 包在仅用上述辅助时被误判未使用（logLine.At 类型为 time.Time）。
var _ = time.Time{}
