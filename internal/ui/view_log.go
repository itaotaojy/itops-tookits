package ui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// maxLogLines 日志流保留的最大行数（规约 R9：日志必须截断，禁止无限增长）。
const maxLogLines = 2000

// logLine 一行日志。
type logLine struct {
	Level string // info | warn | error | ok | alert
	Text  string
	At    time.Time // 写入时刻（发送日志列表按时间与逐条结果混排）
}

// logState 日志流视图的跨帧状态（R4：ListState 是字段）。
type logState struct {
	lines []logLine
	list  ui.ListState
}

// append 追加一行，超出上限时丢弃最旧的行。
func (ls *logState) append(level, text string) {
	if level == "" {
		level = "info"
	}
	ls.lines = append(ls.lines, logLine{Level: level, Text: text, At: time.Now()})
	if len(ls.lines) > maxLogLines {
		drop := len(ls.lines) - maxLogLines
		ls.lines = append([]logLine(nil), ls.lines[drop:]...)
	}
}

// renderLog 渲染日志流视图：只读 List（虚拟化，仅构建可见行），新的行在底部跟随。
// height == 0 表示占满剩余空间；> 0 为固定高度（页内下方有表格时使用）。
func (a *App) renderLog(c *ui.Context, ts *toolState, v tool.ViewSpec, p appPalette, height float32) {
	ls := ts.logs[v.ID]
	if ls == nil {
		return
	}
	title := "运行日志"
	if v.Title != "" {
		title = v.Title
	}
	box := ui.Column(c.Key("logpane-"+v.ID)).FillWidth().Padding(10, 12).Gap(4).Radius(10).
		Background(p.SurfaceAlt).Border(1, p.Border)
	if height > 0 {
		box.Height(height)
	} else {
		box.Grow(1).MinHeight(120)
	}
	box.Children(func() {
		ui.Row(c.Key("log-head-" + v.ID)).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, iconTerminal).FontSize(12).TextColor(p.TextMuted).Shrink(0)
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.TextMuted)
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("%d 行", len(ls.lines))).FontSize(11).TextColor(p.TextFaint)
		})
		if len(ls.lines) == 0 {
			ui.Text(c, "（暂无日志）").FontSize(12).TextColor(p.TextFaint).Padding(2, 0)
			return
		}
		ui.List(c.Key("log-list-"+v.ID), &ls.list, len(ls.lines), func(i int) {
			ln := ls.lines[i]
			col := p.Text
			switch ln.Level {
			case "error":
				col = p.Danger
			case "warn":
				col = p.Warning
			case "alert":
				col = p.Warning
			case "ok":
				col = p.Success
			}
			ui.Text(c, ln.Text).FontSize(12).TextColor(col).SingleLine().Padding(1, 0)
		}).Grow(1)
	})
}
