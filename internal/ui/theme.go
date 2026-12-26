package ui

import (
	"github.com/egoist/mygo/ui"
)

// appPalette 是一套主题的设计令牌（明/暗两套）。
type appPalette struct {
	Dark bool
	// 画布与表面
	Canvas         ui.Color
	Surface        ui.Color
	SurfaceAlt     ui.Color
	Inset          ui.Color // 卡片内嵌区域（路径条、日志预览、分段轨道）
	Input          ui.Color // 输入控件底色（写入 MyGo Theme.Surface）
	Control        ui.Color // 控件底色（次级按钮、胶囊、图标块）
	Border         ui.Color
	BorderStrong   ui.Color
	Divider        ui.Color // 更轻的分隔线
	ControlHover   ui.Color
	ControlPressed ui.Color
	Scrollbar      ui.Color
	Shadow         ui.Color
	// 文本
	Text          ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color
	TextFaint     ui.Color
	Inverse       ui.Color
	InverseText   ui.Color
	// 强调色
	Accent         ui.Color
	AccentHover    ui.Color
	AccentPressed  ui.Color
	AccentText     ui.Color
	AccentSoft     ui.Color
	AccentTextSoft ui.Color
	AccentBorder   ui.Color
	// 语义色
	Danger       ui.Color
	Warning      ui.Color
	Success      ui.Color
	Info         ui.Color
	DangerSoft   ui.Color
	DangerText   ui.Color
	SuccessSoft  ui.Color
	SuccessText  ui.Color
	WarningSoft  ui.Color
	WarningText  ui.Color
	NeutralSoft  ui.Color
	SurfaceHover ui.Color
}

// paletteFor 返回明/暗主题的调色板。
func paletteFor(dark bool) appPalette {
	if dark {
		return appPalette{
			Dark:           true,
			Canvas:         ui.Hex("#0b0e14"),
			Surface:        ui.Hex("#131822"),
			SurfaceAlt:     ui.Hex("#171e2a"),
			Inset:          ui.Hex("#0e131c"),
			Input:          ui.Hex("#1c2433"),
			Control:        ui.Hex("#1c2433"),
			Border:         ui.Hex("#232c3d"),
			BorderStrong:   ui.Hex("#364663"),
			Divider:        ui.Hex("#1b2331"),
			ControlHover:   ui.Hex("#253046"),
			ControlPressed: ui.Hex("#2d3a54"),
			Scrollbar:      ui.RGBA(255, 255, 255, 0.22),
			Shadow:         ui.RGBA(0, 0, 0, 0.35),
			Text:           ui.Hex("#eef2f8"),
			TextSecondary:  ui.Hex("#b3bfd1"),
			TextMuted:      ui.Hex("#78859b"),
			TextFaint:      ui.Hex("#5b6779"),
			Inverse:        ui.Hex("#263147"),
			InverseText:    ui.Hex("#f1f5fb"),
			Accent:         ui.Hex("#4c8dff"),
			AccentHover:    ui.Hex("#6aa0ff"),
			AccentPressed:  ui.Hex("#3a79ec"),
			AccentText:     ui.Hex("#ffffff"),
			AccentSoft:     ui.RGBA(76, 141, 255, 0.15),
			AccentTextSoft: ui.Hex("#93baff"),
			AccentBorder:   ui.RGBA(76, 141, 255, 0.38),
			Danger:         ui.Hex("#f87171"),
			Warning:        ui.Hex("#fbbf24"),
			Success:        ui.Hex("#34d399"),
			Info:           ui.Hex("#60a5fa"),
			DangerSoft:     ui.RGBA(248, 113, 113, 0.13),
			DangerText:     ui.Hex("#fb8f8f"),
			SuccessSoft:    ui.RGBA(52, 211, 153, 0.13),
			SuccessText:    ui.Hex("#4ade80"),
			WarningSoft:    ui.RGBA(251, 191, 36, 0.13),
			WarningText:    ui.Hex("#fcd34d"),
			NeutralSoft:    ui.RGBA(255, 255, 255, 0.06),
			SurfaceHover:   ui.Hex("#171e2a"),
		}
	}
	return appPalette{
		Dark:           false,
		Canvas:         ui.Hex("#f2f4f9"),
		Surface:        ui.Hex("#ffffff"),
		SurfaceAlt:     ui.Hex("#f7f9fc"),
		Inset:          ui.Hex("#f5f7fb"),
		Input:          ui.Hex("#ffffff"),
		Control:        ui.Hex("#f3f5fa"),
		Border:         ui.Hex("#d9e0ec"),
		BorderStrong:   ui.Hex("#b4c1d4"),
		Divider:        ui.Hex("#e8edf4"),
		ControlHover:   ui.Hex("#e9eef6"),
		ControlPressed: ui.Hex("#dce4f0"),
		Scrollbar:      ui.RGBA(15, 23, 42, 0.30),
		Shadow:         ui.RGBA(15, 23, 42, 0.08),
		Text:           ui.Hex("#0f172a"),
		TextSecondary:  ui.Hex("#3d4a61"),
		TextMuted:      ui.Hex("#64748b"),
		TextFaint:      ui.Hex("#8a97ad"),
		Inverse:        ui.Hex("#111827"),
		InverseText:    ui.Hex("#ffffff"),
		Accent:         ui.Hex("#3b6ef6"),
		AccentHover:    ui.Hex("#2f5fe3"),
		AccentPressed:  ui.Hex("#254fc7"),
		AccentText:     ui.Hex("#ffffff"),
		AccentSoft:     ui.RGBA(59, 110, 246, 0.10),
		AccentTextSoft: ui.Hex("#1f4fd0"),
		AccentBorder:   ui.RGBA(59, 110, 246, 0.36),
		Danger:         ui.Hex("#dc2626"),
		Warning:        ui.Hex("#d97706"),
		Success:        ui.Hex("#10b981"),
		Info:           ui.Hex("#2563eb"),
		DangerSoft:     ui.RGBA(220, 38, 38, 0.09),
		DangerText:     ui.Hex("#c81e1e"),
		SuccessSoft:    ui.RGBA(16, 185, 129, 0.12),
		SuccessText:    ui.Hex("#047857"),
		WarningSoft:    ui.RGBA(217, 119, 6, 0.12),
		WarningText:    ui.Hex("#b45309"),
		NeutralSoft:    ui.RGBA(15, 23, 42, 0.06),
		SurfaceHover:   ui.Hex("#f7f9fd"),
	}
}

// theme 每帧开始时把应用设计令牌写入 MyGo 主题（保留系统明暗），让默认控件同步换肤。
// 返回当前使用的调色板。
func (a *App) theme(c *ui.Context) (*ui.Theme, appPalette) {
	base := c.Theme()
	dark := base.Dark
	if a.themePref == "dark" {
		dark = true
	} else if a.themePref == "light" {
		dark = false
	}
	p := paletteFor(dark)
	th := *base
	th.Dark = dark
	th.Background = p.Canvas
	th.Surface = p.Input
	th.SurfaceHover = p.ControlHover
	th.SurfacePressed = p.ControlPressed
	th.Border = p.Border
	th.Text = p.Text
	th.TextMuted = p.TextMuted
	th.Accent = p.Accent
	th.AccentHover = p.AccentHover
	th.AccentPressed = p.AccentPressed
	th.AccentText = p.AccentText
	th.Danger = p.Danger
	th.Warning = p.Warning
	th.Success = p.Success
	th.Selection = p.Accent.Alpha(0.30)
	th.Focus = p.Accent.Alpha(0.55)
	th.Scrollbar = p.Scrollbar
	th.Inverse = p.Inverse
	th.InverseText = p.InverseText
	th.Radius = 8
	th.Spacing = 4
	c.SetTheme(&th)
	return &th, p
}

// ---------- 通用样式辅助 ----------

// card 卡片外观：表面色 + 1px 描边 + 10px 圆角 + 极轻阴影。
func (p appPalette) card(e ui.Element) ui.Element {
	return e.Background(p.Surface).Border(1, p.Border).Radius(10).Shadow(0, 1, 2, 0, p.Shadow)
}

// cardInteractive 可悬停的卡片。
func (p appPalette) cardInteractive(e ui.Element) ui.Element {
	e = p.card(e)
	if e.Hovered() {
		e.Background(p.SurfaceHover).BorderColor(p.BorderStrong)
	}
	return e
}

// inset 卡片内嵌区域（路径条、日志预览等）。
func (p appPalette) inset(e ui.Element) ui.Element {
	return e.Background(p.Inset).Border(1, p.Divider).Radius(8)
}

// ---------- 按钮 ----------

type btnKind int

const (
	btnPrimary btnKind = iota
	btnSecondary
	btnGhost
	btnDanger // 危险操作：红字、无边框，悬停出现柔和红底
)

type btnOpts struct {
	kind     btnKind
	icon     *ui.SVG
	tip      string
	disabled bool
	small    bool
}

// appBtn 统一按钮：主按钮（强调色填充）、次级按钮（控件底色 + 描边）、
// 幽灵按钮（无底色，仅悬停时出现底色）、危险按钮。
func appBtn(c *ui.Context, p appPalette, key any, label string, o btnOpts) ui.Element {
	bg, hoverBg, pressedBg, fg := p.Control, p.ControlHover, p.ControlPressed, p.Text
	borderC := p.Border
	hoverBorder := p.BorderStrong
	switch o.kind {
	case btnPrimary:
		bg, hoverBg, pressedBg, fg, borderC, hoverBorder = p.Accent, p.AccentHover, p.AccentPressed, p.AccentText, ui.Transparent, ui.Transparent
	case btnGhost:
		bg, hoverBg, pressedBg, fg, borderC, hoverBorder = ui.Transparent, p.ControlHover, p.ControlPressed, p.TextSecondary, ui.Transparent, ui.Transparent
	case btnDanger:
		bg, hoverBg, pressedBg, fg, borderC, hoverBorder = ui.Transparent, p.DangerSoft, p.DangerSoft, p.DangerText, ui.Transparent, ui.Transparent
	}
	vpad, hpad, fs := float32(6), float32(12), float32(13)
	if o.small {
		vpad, hpad, fs = 4, 9, 12.5
	}
	b := ui.ButtonBase(c.Key(key)).Padding(vpad, hpad).Radius(8).Gap(6).AlignItems(ui.Center).
		Background(bg).TextColor(fg).Border(1, borderC).FontSize(fs)
	if o.tip != "" {
		b.Tooltip(o.tip)
	}
	if o.disabled {
		// 禁用态不用整体透明度（浅色下白字会几乎消失），改用低对比中性色
		b.Disabled(true)
		switch o.kind {
		case btnPrimary:
			b.Background(p.Control).TextColor(p.TextMuted).BorderColor(p.Divider)
		case btnSecondary:
			b.Background(p.Inset).TextColor(p.TextMuted).BorderColor(p.Divider)
		default:
			b.Background(ui.Transparent).TextColor(p.TextMuted)
		}
	} else if b.Pressed() {
		b.Background(pressedBg)
	} else if b.Hovered() {
		b.Background(hoverBg)
		if hoverBorder.A > 0 {
			b.BorderColor(hoverBorder)
			if o.kind == btnGhost {
				b.TextColor(p.Text)
			}
		}
	}
	b.Children(func() {
		if o.icon != nil {
			ui.Icon(c, o.icon).FontSize(fs + 1)
		}
		if label != "" {
			ui.Text(c, label).FontSize(fs).SingleLine()
		}
	})
	return b
}

// ---------- 徽章 / 胶囊 ----------

// chip 柔和胶囊：可带状态圆点。
func chip(c *ui.Context, key any, text string, fg, bg ui.Color, dot bool) ui.Element {
	r := ui.Row(c.Key(key)).Padding(3, 9).Radius(999).Background(bg).Gap(5).AlignItems(ui.Center).Shrink(0)
	r.Children(func() {
		if dot {
			ui.Box(c).Size(6, 6).Radius(3).Background(fg)
		}
		ui.Text(c, text).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
	})
	return r
}

// ---------- 页面结构 ----------

// pageTitle 页面标题区：主标题 + 副标题说明。
func pageTitle(c *ui.Context, p appPalette, key, title, subtitle string) ui.Element {
	col := ui.Column(c.Key(key)).Gap(4)
	col.Children(func() {
		ui.Text(c.Key(key+"-t"), title).FontSize(20).Bold().TextColor(p.Text).SingleLine()
		if subtitle != "" {
			ui.Text(c.Key(key+"-s"), subtitle).FontSize(12.5).TextColor(p.TextMuted).SingleLine()
		}
	})
	return col
}

// sectionTitle 卡片内分节标题：可选图标 + 标题 + 副说明。
func sectionTitle(c *ui.Context, p appPalette, key, title, subtitle string, icon *ui.SVG) ui.Element {
	row := ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(10).FillWidth()
	row.Children(func() {
		if icon != nil {
			ib := ui.Box(c.Key(key+"-icon")).Size(28, 28).Radius(8).Background(p.Control).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
			ib.Children(func() { ui.Icon(c, icon).FontSize(15).TextColor(p.AccentTextSoft) })
		}
		col := ui.Column(c.Key(key + "-text")).Gap(2).Grow(1)
		col.Children(func() {
			ui.Text(c.Key(key+"-t"), title).FontSize(14.5).Bold().TextColor(p.Text).SingleLine()
			if subtitle != "" {
				ui.Text(c.Key(key+"-s"), subtitle).FontSize(12).TextColor(p.TextMuted).SingleLine()
			}
		})
	})
	return row
}

// fieldLabel 表单字段的标签（位于控件上方）。
func fieldLabel(c *ui.Context, p appPalette, key any, label string) ui.Element {
	return ui.Text(c.Key(key), label).FontSize(12).FontWeight(600).TextColor(p.TextSecondary).SingleLine()
}

// fieldHint 表单字段的辅助说明。
func fieldHint(c *ui.Context, p appPalette, key any, text string) ui.Element {
	return ui.Text(c.Key(key), text).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
}
