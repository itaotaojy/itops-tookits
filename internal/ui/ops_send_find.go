package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"
)

// 本文件实现 Syslog 发送页的内置查找：
//   - 「发送的数据」：查找最终报文（大小写不敏感），全部命中高亮、当前命中实心橙底并自动滚入视窗；
//     Enter / ‹ › 循环跳转；命中后可一键「修改原文」（原样字节 → 左侧原始报文源同一处选中并聚焦）或「在微调中修改」。
//   - 「微调」：查找主机 / 应用 / Facility / Severity / PID / 消息内容（label 与值都扫）；
//     命中字段描边变橙，文本字段内命中词直接选中并滚入视窗；「定位修改」把键盘焦点放进该字段，直接键入覆盖。

// findAllFold 返回 q 在 text 中所有不重叠命中的 rune 偏移 [start, end)；大小写不敏感；q 为空返回 nil。
func findAllFold(text, q string) [][2]int {
	qr := []rune(q)
	if len(qr) == 0 || text == "" {
		return nil
	}
	tr := []rune(text)
	if len(tr) < len(qr) {
		return nil
	}
	var out [][2]int
	for i := 0; i+len(qr) <= len(tr); {
		if strings.EqualFold(string(tr[i:i+len(qr)]), string(qr)) {
			out = append(out, [2]int{i, i + len(qr)})
			i += len(qr)
		} else {
			i++
		}
	}
	return out
}

func containsFold(text, q string) bool { return len(findAllFold(text, q)) > 0 }

// opsFindField 仪器台风格查找框：放大镜图标 + 原生文本输入（中文占位）+ 有词时右侧 ✕ 清除（Esc 也可清空）。
// 输入即回写 *q（调用方据此重算命中）；返回输入框句柄（Submitted 判断 Enter）。
func opsFindField(c *ui.Context, o opsPalette, key, label, placeholder string, q *string, width float32) ui.Element {
	val := *q
	var in ui.Element
	row := ui.Row(c.Key(key)).Width(width).Height(28).Shrink(0).AlignItems(ui.Center).Gap(5).Padding(0, 6).
		Background(o.Field).Border(1, o.Line2).Radius(5)
	row.Children(func() {
		ui.Icon(c, iconSearch).FontSize(12).TextColor(o.Ink3).Shrink(0)
		in = ui.TextInput(c.Key(key+"-in"), &val).Label(label).Placeholder(placeholder).Grow(1).FontSize(11.5).Font(o.Mono).
			Padding(0, 2).Background(ui.Transparent).BorderWidth(0).FocusRing(false)
		// Esc 清空（输入框有焦点且已有内容时）
		if val != "" && in.Shortcut(0, ui.KeyEscape) {
			val = ""
		}
		if val != *q {
			*q = val
		}
		if val != "" {
			clr := ui.ButtonBase(c.Key(key+"-clr")).Label("清除查找").Size(16, 16).Radius(8).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
			if clr.Hovered() {
				clr.Background(o.Plate2)
			}
			clr.Children(func() {
				ui.Icon(c, iconX).FontSize(10).TextColor(o.Ink3)
			})
			if clr.Clicked() {
				*q = ""
				in.Focus() // 清空后光标留在输入框，直接键入新词
			}
		}
	})
	if row.FocusWithin() {
		row.BorderColor(o.Accent)
	}
	return in
}

// opsNavBtn 查找导航小按钮（‹ ›）：22×22 白底描边，悬停变浅底。
func opsNavBtn(c *ui.Context, o opsPalette, key, glyph, label string, enabled bool) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(label).Width(22).Height(22).Radius(4).AlignItems(ui.Center).Justify(ui.Center).
		Background(o.Card).Border(1, o.Line).Shrink(0)
	fg := o.Ink2
	if !enabled {
		fg = o.Ink3.Alpha(0.45)
		b.Background(o.Plate2)
	} else if b.Hovered() {
		b.Background(o.Plate2)
		b.BorderColor(o.Line2)
		fg = o.Ink
	}
	b.Children(func() {
		ui.Text(c, glyph).FontSize(12).Font(o.Mono).TextColor(fg).SingleLine()
	})
	return b
}

// ---------- 发送的数据：命中高亮渲染 ----------

// sendPayloadHitText 用 RichText 渲染带查找高亮的报文（整段按命中切分，跨行照常换行）：
// 其他命中 = 浅橙底橙字；当前命中 = 实心橙底白字。返回当前命中元素句柄（调用方据此 ScrollIntoView）。
func sendPayloadHitText(c *ui.Context, o opsPalette, line string, hits [][2]int, cur int) ui.Element {
	runes := []rune(line)
	var curEl ui.Element
	rt := ui.RichText(c.Key("send-payload-rich")).FontSize(12.5).Font(o.Mono).TextColor(o.Ink)
	rt.Children(func() {
		pos := 0
		for i, h := range hits {
			if h[0] < pos || h[1] > len(runes) {
				continue
			}
			if h[0] > pos {
				ui.Text(c, string(runes[pos:h[0]]))
			}
			seg := string(runes[h[0]:h[1]])
			if i == cur {
				el := ui.Text(c.Key(fmt.Sprintf("pay-hit-%d", i)), seg).FontWeight(700).
					Background(o.Accent).TextColor(ui.Hex("#FFFFFF"))
				curEl = el
			} else {
				ui.Text(c.Key(fmt.Sprintf("pay-hit-%d", i)), seg).Background(o.AccentSoft).TextColor(o.Accent)
			}
			pos = h[1]
		}
		if pos < len(runes) {
			ui.Text(c, string(runes[pos:]))
		}
	})
	return curEl
}

// sendJumpFindToSource 「发送的数据」命中后一键去改：在左侧「原始报文源」选中同一个词并聚焦输入框，
// 直接键入即可覆盖（原样字节模式下报文随之更新，查找命中自动重算）。
func (a *App) sendJumpFindToSource(st *sendUIState, fs *formState) {
	raw := fs.text["sample_raw"]
	if hits := findAllFold(raw, st.payFind); len(hits) > 0 {
		h := hits[0]
		st.srcTA.SetTextSelection(h[0], h[1])
		st.srcSel = h
	}
	st.srcTA.Focus()
}

// ---------- 微调：跨字段查找 ----------

// tuneHit 是「微调」里的一处命中：某字段（或字段标题）包含查找词。
type tuneHit struct {
	field      string // hostname | tag | facility | severity | pid3164 | templates
	start, end int    // 值内 rune 偏移（标题命中时无意义）
	selectable bool   // 文本 / 多行文本字段：可在输入框内选中命中词
	editable   bool   // 可把键盘焦点交给该字段（文本 / 多行 / 下拉）
}

// scanTuneHits 按面板字段顺序扫描全部微调字段：先看标题，再看值（文本字段逐次出现算多个命中；
// Facility / Severity 这类下拉按展示名或原值整体命中一次）。
func (a *App) scanTuneHits(st *sendUIState, fs *formState, flds map[string]tool.Field) []tuneHit {
	q := st.tuneFind
	if q == "" || fs == nil {
		return nil
	}
	defs := []struct {
		field, label string
		enum         bool
	}{
		{"hostname", "主机 HOSTNAME", false},
		{"tag", "应用 TAG / APP-NAME", false},
		{"facility", "Facility", true},
		{"severity", "默认级别", true},
		{"pid3164", "进程号 PID（3164）", false},
		{"templates", "消息内容", false},
	}
	var out []tuneHit
	for _, d := range defs {
		f, ok := flds[d.field]
		if !ok || f.Key == "" || !a.fieldVisible(fs, f) {
			continue
		}
		if containsFold(d.label, q) {
			out = append(out, tuneHit{field: d.field, editable: true})
		}
		val := fs.text[d.field]
		if d.enum {
			if containsFold(val, q) || containsFold(enumLabel(val), q) {
				out = append(out, tuneHit{field: d.field, editable: true})
			}
			continue
		}
		for _, h := range findAllFold(val, q) {
			out = append(out, tuneHit{field: d.field, start: h[0], end: h[1], selectable: true, editable: true})
		}
	}
	return out
}

// sendTuneFindRow 微调面板顶部的查找行：搜索框 + 命中计数 + ‹ › +「定位修改」。
// 返回本次（含本帧输入变化后）的命中列表，供下方字段高亮与选区应用。
func (a *App) sendTuneFindRow(c *ui.Context, o opsPalette, st *sendUIState, fs *formState, flds map[string]tool.Field) []tuneHit {
	var hits []tuneHit
	ui.Row(c.Key("tune-find-row")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		tf := st.tuneFind
		sf := opsFindField(c, o, "tune-find", "查找微调字段", "在微调字段 / 消息内容中查找…", &tf, 268)
		if tf != st.tuneFind {
			st.tuneFind = tf
			st.tuneFindIdx = 0
			st.tuneFindApply = tf != ""
			st.tuneFindFocus = false
		}
		hits = a.scanTuneHits(st, fs, flds)
		if len(hits) == 0 || st.tuneFindIdx < 0 || st.tuneFindIdx >= len(hits) {
			st.tuneFindIdx = 0
		}
		if st.tuneFind == "" {
			ui.Text(c, "命中字段会描边变橙；文本字段里直接选中命中词").FontSize(10.5).TextColor(o.Ink3).SingleLine()
			return
		}
		if len(hits) == 0 {
			ui.Text(c, "无匹配").FontSize(10.5).TextColor(o.Err).SingleLine()
			return
		}
		if sf.Submitted() {
			st.tuneFindIdx = (st.tuneFindIdx + 1) % len(hits)
			st.tuneFindApply = true
		}
		if opsNavBtn(c, o, "tune-find-prev", "‹", "上一处", true).Clicked() {
			st.tuneFindIdx = (st.tuneFindIdx - 1 + len(hits)) % len(hits)
			st.tuneFindApply = true
		}
		ui.Text(c, fmt.Sprintf("%d / %d", st.tuneFindIdx+1, len(hits))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).SingleLine()
		if opsNavBtn(c, o, "tune-find-next", "›", "下一处", true).Clicked() {
			st.tuneFindIdx = (st.tuneFindIdx + 1) % len(hits)
			st.tuneFindApply = true
		}
		if opsBtn(c, o, "tune-find-edit", "定位修改", opsBtnCard, true, false).Clicked() {
			st.tuneFindApply = true
			st.tuneFindFocus = true
		}
		ui.Box(c).Grow(1)
		ui.Text(c, "Enter 下一处 · 定位修改后直接键入覆盖选中词").FontSize(10.5).TextColor(o.Ink3).SingleLine()
	})
	return hits
}

// tuneFieldCol 微调面板的一个字段列：宽度规则同 opsFieldCol；命中查找时标题变橙、输入框描边变橙（只变色不改宽度 → 零位移）。
// 返回输入控件句柄（用于选区 / 聚焦）。
func (a *App) tuneFieldCol(c *ui.Context, o opsPalette, key string, fs *formState, f tool.Field, label string, width, minW, grow float32, hit bool) ui.Element {
	var in ui.Element
	if f.Key == "" {
		return in
	}
	col := ui.Column(c.Key(key)).Gap(3)
	if width > 0 {
		col.Width(width)
	} else {
		col.Grow(grow).MinWidth(minW)
	}
	col.Children(func() {
		lblCol := o.Ink3
		if hit {
			lblCol = o.Accent
		}
		ui.Text(c, label).FontSize(10.5).Font(o.Mono).TextColor(lblCol).SingleLine()
		in = a.opsFieldInput(c, o, key+"-in", fs, f, 30).Label(label)
		if hit {
			in.BorderColor(o.Accent)
		}
	})
	return in
}
