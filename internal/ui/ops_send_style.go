package ui

import (
	"github.com/egoist/mygo/ui"
)

// opsPalette 是 Syslog 发送「F · 精密仪器」页面的设计令牌（暖纸白 paper / 暗色机架 rack 两套），
// 与其它工具页的蓝色调 appPalette 相互独立：只在本页面构建期间生效。
type opsPalette struct {
	Dark bool

	BG     ui.Color // 画布
	Plate  ui.Color // 面板
	Plate2 ui.Color // 面板内次级底
	Card   ui.Color // 卡片 / 输入底
	Field  ui.Color // 输入框 / 报文视窗底色

	Line   ui.Color
	Line2  ui.Color
	Dashed ui.Color

	Ink  ui.Color // 主文字
	Ink2 ui.Color // 次文字
	Ink3 ui.Color // 辅助 / 标签

	Accent      ui.Color // 仪器橙
	AccentHover ui.Color
	AccentSoft  ui.Color

	Ok       ui.Color
	OkBright ui.Color
	OkSoft   ui.Color

	Warn     ui.Color
	WarnSoft ui.Color

	Err     ui.Color
	ErrSoft ui.Color

	CfgBG    ui.Color // 发送配置带（暖色）
	CfgLine  ui.Color
	HtplLine ui.Color

	Bezel    ui.Color // 黑底读数 / 格式徽标
	BezelInk ui.Color
	BezelDim ui.Color

	Mono string
}

// opsPaletteFor 返回暖纸白 / 暗色机架两套令牌。
func opsPaletteFor(dark bool) opsPalette {
	if dark {
		return opsPalette{
			Dark:        true,
			BG:          ui.Hex("#131518"),
			Plate:       ui.Hex("#1B1E23"),
			Plate2:      ui.Hex("#21242B"),
			Card:        ui.Hex("#22262D"),
			Field:       ui.Hex("#1D2027"),
			Line:        ui.Hex("#2D313A"),
			Line2:       ui.Hex("#3B404B"),
			Dashed:      ui.Hex("#2A2E35"),
			Ink:         ui.Hex("#ECEBE6"),
			Ink2:        ui.Hex("#B2B7C0"),
			Ink3:        ui.Hex("#7E8592"),
			Accent:      ui.Hex("#FF4D00"),
			AccentHover: ui.Hex("#FF6A33"),
			AccentSoft:  ui.Hex("#34251E"),
			Ok:          ui.Hex("#3DD68C"),
			OkBright:    ui.Hex("#2FD27D"),
			OkSoft:      ui.Hex("#1A2E25"),
			Warn:        ui.Hex("#E0A030"),
			WarnSoft:    ui.Hex("#332B1A"),
			Err:         ui.Hex("#F0655A"),
			ErrSoft:     ui.Hex("#362220"),
			CfgBG:       ui.Hex("#221F1E"),
			CfgLine:     ui.Hex("#4A352A"),
			HtplLine:    ui.Hex("#4A352A"),
			Bezel:       ui.Hex("#0F1114"),
			BezelInk:    ui.Hex("#F2F1EC"),
			BezelDim:    ui.Hex("#7F8691"),
			Mono:        "monospace",
		}
	}
	return opsPalette{
		Dark:        false,
		BG:          ui.Hex("#E8E7E1"),
		Plate:       ui.Hex("#F8F7F3"),
		Plate2:      ui.Hex("#F0EFE9"),
		Card:        ui.Hex("#FFFFFF"),
		Field:       ui.Hex("#FFFFFF"),
		Line:        ui.Hex("#D6D4CB"),
		Line2:       ui.Hex("#C2C0B7"),
		Dashed:      ui.Hex("#E3E1D8"),
		Ink:         ui.Hex("#1B1D20"),
		Ink2:        ui.Hex("#4D5158"),
		Ink3:        ui.Hex("#7C8088"),
		Accent:      ui.Hex("#FF4D00"),
		AccentHover: ui.Hex("#E64400"),
		AccentSoft:  ui.Hex("#FFF0E8"),
		Ok:          ui.Hex("#18794E"),
		OkBright:    ui.Hex("#2FD27D"),
		OkSoft:      ui.Hex("#E6F5EC"),
		Warn:        ui.Hex("#B36800"),
		WarnSoft:    ui.Hex("#FFF5E0"),
		Err:         ui.Hex("#D13B2B"),
		ErrSoft:     ui.Hex("#FCECE9"),
		CfgBG:       ui.Hex("#FBF5F0"),
		CfgLine:     ui.Hex("#E9CDBD"),
		HtplLine:    ui.Hex("#E9CDBD"),
		Bezel:       ui.Hex("#191B1F"),
		BezelInk:    ui.Hex("#F2F1EC"),
		BezelDim:    ui.Hex("#8C919B"),
		Mono:        "monospace",
	}
}

// toApp 把仪器台令牌映射回通用 appPalette，供「配置档列表」等复用通用渲染函数时保持同一套暖色 / 橙强调色。
func (o opsPalette) toApp() appPalette {
	return appPalette{
		Dark:           o.Dark,
		Canvas:         o.BG,
		Surface:        o.Plate,
		SurfaceAlt:     o.Plate2,
		Inset:          o.Plate2,
		Input:          o.Card,
		Control:        o.Card,
		Border:         o.Line,
		BorderStrong:   o.Line2,
		Divider:        o.Dashed,
		ControlHover:   o.Plate2,
		ControlPressed: o.Plate2,
		Scrollbar:      o.Ink3.Alpha(0.35),
		Shadow:         ui.RGBA(0, 0, 0, 0.08),
		Text:           o.Ink,
		TextSecondary:  o.Ink2,
		TextMuted:      o.Ink3,
		TextFaint:      o.Ink3.Alpha(0.75),
		Inverse:        o.Bezel,
		InverseText:    o.BezelInk,
		Accent:         o.Accent,
		AccentHover:    o.AccentHover,
		AccentPressed:  o.AccentHover,
		AccentText:     ui.Hex("#FFFFFF"),
		AccentSoft:     o.AccentSoft,
		AccentTextSoft: o.Accent,
		AccentBorder:   o.Accent.Alpha(0.36),
		Danger:         o.Err,
		Warning:        o.Warn,
		Success:        o.Ok,
		Info:           o.Accent,
		DangerSoft:     o.ErrSoft,
		DangerText:     o.Err,
		SuccessSoft:    o.OkSoft,
		SuccessText:    o.Ok,
		WarningSoft:    o.WarnSoft,
		WarningText:    o.Warn,
		NeutralSoft:    o.Plate2,
		SurfaceHover:   o.Plate2,
	}
}

// sendApplyTheme 让页面构建期间 MyGo 原生控件（下拉、滚动条、输入聚焦环等）也跟随仪器台令牌。
func sendApplyTheme(c *ui.Context, o opsPalette) {
	base := c.Theme()
	th := *base
	th.Dark = o.Dark
	th.Background = o.BG
	th.Surface = o.Card
	th.SurfaceHover = o.Plate2
	th.SurfacePressed = o.Plate2
	th.Border = o.Line
	th.Text = o.Ink
	th.TextMuted = o.Ink3
	th.Accent = o.Accent
	th.AccentHover = o.AccentHover
	th.AccentPressed = o.AccentHover
	th.AccentText = ui.Hex("#FFFFFF")
	th.Danger = o.Err
	th.Warning = o.Warn
	th.Success = o.Ok
	th.Selection = o.Accent.Alpha(0.25)
	th.Focus = o.Accent.Alpha(0.55)
	th.Scrollbar = o.Ink3.Alpha(0.40)
	th.Radius = 5
	c.SetTheme(&th)
}

// ---------- 按钮 ----------

type opsBtnKind int

const (
	opsBtnGhost   opsBtnKind = iota // 无底色幽灵按钮
	opsBtnCard                      // 白底描边按钮
	opsBtnPrimary                   // 仪器橙填充（开始发送）
	opsBtnDanger                    // 危险文字按钮（红字）
	opsBtnDirty                     // 待保存高亮（配置有未保存修改）：橙色描边 + 浅橙底 + 橙字 + 圆点
	opsBtnOk                        // 成功确认态（浅绿底 + 绿字 + 绿描边）：如「已填充 ✓」短暂确认
	opsBtnErr                       // 失败高亮（浅红底 + 红字 + 红描边）：点击 / 动作失败时按钮短暂变红
)

// opsBtn 仪器台统一按钮（自带 Text 子节点）。
func opsBtn(c *ui.Context, o opsPalette, key any, label string, k opsBtnKind, small, disabled bool) ui.Element {
	var bg, hbg, pbg, fg, bc, hbc ui.Color
	switch k {
	case opsBtnPrimary:
		bg, hbg, pbg, fg, bc, hbc = o.Accent, o.AccentHover, o.AccentHover, ui.Hex("#FFFFFF"), o.Accent, o.AccentHover
	case opsBtnCard:
		bg, hbg, pbg, fg, bc, hbc = o.Card, o.Plate2, o.Plate2, o.Ink, o.Line2, o.Ink3
	case opsBtnDanger:
		bg, hbg, pbg, fg, bc, hbc = ui.Transparent, o.ErrSoft, o.ErrSoft, o.Err, ui.Transparent, ui.Transparent
	case opsBtnDirty:
		bg, hbg, pbg, fg, bc, hbc = o.AccentSoft, o.AccentSoft, o.AccentSoft, o.Accent, o.Accent, o.AccentHover
	case opsBtnOk:
		bg, hbg, pbg, fg, bc, hbc = o.OkSoft, o.OkSoft, o.OkSoft, o.Ok, o.Ok.Alpha(0.55), o.Ok.Alpha(0.55)
	case opsBtnErr:
		bg, hbg, pbg, fg, bc, hbc = o.ErrSoft, o.ErrSoft, o.ErrSoft, o.Err, o.Err.Alpha(0.55), o.Err.Alpha(0.55)
	default:
		bg, hbg, pbg, fg, bc, hbc = ui.Transparent, o.Plate2, o.Plate2, o.Ink2, ui.Transparent, ui.Transparent
	}
	vpad, hpad, fs := float32(5), float32(10), float32(11.5)
	if small {
		vpad, hpad, fs = 3.5, 8, 11
	}
	if k == opsBtnPrimary && !small {
		vpad, hpad, fs = 7, 16, 12.5
	}
	b := ui.ButtonBase(c.Key(key)).Padding(vpad, hpad).Radius(5).AlignItems(ui.Center).Justify(ui.Center).Gap(5).
		Background(bg).TextColor(fg).Border(1, bc).FontSize(fs).Shrink(0)
	if disabled {
		b.Disabled(true)
		switch k {
		case opsBtnPrimary:
			b.Background(o.Plate2).TextColor(o.Ink3).BorderColor(o.Line)
		case opsBtnCard:
			b.Background(o.Plate2).TextColor(o.Ink3).BorderColor(o.Line)
		default:
			b.TextColor(o.Ink3)
		}
	} else if b.Pressed() {
		b.Background(pbg)
	} else if b.Hovered() {
		b.Background(hbg)
		if hbc.A > 0 {
			b.BorderColor(hbc)
			if k == opsBtnGhost {
				b.TextColor(o.Ink)
			}
		}
	}
	b.Children(func() {
		if k == opsBtnDirty && !disabled {
			ui.Text(c, "●").FontSize(7).TextColor(o.Accent).SingleLine()
		}
		ui.Text(c, label).FontSize(fs).FontWeight(600).SingleLine()
	})
	return b
}

// sendFlashKind 按按钮的完成高亮态调整仪器台按钮样式（成功绿 / 失败红）；无高亮时原样返回 kind。
func (a *App) sendFlashKind(key string, kind opsBtnKind) opsBtnKind {
	ok, active := a.btnFlashing(key)
	if !active {
		return kind
	}
	if ok {
		return opsBtnOk
	}
	return opsBtnErr
}

// opsPill 小徽标（等宽字体、单行）。
func opsPill(c *ui.Context, o opsPalette, key any, text string, fg, bg ui.Color) ui.Element {
	b := ui.Box(c.Key(key)).Padding(1.5, 6).Radius(3).Background(bg).Shrink(0)
	b.Children(func() {
		ui.Text(c, text).FontSize(10).FontWeight(700).Font(o.Mono).TextColor(fg).SingleLine()
	})
	return b
}

// ---------- 左侧仪器导轨（全局菜单栏） ----------

// railColors 是左侧菜单栏的「深色嵌板」令牌：无论页面是暖纸白还是暗色机架，导轨都是深色面板 +
// 暖白字 + 仪器橙指示条（与顶栏黑底格式徽标同一套材质）。
type railColors struct {
	BG       ui.Color
	Line     ui.Color
	Line2    ui.Color
	Ink      ui.Color // 主文字
	Ink2     ui.Color // 菜单项默认文字
	Ink3     ui.Color // 分组码 / 辅助
	ActiveBG ui.Color // 当前项底
	HoverBG  ui.Color // 悬停底
	ChipBG   ui.Color // 两位代码片底
	Accent   ui.Color // 仪器橙
	TabOn    ui.Color // 激活标签页底（纸面，与下方内容区连通）
	TabOnInk ui.Color // 激活标签页文字
}

// railColorsFor 按明暗返回导轨配色。
func railColorsFor(dark bool) railColors {
	if dark {
		return railColors{
			BG:       ui.Hex("#0F1114"),
			Line:     ui.Hex("#252932"),
			Line2:    ui.Hex("#343946"),
			Ink:      ui.Hex("#F2F1EC"),
			Ink2:     ui.Hex("#AEB3BD"),
			Ink3:     ui.Hex("#6F7683"),
			ActiveBG: ui.Hex("#1E222A"),
			HoverBG:  ui.Hex("#171A20"),
			ChipBG:   ui.Hex("#15181D"),
			Accent:   ui.Hex("#FF4D00"),
			TabOn:    ui.Hex("#262B35"),
			TabOnInk: ui.Hex("#F4F3EE"),
		}
	}
	return railColors{
		BG:       ui.Hex("#1A1C20"),
		Line:     ui.Hex("#2C2F37"),
		Line2:    ui.Hex("#3D414B"),
		Ink:      ui.Hex("#F2F1EC"),
		Ink2:     ui.Hex("#B4B8C1"),
		Ink3:     ui.Hex("#767C87"),
		ActiveBG: ui.Hex("#25282F"),
		HoverBG:  ui.Hex("#21242A"),
		ChipBG:   ui.Hex("#14161A"),
		Accent:   ui.Hex("#FF4D00"),
		TabOn:    ui.Hex("#F4F3EE"),
		TabOnInk: ui.Hex("#1B1D20"),
	}
}

// railCode 把工具的 Descriptor.Icon 逻辑名映射为导轨上的两位等宽代码（TX = 发送，与设计图一致）。
func railCode(icon string) string {
	switch icon {
	case "mib":
		return "MB"
	case "syslog":
		return "SL"
	case "send":
		return "TX"
	case "ipmi":
		return "IP"
	case "snmp":
		return "SN"
	case "ping":
		return "PG"
	default:
		return "PL"
	}
}

// railGroupCode 分组码（等宽大写，代替旧版的小图标）。
func railGroupCode(group string) string {
	switch group {
	case "parse":
		return "PARSE"
	case "mock":
		return "MOCK"
	case "plugins":
		return "PLUG"
	default:
		return "TOOL"
	}
}
