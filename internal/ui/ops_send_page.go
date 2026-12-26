package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/tool"

	syssend "it-ops-tookits/internal/builtin/syslog"
	syseng "it-ops-tookits/internal/syslog"
)

// sendToolID 是内置工具「Syslog 发送」的 ID（与 internal/builtin/syslog.SendToolID 一致）。
const sendToolID = "syslog-send"

const (
	sendHtpl5424 = "<{pri}>1 {ts} {hostname} {app} {procid} {msgid} {sd} {body}"
	sendHtpl3164 = "<{pri}> {ts3164} {hostname} {app}[{pid}]: {body}"
)

// sendHtplToks 是自定义整行模板可用的占位符（与 internal/syslog encoderTemplate 白名单一致）。
var sendHtplToks = []string{"{pri}", "{ver}", "{ts}", "{ts3164}", "{hostname}", "{app}", "{procid}", "{pid}", "{msgid}", "{sd}", "{body}"}

// sendInstrumentPage 是「Syslog 发送 · F 精密仪器」整页：顶栏 + 双栏工作台（01 原始报文源 / 02 数据与发送）；发送记录在底部动作条「开始发送」旁以弹层打开。
// 数据仍读写 toolhost 的表单状态 fs（全部字段一个不少），动作仍走同一套 tool.Action，保证行为与旧版一致。
func (a *App) sendInstrumentPage(c *ui.Context, t tool.Tool, p appPalette) {
	o := opsPaletteFor(p.Dark)
	sendApplyTheme(c, o)

	d := t.Descriptor()
	ts := a.stateFor(t)
	st := a.sendState(ts)

	// 刷新页面 → 视图索引（插件 / 描述符可能变化）
	ts.pages = map[string][]tool.ViewSpec{}
	for _, pg := range d.Pages {
		ts.pages[pg.ID] = pg.Views
	}
	page := ts.pageFor(d)
	fs := ts.forms["send-form"]

	if fs != nil {
		// 发送语义写进表单参数：动作（开始发送 / 预览 / 自检 / 保存）拿到的 fs.params() 自带 send_mode。
		fs.text["send_mode"] = st.mode
		// 粘贴即解析：样本原文一变就纯本地解析（毫秒级、不触网），省掉一次点击。
		if st.autoParse && fs.text["sample_raw"] != st.parsedSig {
			st.parseNow(fs.text["sample_raw"])
		}
		st.refreshPayloads(fs)
		// 配置变更追踪：与「上次载入 / 保存 / 新建」的基线比对 → 有修改则高亮「保存配置档」。
		st.sendSyncDirty(fs)
	}
	a.sendRefreshProfiles(t, st, page)

	ui.Column(c.Key("send-page")).Grow(1).FillHeight().Background(o.BG).Children(func() {
		a.sendTopbar(c, o, t, ts, st, fs)

		// MinHeight(0)：允许工作区收缩到可用高度，底部动作条永远完整可见（不被窗口底边裁掉）。
		ui.Column(c.Key("send-workarea")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Padding(12, 14).Children(func() {
			switch {
			case ts.mode == "detail" && fs != nil:
				a.sendConsole(c, o, t, ts, st, fs)
			default:
				if pv := findProfilesView(page.Views); pv != nil {
					a.renderProfiles(c, t, ts, pv, o.toApp())
				}
			}
		})
	})

	// 字段内联按钮（解析并填充 / 预览报文）在本帧末尾统一启动，保证所有输入框已把新值写回 fs。
	if fs != nil && st.pendingAction != "" {
		actID := st.pendingAction
		st.pendingAction = ""
		if act := findAction(t.Actions(), actID); act != nil && ts.running[actID] == nil {
			a.startAction(ts, t, act, fs.params())
		}
	}

	// 弹层：完整配置 / 脚本参数（Overlay，最后绘制在页面之上）
	a.sendModals(c, o, t, ts, st, fs)
}

// sendFormSpec 取出 syslog-send 控制台页的表单规格（字段元数据的唯一来源）。
func sendFormSpec(t tool.Tool) *tool.FormSpec {
	for _, pg := range t.Descriptor().Pages {
		for i := range pg.Views {
			if pg.Views[i].Kind == tool.ViewForm && pg.Views[i].Form != nil {
				return pg.Views[i].Form
			}
		}
	}
	return nil
}

func sendFieldMap(form *tool.FormSpec) map[string]tool.Field {
	m := make(map[string]tool.Field, len(form.Fields))
	for _, f := range form.Fields {
		m[f.Key] = f
	}
	return m
}

// sendRefreshProfiles 刷新顶栏「快速载入配置档」用的条目缓存（随 dataVersion 失效）。
func (a *App) sendRefreshProfiles(t tool.Tool, st *sendUIState, page tool.Page) {
	pv := findProfilesView(page.Views)
	if pv == nil || pv.Profiles == nil {
		return
	}
	if !st.profLoaded || st.profVersion != a.dataVersion {
		if entries, err := pv.Profiles.Source(""); err == nil {
			st.profEntries = entries
		}
		st.profLoaded = true
		st.profVersion = a.dataVersion
	}
}

// sendLoadProfile 从顶栏下拉载入一个配置档到表单（LoadEntry → 回填）。
func (a *App) sendLoadProfile(t tool.Tool, ts *toolState, st *sendUIState, fs *formState, name string) {
	loader, ok := t.(tool.ProfileLoader)
	if !ok {
		return
	}
	params, err := loader.LoadEntry(name)
	if err != nil {
		// 不弹浮层提示：错误写在底部动作条的副标题位（既有文本槽），到期自动恢复。
		st.footNote = "载入配置档失败: " + err.Error()
		st.footNoteAt = time.Now()
		a.post(func() {})
		a.later(sendFootNoteDur, func() {
			if time.Since(st.footNoteAt) >= sendFootNoteDur {
				st.footNote = ""
			}
		})
		return
	}
	a.applyParamsToForms(ts, t, params)
	if v, ok := params["send_mode"].(string); ok && (v == sendModeRaw || v == sendModeRegen) {
		st.mode = v
	} else {
		st.mode = sendModeRegen
	}
	if fs != nil {
		fs.text["send_mode"] = st.mode
		st.sendMarkClean(fs, name) // 载入即基线：未修改前不亮「保存配置档」
	}
	st.payloadSig = ""
	st.parsedSig = "\x00force"
	ts.mode = "detail"
	ts.detailID = name
	a.recordRecent(sendToolID, name, name, "")
}

// ---------- 顶栏 ----------

func (a *App) sendTopbar(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	ui.Row(c.Key("send-top")).FillWidth().Height(46).Shrink(0).Background(o.Plate).
		BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Padding(0, 14).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, "Syslog 发送").FontSize(14).Bold().TextColor(o.Ink).SingleLine()
		ui.Text(c, "FIELD REPLAY · RFC 3164 / 5424").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()

		// 发送台 / 配置档
		ui.Row(c.Key("send-seg")).Background(o.Plate2).Border(1, o.Line).Radius(6).Padding(2).Gap(2).AlignItems(ui.Center).Children(func() {
			a.sendSegTab(c, o, "send-tab-console", "发送台", ts.mode != "list", func() { ts.mode = "detail" })
			a.sendSegTab(c, o, "send-tab-list", fmt.Sprintf("配置档 %d", len(st.profEntries)), ts.mode == "list", func() { ts.mode = "list" })
		})

		// 快速载入配置档
		if len(st.profEntries) > 0 {
			opts := make([]string, 0, len(st.profEntries)+1)
			opts = append(opts, "载入配置档…")
			for _, e := range st.profEntries {
				opts = append(opts, e.Title)
			}
			cur := st.profileSel
			if cur == "" {
				cur = opts[0]
			}
			ui.Box(c.Key("send-prof-sel")).Width(176).Children(func() {
				ui.Select(c.Key("send-prof-select"), &cur, opts).FillWidth().FontSize(11.5)
			})
			if cur != st.profileSel {
				if cur != opts[0] {
					a.sendLoadProfile(t, ts, st, fs, cur)
				}
				st.profileSel = ""
			}
		}

		ui.Box(c).Grow(1)

		if opsBtn(c, o, "send-top-fullcfg", "完整配置", opsBtnGhost, false, false).Clicked() {
			st.modal = "fullcfg"
		}
		if opsBtn(c, o, "send-top-script", "脚本参数", opsBtnGhost, false, false).Clicked() {
			st.scriptText = ""
			st.scriptErr = ""
			st.modal = "script"
		}
	})
}

func (a *App) sendSegTab(c *ui.Context, o opsPalette, key, label string, active bool, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Padding(4, 11).Radius(4).AlignItems(ui.Center)
	if active {
		b.Background(o.Card).TextColor(o.Ink).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
	} else {
		b.TextColor(o.Ink2)
		if b.Hovered() {
			b.TextColor(o.Ink)
		}
	}
	w := 500
	if active {
		w = 600
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(w).SingleLine()
	})
	if b.Clicked() {
		onClick()
	}
}

// ---------- 双栏工作台 ----------

func (a *App) sendConsole(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	form := sendFormSpec(t)
	if form == nil {
		return
	}
	flds := sendFieldMap(form)
	ui.Row(c.Key("send-bench")).Grow(1).FillWidth().Gap(12).Children(func() {
		a.sendSourcePlate(c, o, st, fs, flds)
		a.sendDispatchPlate(c, o, t, ts, st, fs, form, flds)
	})
}

// sendSourcePlate 左栏「01 原始报文源」：样本原文（粘贴即解析）+ 解析状态 + 动作 + 字段与 KV 提取。
func (a *App) sendSourcePlate(c *ui.Context, o opsPalette, st *sendUIState, fs *formState, flds map[string]tool.Field) {
	ui.Column(c.Key("send-src")).Width(340).FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		ui.Row(c.Key("send-src-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "01").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "原始报文源").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "INGRESS").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			a.sendCheckToggle(c, o, "send-autoparse", "粘贴即解析", st.autoParse, func(v bool) {
				st.autoParse = v
				if v {
					st.parseNow(fs.text["sample_raw"])
				}
			})
		})

		ui.Column(c.Key("send-src-bd")).Grow(1).FillWidth().Padding(12).Gap(10).Children(func() {
			// 样本原文输入（固定小高度，把纵向空间让给下方「字段与 KV 提取」）
			ui.Box(c.Key("send-raw-wrap")).Height(150).FillWidth().Shrink(0).Children(func() {
				val := fs.text["sample_raw"]
				f := flds["sample_raw"]
				ta := ui.TextArea(c.Key("ctl-sample_raw"), &val).Label("原始报文源").FillWidth().FillHeight().
					Placeholder(f.Placeholder).FontSize(12).Font(o.Mono).Padding(10, 12).Radius(5).
					Background(o.Field).Border(1, o.Line2)
				st.srcTA = ta // 供「发送的数据」查找的「修改原文」定位 / 选中（SetTextSelection + Focus）
				if val != fs.text["sample_raw"] {
					fs.text["sample_raw"] = val
				}
			})

			a.sendParseStatus(c, o, st, fs)

			ui.Row(c.Key("send-src-acts")).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
				if opsBtn(c, o, "send-reparse", "重新解析", a.sendFlashKind("send|send-reparse", opsBtnCard), true, false).Clicked() {
					st.parseNow(fs.text["sample_raw"])
					a.flashBtn("send|send-reparse", true)
				}
				if opsBtn(c, o, "send-fill-demo", "填入示例", opsBtnGhost, true, false).Clicked() {
					fs.text["sample_raw"] = sendDemoSample
					st.parseNow(sendDemoSample)
				}
				ui.Box(c).Grow(1)
				// 「解析并填充」：成功后按钮短暂变为「已填充 ✓」并在状态条变绿确认（就地反馈，不弹全局 toast）。
				now := time.Now()
				fillLabel, fillKind := "解析并填充", opsBtnCard
				if st.fillConfirming(now) {
					fillLabel, fillKind = "已填充 ✓", opsBtnOk
				}
				if opsBtn(c, o, "send-import", fillLabel, fillKind, true, false).Clicked() {
					if strings.TrimSpace(fs.text["sample_raw"]) == "" {
						// 没粘贴原文就不启动动作（否则会弹全局失败提示）：在状态条就地告诉你该做什么。
						st.fillHint = "请先粘贴一条现场报文，或点「填入示例」"
						st.fillHintAt = now
						stamp := st.fillHintAt
						a.later(sendFillHintDur, func() {
							if st.fillHintAt.Equal(stamp) {
								st.clearFillHint()
							}
						})
					} else {
						st.pendingAction = "import_sample"
					}
				}
			})

			a.sendKVBox(c, o, st, fs)
		})
	})
}

// sendCheckToggle 仪器台风格的小勾选按钮（替代系统 Checkbox，保持暖色风格）。
func (a *App) sendCheckToggle(c *ui.Context, o opsPalette, key, label string, on bool, onSet func(bool)) {
	b := ui.ButtonBase(c.Key(key)).Padding(2, 4).Radius(4).Gap(5).AlignItems(ui.Center).Background(ui.Transparent).Shrink(0)
	if b.Hovered() {
		b.Background(o.Plate2)
	}
	b.Children(func() {
		box := ui.Box(c.Key(key+"-box")).Size(13, 13).Radius(3).Border(1.5, o.Line2).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
		if on {
			box.Background(o.Accent).BorderColor(o.Accent)
		}
		box.Children(func() {
			if on {
				ui.Icon(c, iconCheck).FontSize(9).TextColor(ui.Hex("#FFFFFF"))
			}
		})
		ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(o.Ink2).SingleLine()
	})
	if b.Clicked() {
		onSet(!on)
	}
}

// sendParseStatus 解析状态条：LED + 一句话结果 + 耗时。
// 点击「解析并填充」后的反馈也在这里就地呈现（短暂换色换字，不加任何新块）：
// 成功 → 绿色确认「已填充到表单配置 · 未发包」；未粘贴原文 → 琥珀色提示该做什么。
func (a *App) sendParseStatus(c *ui.Context, o opsPalette, st *sendUIState, fs *formState) {
	raw := fs.text["sample_raw"]
	now := time.Now()
	led := o.Ink3
	text := "等待粘贴样本报文"
	right := ""
	bg, lineCol, rightCol := o.Plate2, o.Line, o.Ink3

	switch hint, hinting := st.fillHinting(now); {
	case hinting:
		led, text = o.Warn, hint
		bg, lineCol = o.WarnSoft, o.Warn.Alpha(0.5)
	case st.fillConfirming(now):
		led = o.OkBright
		text = "已填充到表单配置 · 未发包"
		right, rightCol = "已填充 ✓", o.Ok
		bg, lineCol = o.OkSoft, o.Ok.Alpha(0.5)
	case strings.TrimSpace(raw) == "":
		// 等待输入
	case st.parsedSig == raw:
		led = o.OkBright
		ps := st.parsed
		if ps.Format == "" {
			text = "本地解析完成 · 未发包"
		} else {
			text = fmt.Sprintf("本地解析完成 · %s · %s / %s · 未发包", strings.ToUpper(ps.Format), syseng.FacilityName(ps.Facility), syseng.SeverityName(ps.Severity))
		}
		right = fmt.Sprintf("%.2f ms", st.parseMs)
	default:
		led = o.Accent
		text = "原文已变化 · 点「重新解析」刷新读数"
	}
	ui.Row(c.Key("send-parse-status")).FillWidth().Height(29).Shrink(0).Background(bg).Border(1, lineCol).Radius(4).
		Padding(0, 9).AlignItems(ui.Center).Gap(7).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(led).Shrink(0)
		ui.Text(c, text).FontSize(11).TextColor(o.Ink2).SingleLine().Grow(1)
		if right != "" {
			ui.Text(c, right).FontSize(10.5).Font(o.Mono).TextColor(rightCol).SingleLine()
		}
	})
}

// sendKVBox 字段与 KV 提取：头字段 + 排序后的 KV（最多预览前 20 项，其余折叠不渲染，保证大报文不卡）。
func (a *App) sendKVBox(c *ui.Context, o opsPalette, st *sendUIState, fs *formState) {
	type kvRow struct{ k, v string }
	var rows []kvRow
	parsed := strings.TrimSpace(fs.text["sample_raw"]) != "" && st.parsedSig == fs.text["sample_raw"]
	totalKV := 0
	if parsed {
		ps := st.parsed
		if ps.Format == "rfc5424" || ps.Format == "rfc3164" {
			pri := ps.Facility*8 + ps.Severity
			rows = append(rows, kvRow{"PRI", fmt.Sprintf("%d (%d×8+%d)", pri, ps.Facility, ps.Severity)})
			if ps.Timestamp != "" {
				rows = append(rows, kvRow{"TIME", ps.Timestamp})
			}
			if ps.Hostname != "" {
				rows = append(rows, kvRow{"HOST", ps.Hostname})
			}
			if ps.App != "" {
				rows = append(rows, kvRow{"APP/TAG", ps.App})
			}
			if ps.ProcID != "" && ps.ProcID != "-" {
				rows = append(rows, kvRow{"PROCID", ps.ProcID})
			}
			if ps.MsgID != "" && ps.MsgID != "-" {
				rows = append(rows, kvRow{"MSGID", ps.MsgID})
			}
			if ps.SD != "" && ps.SD != "-" {
				rows = append(rows, kvRow{"SD", ps.SD})
			}
			if ps.PID != "" {
				rows = append(rows, kvRow{"PID", ps.PID})
			}
		}
		totalKV = len(ps.KV)
		keys := sortedKVKeys(ps.KV)
		for i, k := range keys {
			if i >= 20 {
				break
			}
			v := ps.KV[k]
			if len(v) > 120 {
				v = v[:120] + "…"
			}
			rows = append(rows, kvRow{k, v})
		}
	}

	ui.Column(c.Key("send-kv")).FillWidth().Grow(1).MinHeight(120).Gap(4).Children(func() {
		ui.Row(c.Key("send-kv-hd")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "字段与 KV 提取").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, "最多预览前 20 项").FontSize(10).TextColor(o.Ink3).SingleLine()
		})
		if len(rows) == 0 {
			ui.Text(c, "粘贴原文后，解析出的头字段与 KV 会显示在这里。").FontSize(11).TextColor(o.Ink3).Padding(2, 0)
			return
		}
		ui.Scroll(c.Key("send-kv-scroll")).Grow(1).FillWidth().Children(func() {
			for _, r := range rows {
				r := r
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(3.5, 0).
					BorderWidth(0, 0, 1, 0).BorderColor(o.Dashed).Children(func() {
					ui.Text(c, r.k).Width(84).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					ui.Text(c, r.v).Grow(1).FontSize(11).Font(o.Mono).FontWeight(600).TextColor(o.Ink).SingleLine()
				})
			}
			if totalKV > 20 {
				ui.Text(c, fmt.Sprintf("… 共约 %d 个字段，其余已折叠不渲染", totalKV)).FontSize(10.5).TextColor(o.Ink3).Padding(4, 0)
			}
		})
	})
}

// ---------- 右栏「02 数据与发送」 ----------

func (a *App) sendDispatchPlate(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState, form *tool.FormSpec, flds map[string]tool.Field) {
	ui.Column(c.Key("send-disp")).Grow(1).FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 面板头
		ui.Row(c.Key("send-disp-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "02").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "数据与发送").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "FORMAT · PAYLOAD · DISPATCH").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			if ts.running["start"] != nil {
				ui.Text(c, "● 发送中").FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(o.Accent).SingleLine()
			} else {
				ui.Text(c, "STANDBY").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			}
		})

		// 主体
		ui.Column(c.Key("send-disp-bd")).Grow(1).FillWidth().Padding(12).Gap(8).Children(func() {
			a.sendConfigStrip(c, o, st, fs, flds)
			a.sendHtplEditor(c, o, st, fs, flds)
			a.sendPayloadArea(c, o, st, fs)
			a.sendTune(c, o, st, fs, flds)
		})

		// 底部动作条（固定）
		a.sendFooter(c, o, t, ts, st, fs, form)
	})
}

// sendConfigStrip 「发送配置」带：目标 / 端口 / 协议 / 格式 / 名称 + 语义拨杆 + 停止与速率。
func (a *App) sendConfigStrip(c *ui.Context, o opsPalette, st *sendUIState, fs *formState, flds map[string]tool.Field) {
	ui.Row(c.Key("send-cfg")).FillWidth().Shrink(0).AlignItems(ui.Stretch).Background(o.CfgBG).Border(1, o.CfgLine).Radius(6).Children(func() {
		// 左侧仪器橙竖条（内缩成圆角小条）
		ui.Box(c.Key("send-cfg-bar")).Width(3).Margin(8, 0, 8, 8).Radius(2).Background(o.Accent)
		ui.Column(c.Key("send-cfg-in")).Grow(1).Padding(9, 10, 9, 0).Gap(8).Children(func() {
			ui.Row(c.Key("send-cfg-title")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "发送配置").FontSize(12).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, "已填好默认值，通常只核对目标地址、端口与格式即可直接发送").FontSize(11).TextColor(o.Ink2).SingleLine()
			})

			// 第一行：5 个必看字段
			ui.Row(c.Key("send-cfg-row1")).FillWidth().AlignItems(ui.End).Gap(8).Children(func() {
				a.opsFieldCol(c, o, "cfg-host", fs, flds["host"], "目标地址 host", 0, 140, 1.6, 30)
				a.opsFieldCol(c, o, "cfg-port", fs, flds["port"], "端口 port", 72, 0, 0, 30)
				a.opsFieldCol(c, o, "cfg-transport", fs, flds["transport"], "协议 transport", 140, 0, 0, 30)
				a.opsFieldCol(c, o, "cfg-format", fs, flds["format"], "格式 format", 0, 172, 1.5, 30)
				a.opsFieldCol(c, o, "cfg-name", fs, flds["name"], "配置名称 name", 0, 110, 1.05, 30)
			})

			// 第二行：发送语义拨杆 + 停止方式 / 条件 / 速率
			ui.Row(c.Key("send-cfg-row2")).FillWidth().AlignItems(ui.End).Gap(12).Children(func() {
				ui.Column(c.Key("send-mode-col")).Gap(4).Shrink(0).Children(func() {
					a.sendModeRocker(c, o, st, fs)
					ui.Text(c, sendModeNote(st.mode)).FontSize(10.5).TextColor(o.Ink3).SingleLine()
				})
				ui.Box(c).Grow(1)
				a.opsFieldCol(c, o, "cfg-stop", fs, flds["stop_mode"], "停止方式", 168, 0, 0, 30)
				switch {
				case strings.Contains(fs.text["stop_mode"], "条数"):
					a.opsFieldCol(c, o, "cfg-maxcount", fs, flds["max_count"], "总条数", 84, 0, 0, 30)
				case strings.Contains(fs.text["stop_mode"], "时长"):
					a.opsFieldCol(c, o, "cfg-duration", fs, flds["duration"], "时长 /s", 84, 0, 0, 30)
				}
				a.sendRateCell(c, o, fs, flds["max_rate"])
			})
		})
	})
}

// sendModeRocker 发送语义拨杆：原样字节（默认） / 按解析结果重新生成。
func (a *App) sendModeRocker(c *ui.Context, o opsPalette, st *sendUIState, fs *formState) {
	track := ui.Hex("#22242A")
	edge := ui.Hex("#15171B")
	ui.Row(c.Key("send-rocker")).Background(track).Border(1, edge).Radius(6).Padding(3).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
		for _, opt := range []struct{ val, label string }{{sendModeRaw, "原样字节（默认）"}, {sendModeRegen, "按解析结果重新生成"}} {
			opt := opt
			active := st.mode == opt.val
			b := ui.ButtonBase(c.Key("rok-"+opt.val)).Padding(5, 11).Radius(4).AlignItems(ui.Center).Gap(6)
			if active {
				b.Background(ui.Hex("#F7F6F1")).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.30))
			} else if b.Hovered() {
				b.Background(ui.Hex("#2B2E36"))
			}
			b.Children(func() {
				if active {
					ui.Box(c).Size(6, 6).Radius(3).Background(o.Accent)
				}
				col := ui.Hex("#9FA4AD")
				if active {
					col = ui.Hex("#191B1F")
				}
				ui.Text(c, opt.label).FontSize(11.5).FontWeight(600).TextColor(col).SingleLine()
			})
			if b.Clicked() && st.mode != opt.val {
				st.mode = opt.val
				fs.text["send_mode"] = opt.val
			}
		}
	})
}

// sendRateCell 速率上限：数值输入 + 常用档位 chips。
func (a *App) sendRateCell(c *ui.Context, o opsPalette, fs *formState, f tool.Field) {
	if f.Key == "" {
		return
	}
	ui.Column(c.Key("rate-col")).Gap(3).Shrink(0).Children(func() {
		ui.Text(c, "速率上限 /s").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		ui.Row(c.Key("rate-row")).Gap(4).AlignItems(ui.Center).Children(func() {
			orig := fs.text["max_rate"]
			val := orig
			ui.TextInput(c.Key("ops-in-max_rate"), &val).Width(52).Height(30).FontSize(12.5).Padding(4, 7).Radius(5).Background(o.Field).Border(1, o.Line2)
			if val != orig {
				fs.text["max_rate"] = val
			}
			for _, ch := range []struct{ label, val string }{{"20", "20"}, {"200", "200"}, {"1k", "1000"}, {"5k", "5000"}} {
				ch := ch
				on := strings.TrimSpace(fs.text["max_rate"]) == ch.val
				b := ui.ButtonBase(c.Key("rate-chip-" + ch.label)).Width(32).Height(30).Radius(5).AlignItems(ui.Center).Justify(ui.Center)
				b.Background(o.Card).Border(1, o.Line).TextColor(o.Ink2)
				if on {
					b.Background(o.Bezel).BorderColor(o.Bezel).TextColor(ui.Hex("#FFFFFF"))
				} else if b.Hovered() {
					b.BorderColor(o.Ink3)
					b.TextColor(o.Ink)
				}
				b.Children(func() {
					ui.Text(c, ch.label).FontSize(10.5).Font(o.Mono).FontWeight(600).SingleLine()
				})
				if b.Clicked() {
					fs.text["max_rate"] = ch.val
				}
			}
		})
	})
}

// opsFieldCol 渲染一个带标签的字段列：标签在上、控件在下；width>0 固定宽，否则按 grow 伸展。
func (a *App) opsFieldCol(c *ui.Context, o opsPalette, key string, fs *formState, f tool.Field, label string, width, minW, grow, inputH float32) {
	if f.Key == "" {
		return
	}
	col := ui.Column(c.Key(key)).Gap(3)
	if width > 0 {
		col.Width(width)
	} else {
		col.Grow(grow).MinWidth(minW)
	}
	col.Children(func() {
		ui.Text(c, label).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		a.opsFieldInput(c, o, key+"-in", fs, f, inputH)
	})
}

// opsFieldInput 按字段元数据渲染原生输入控件（text/int/textarea/enum/bool），并回写 fs。
// 返回创建的输入控件句柄（用于查找定位：SetTextSelection / Focus / 命中描边）。
func (a *App) opsFieldInput(c *ui.Context, o opsPalette, key string, fs *formState, f tool.Field, height float32) ui.Element {
	var out ui.Element
	switch f.Kind {
	case "enum":
		opts := f.Options
		if len(opts) == 0 {
			opts = []string{""}
		}
		orig := fs.text[f.Key]
		val := orig
		found := false
		for _, op := range opts {
			if op == val {
				found = true
				break
			}
		}
		if !found {
			val = opts[0]
		}
		out = ui.Select(c.Key(key), &val, opts).FillWidth().FontSize(12)
		if val != orig {
			fs.text[f.Key] = val
		}
	case "textarea":
		orig := fs.text[f.Key]
		val := orig
		ta := ui.TextArea(c.Key(key), &val).FillWidth().Placeholder(f.Placeholder).FontSize(12.5).Font(o.Mono).
			Padding(6, 8).Radius(5).Background(o.Field).Border(1, o.Line2)
		if height > 0 {
			ta.Height(height)
		}
		if val != orig {
			fs.text[f.Key] = val
		}
		out = ta
	case "bool":
		v := fs.flag[f.Key]
		sw := ui.Switch(c.Key(key), &v)
		if v != fs.flag[f.Key] {
			fs.flag[f.Key] = v
		}
		out = sw
	default:
		orig := fs.text[f.Key]
		val := orig
		in := ui.TextInput(c.Key(key), &val).Placeholder(f.Placeholder).FillWidth().FontSize(12.5).
			Padding(4, 8).Radius(5).Background(o.Field).Border(1, o.Line2)
		if height > 0 {
			in.Height(height)
		}
		if val != orig {
			fs.text[f.Key] = val
		}
		out = in
	}
	return out
}

// sendHtplEditor 自定义整行模板主屏编辑器（仅当格式 =「自定义整行模板」时出现）：
// 默认字段一键填入、占位符 chip 追加、从当前原文复制、清空；原样字节模式下给出显式切换按钮。
func (a *App) sendHtplEditor(c *ui.Context, o opsPalette, st *sendUIState, fs *formState, flds map[string]tool.Field) {
	if sendFormatToken(fs.text["format"]) != "template" {
		return
	}
	if flds["header_template"].Key == "" {
		return
	}
	ui.Column(c.Key("send-htpl")).FillWidth().Shrink(0).Background(o.Card).Border(1, o.HtplLine).Radius(6).Padding(8, 10).Gap(6).Children(func() {
		ui.Row(c.Key("send-htpl-hd")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "整行模板").FontSize(12).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, "占位符按主机 / 应用 / 正文等字段替换").FontSize(10.5).TextColor(o.Ink3).SingleLine().Grow(1)
			if opsBtn(c, o, "htpl-default-5424", "填入默认字段模板", a.sendFlashKind("send|htpl-default-5424", opsBtnGhost), true, false).Clicked() {
				fs.text["header_template"] = sendHtpl5424
				a.flashBtn("send|htpl-default-5424", true)
			}
			if opsBtn(c, o, "htpl-default-3164", "3164 样式", a.sendFlashKind("send|htpl-default-3164", opsBtnGhost), true, false).Clicked() {
				fs.text["header_template"] = sendHtpl3164
				a.flashBtn("send|htpl-default-3164", true)
			}
			if opsBtn(c, o, "htpl-from-raw", "复制当前原始报文", a.sendFlashKind("send|htpl-from-raw", opsBtnGhost), true, false).Clicked() {
				raw := strings.TrimRight(fs.text["sample_raw"], "\r\n")
				if strings.TrimSpace(raw) == "" {
					a.flashBtn("send|htpl-from-raw", false)
				} else {
					fs.text["header_template"] = raw
					a.flashBtn("send|htpl-from-raw", true)
				}
			}
			if opsBtn(c, o, "htpl-clear", "清空", opsBtnGhost, true, false).Clicked() {
				fs.text["header_template"] = ""
			}
		})

		val := fs.text["header_template"]
		ui.TextArea(c.Key("ctl-header_template"), &val).FillWidth().Height(54).FontSize(12).Font(o.Mono).
			Padding(6, 9).Radius(5).Background(o.Field).Border(1, o.Line2)
		if val != fs.text["header_template"] {
			fs.text["header_template"] = val
		}

		ui.Row(c.Key("send-htpl-toks")).FillWidth().AlignItems(ui.Center).Wrap().Gap(4).Children(func() {
			ui.Text(c, "占位符").FontSize(10.5).TextColor(o.Ink3).SingleLine()
			for _, tok := range sendHtplToks {
				tok := tok
				b := ui.ButtonBase(c.Key("htok-"+tok)).Padding(2, 6).Radius(4).Background(o.Plate2).Border(1, o.Line2).TextColor(o.Ink)
				if b.Hovered() {
					b.BorderColor(o.Accent)
					b.TextColor(o.Accent)
				}
				b.Children(func() {
					ui.Text(c, tok).FontSize(10.5).Font(o.Mono).SingleLine()
				})
				if b.Clicked() {
					fs.text["header_template"] = appendToken(fs.text["header_template"], tok)
				}
			}
			ui.Text(c, "{body} 来自微调中的消息内容正文").FontSize(10.5).TextColor(o.Ink3).SingleLine()
		})

		if st.mode == sendModeRaw {
			ui.Row(c.Key("send-htpl-rawwarn")).FillWidth().AlignItems(ui.Center).Gap(8).Padding(5, 8).Radius(4).Background(o.WarnSoft).Children(func() {
				ui.Text(c, "当前是「原样字节」模式：模板不生效，发出的仍是左侧原文。").FontSize(11).TextColor(o.Warn).SingleLine().Grow(1)
				if opsBtn(c, o, "htpl-apply-regen", "改按模板重新生成", opsBtnCard, true, false).Clicked() {
					st.mode = sendModeRegen
					fs.text["send_mode"] = sendModeRegen
				}
			})
		}
	})
}

// appendToken 把占位符 / 变量追加到文本末尾（空串直接放入；已有内容且末尾不是空格时补一个空格）。
func appendToken(cur, tok string) string {
	if cur == "" {
		return tok
	}
	if strings.HasSuffix(cur, " ") || strings.HasSuffix(cur, "\n") || strings.HasSuffix(cur, ">") {
		return cur + tok
	}
	return cur + " " + tok
}

// appendPreset 把常用场景示例追加到正文模板（已有内容时另起一行）。
func appendPreset(cur, preset string) string {
	if strings.TrimSpace(cur) == "" {
		return preset
	}
	return strings.TrimRight(cur, "\n") + "\n" + preset
}

// sendPayloadArea 「发送的数据」主视觉区：最终报文（可翻页、内置查找）+ 字节指纹 + 一行式摘要。
func (a *App) sendPayloadArea(c *ui.Context, o opsPalette, st *sendUIState, fs *formState) {
	var cur sendPayloadItem
	has := len(st.payloads) > 0
	if has {
		if st.pageIdx < 0 || st.pageIdx >= len(st.payloads) {
			st.pageIdx = 0
		}
		cur = st.payloads[st.pageIdx]
	}
	fmtShort, fmtFull := sendFormatBadge(fs.text["format"])

	var hits [][2]int
	q := st.payFind

	ui.Column(c.Key("send-data")).Grow(1).FillWidth().MinHeight(110).Gap(0).Children(func() {
		// 标题行：发送的数据 / 翻页 / 格式徽标 / 查找 / 字节指纹 / 复制原文
		ui.Row(c.Key("send-data-hd")).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Text(c, "发送的数据").FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
			a.sendPager(c, o, st, len(st.payloads))
			pill := opsPill(c, o, "send-fmt-pill", fmtShort, ui.Hex("#FFFFFF"), o.Bezel)
			if st.mode == sendModeRegen {
				pill.Tooltip("按解析结果重新生成：" + fmtFull)
			}
			// 当前这条报文实际生效的级别与权重（来自消息内容行尾的「| 级别 | 权重」标注，无标注时为默认级别 / 权重 1）。
			if st.mode == sendModeRegen && has && cur.hasTemplate {
				lvl := fmt.Sprintf("级别 %s(%d) · 权重 %s",
					syssend.SeverityName(cur.severity), cur.severity, strconv.FormatFloat(cur.weight, 'f', -1, 64))
				opsPill(c, o, "send-sev-pill", lvl, o.Accent, o.AccentSoft)
			}
			ui.Box(c).Grow(1)

			// 查找：输入即高亮（大小写不敏感）；Enter / ‹ › 在命中之间循环；当前命中滚入视窗；可一键跳到源头修改。
			sf := opsFindField(c, o, "send-pay-find", "查找报文内容", "查找报文内容…", &q, 188)
			if q != st.payFind {
				st.payFind = q
				st.payFindIdx = 0
				st.payFindApply = q != ""
				st.payFindSig = ""
			}
			if st.payFind != "" {
				if has {
					hits = findAllFold(cur.line, st.payFind)
					sig := st.payFind + "\x00" + cur.line
					if st.payFindSig != sig {
						st.payFindSig = sig
						st.payFindIdx = 0
						st.payFindApply = len(hits) > 0
					}
				} else {
					hits = nil
				}
				if len(hits) == 0 {
					st.payFindIdx = 0
					st.payFindApply = false
					txtCol := o.Ink3
					txt := "无匹配"
					if has {
						txtCol = o.Err
					}
					ui.Text(c, txt).FontSize(10.5).TextColor(txtCol).SingleLine()
				} else {
					if st.payFindIdx < 0 || st.payFindIdx >= len(hits) {
						st.payFindIdx = 0
					}
					if sf.Submitted() {
						st.payFindIdx = (st.payFindIdx + 1) % len(hits)
						st.payFindApply = true
					}
					if opsNavBtn(c, o, "send-pay-prev", "‹", "上一处", true).Clicked() {
						st.payFindIdx = (st.payFindIdx - 1 + len(hits)) % len(hits)
						st.payFindApply = true
					}
					ui.Text(c, fmt.Sprintf("%d / %d", st.payFindIdx+1, len(hits))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).SingleLine()
					if opsNavBtn(c, o, "send-pay-next", "›", "下一处", true).Clicked() {
						st.payFindIdx = (st.payFindIdx + 1) % len(hits)
						st.payFindApply = true
					}
					// 定位到了就改：原样字节 → 左侧「原始报文源」同一处选中并聚焦；重新生成 → 去「微调」用同一查找词定位。
					if st.mode == sendModeRaw {
						if opsBtn(c, o, "send-pay-edit", "修改原文", opsBtnCard, true, false).Clicked() {
							a.sendJumpFindToSource(st, fs)
						}
					} else {
						if opsBtn(c, o, "send-pay-edit", "在微调中修改", opsBtnCard, true, false).Clicked() {
							st.tuneOpen = true
							st.tuneFind = st.payFind
							st.tuneFindIdx = 0
							st.tuneFindApply = true
							st.tuneFindFocus = true
						}
					}
				}
			}

			if has {
				ui.Text(c, fmt.Sprintf("%d B · FNV-1A %08X", cur.bytes, fnv32a(cur.line))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			}
			if opsBtn(c, o, "send-copy-payload", "复制原文", a.sendFlashKind("send|send-copy-payload", opsBtnGhost), true, !has).Clicked() {
				c.Services().WriteClipboard(cur.line)
				a.flashBtn("send|send-copy-payload", true)
			}
		})

		// 报文视窗：左侧语义色条（原样=绿 / 重新生成=橙）+ 仅展示纯文本原文（无十六进制）
		ui.Row(c.Key("send-payload-wrap")).Grow(1).FillWidth().MinHeight(96).Margin(7, 0, 0, 0).AlignItems(ui.Stretch).
			Background(o.Card).Border(1, o.Line2).Radius(5).Children(func() {
			barCol := o.OkBright
			if st.mode == sendModeRegen {
				barCol = o.Accent
			}
			ui.Box(c.Key("send-payload-bar")).Width(3).Background(barCol)
			ui.Scroll(c.Key("send-payload-scroll")).Grow(1).FillHeight().Padding(10, 12).Children(func() {
				switch {
				case st.payloadErr != "":
					ui.Text(c, st.payloadErr).FontSize(12).TextColor(o.Err).Wrap()
					st.payFindApply = false
				case has:
					if st.payFind != "" && len(hits) > 0 {
						// 命中高亮：其他命中浅橙底橙字；当前命中实心橙底白字（keyed → 可 ScrollIntoView）。
						el := sendPayloadHitText(c, o, cur.line, hits, st.payFindIdx)
						if st.payFindApply {
							el.ScrollIntoView()
							st.payFindApply = false
						}
					} else {
						ui.Text(c.Key("send-payload-text"), cur.line).FontSize(12.5).Font(o.Mono).TextColor(o.Ink).Wrap()
						st.payFindApply = false
					}
				default:
					ui.Text(c, "粘贴原始报文后，这里显示将要发送的最终字节（原样模式下与原文逐字节一致）。").
						FontSize(12).TextColor(o.Ink3).Wrap()
					st.payFindApply = false
				}
			})
		})

		a.sendMetaInline(c, o, st, fs)
	})
}

// sendPager 报文候选翻页器（‹ 1 / N ›）。
func (a *App) sendPager(c *ui.Context, o opsPalette, st *sendUIState, n int) {
	ui.Row(c.Key("send-pager")).Border(1, o.Line).Radius(4).Background(o.Card).AlignItems(ui.Center).Shrink(0).Children(func() {
		prev := ui.ButtonBase(c.Key("send-pager-prev")).Width(22).Height(22).AlignItems(ui.Center).Justify(ui.Center)
		if prev.Hovered() {
			prev.Background(o.Plate2)
		}
		prev.Children(func() { ui.Text(c, "‹").FontSize(12).Font(o.Mono).TextColor(o.Ink2) })
		if prev.Clicked() && n > 0 {
			st.pageIdx = (st.pageIdx - 1 + n) % n
		}
		pos := 0
		if n > 0 {
			pos = st.pageIdx + 1
		}
		ui.Text(c, fmt.Sprintf("%d / %d", pos, n)).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).Padding(0, 6)
		next := ui.ButtonBase(c.Key("send-pager-next")).Width(22).Height(22).AlignItems(ui.Center).Justify(ui.Center)
		if next.Hovered() {
			next.Background(o.Plate2)
		}
		next.Children(func() { ui.Text(c, "›").FontSize(12).Font(o.Mono).TextColor(o.Ink2) })
		if next.Clicked() && n > 0 {
			st.pageIdx = (st.pageIdx + 1) % n
		}
	})
}

// sendMetaInline 一行式摘要：正文类型 / Fac-Sev / BOM / 条数 / 主机 / 应用 / PROCID / MSGID。
func (a *App) sendMetaInline(c *ui.Context, o opsPalette, st *sendUIState, fs *formState) {
	ps := st.parsed
	host, app, procid, msgid := fs.text["hostname"], fs.text["tag"], fs.text["procid"], fs.text["msgid"]
	if st.mode == sendModeRaw && ps.Format != "" {
		host, app, procid, msgid = ps.Hostname, ps.App, ps.ProcID, ps.MsgID
	}
	kind := sendBodyKindLabel(ps.BodyKind)
	if kind != "" && ps.FieldCount > 0 {
		kind = fmt.Sprintf("%s · %d 字段", kind, ps.FieldCount)
	}
	bom := "无"
	if fs.flag["bom"] || ps.BOM {
		bom = "有"
	}
	// 重新生成模式下，「级别 / 权重」跟随当前展示的这条报文（逐行「| 级别 | 权重」可各不相同）。
	sevTxt := enumLabel(fs.text["severity"])
	weightTxt := ""
	if st.mode == sendModeRegen && len(st.payloads) > 0 {
		if st.pageIdx < 0 || st.pageIdx >= len(st.payloads) {
			st.pageIdx = 0
		}
		if cur := st.payloads[st.pageIdx]; cur.hasTemplate {
			sevTxt = fmt.Sprintf("%s(%d)", syssend.SeverityName(cur.severity), cur.severity)
			weightTxt = strconv.FormatFloat(cur.weight, 'f', -1, 64)
		}
	}
	facSev := enumLabel(fs.text["facility"]) + " / " + sevTxt

	ui.Row(c.Key("send-meta")).FillWidth().Shrink(0).AlignItems(ui.Center).Wrap().GapX(12).GapY(2).Margin(7, 0, 0, 0).
		Padding(5, 8).Background(o.Plate2).Border(1, o.Line).Radius(4).Children(func() {
		kv := func(k, v string) {
			if strings.TrimSpace(v) == "" {
				v = "—"
			}
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Text(c, k).FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, v).FontSize(11).Font(o.Mono).FontWeight(600).TextColor(o.Ink).SingleLine()
			})
		}
		kv("正文", kind)
		kv("级别", facSev)
		if weightTxt != "" {
			kv("权重", weightTxt)
		}
		kv("BOM", bom)
		kv("共", fmt.Sprintf("%d 条", len(st.payloads)))
		kv("主机", host)
		kv("应用", app)
		kv("PROCID", procid)
		kv("MSGID", msgid)
	})
}

// enumLabel 把 "23 · local7" 这类枚举文案取出可读短名（"local7"）。
func enumLabel(v string) string {
	if i := strings.Index(v, "· "); i >= 0 {
		return strings.TrimSpace(v[i+len("· "):])
	}
	return strings.TrimSpace(v)
}

// sendTune 「微调」折叠区：主机 / 应用 / Facility / Severity / 消息内容（默认不动）。
// 面板顶部内置查找：输入即扫全部微调字段，命中字段描边变橙；文本字段内命中词直接选中并滚入视窗，
// 「定位修改」把键盘焦点放进命中字段，直接键入覆盖。
func (a *App) sendTune(c *ui.Context, o opsPalette, st *sendUIState, fs *formState, flds map[string]tool.Field) {
	ui.Column(c.Key("send-tune")).FillWidth().Shrink(0).Gap(0).Children(func() {
		bar := ui.ButtonBase(c.Key("send-tune-bar")).FillWidth().Padding(6, 9).Radius(5).AlignItems(ui.Center).Gap(7).
			Background(o.Plate2).Border(1, o.Line)
		if bar.Hovered() {
			bar.BorderColor(o.Line2)
		}
		bar.Children(func() {
			arrow := "▸"
			if st.tuneOpen {
				arrow = "▾"
			}
			ui.Text(c, arrow).FontSize(10).TextColor(o.Ink3)
			ui.Text(c, "微调").FontSize(11.5).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, "主机 / 应用 / Facility / Severity / 正文（默认不动）").FontSize(11).TextColor(o.Ink3).SingleLine()
		})
		if bar.Clicked() {
			st.tuneOpen = !st.tuneOpen
		}
		if !st.tuneOpen {
			return
		}
		ui.Column(c.Key("send-tune-panel")).FillWidth().Padding(10).Gap(8).Background(o.Card).
			BorderWidth(0, 1, 1, 1).BorderColor(o.Line).Radius(6).Children(func() {
			// 面板查找行（输入即扫；返回本次命中列表）
			hits := a.sendTuneFindRow(c, o, st, fs, flds)
			hitField := map[string]bool{}
			for _, h := range hits {
				hitField[h.field] = true
			}
			hs := map[string]ui.Element{}
			ui.Row(c.Key("send-tune-row")).FillWidth().AlignItems(ui.End).Gap(8).Children(func() {
				hs["hostname"] = a.tuneFieldCol(c, o, "tune-hostname", fs, flds["hostname"], "主机 HOSTNAME", 0, 120, 1.2, hitField["hostname"])
				hs["tag"] = a.tuneFieldCol(c, o, "tune-tag", fs, flds["tag"], "应用 TAG / APP-NAME", 0, 100, 1.0, hitField["tag"])
				if f := flds["facility"]; a.fieldVisible(fs, f) {
					hs["facility"] = a.tuneFieldCol(c, o, "tune-facility", fs, f, "Facility", 150, 0, 0, hitField["facility"])
				}
				if f := flds["severity"]; a.fieldVisible(fs, f) {
					// MyGo Select 内置 MinWidth(35 单位 ≈ 140px)，列宽必须 ≥150 才不会被右边缘裁切。
					hs["severity"] = a.tuneFieldCol(c, o, "tune-severity", fs, f, "默认级别", 150, 0, 0, hitField["severity"])
				}
				if f := flds["pid3164"]; a.fieldVisible(fs, f) {
					hs["pid3164"] = a.tuneFieldCol(c, o, "tune-pid3164", fs, f, "进程号 PID（3164）", 112, 0, 0, hitField["pid3164"])
				}
			})
			if f := flds["templates"]; f.Key != "" {
				ui.Column(c.Key("tune-templates")).FillWidth().Gap(3).Children(func() {
					lblCol := o.Ink3
					if hitField["templates"] {
						lblCol = o.Accent
					}
					ui.Text(c, "消息内容（每行一条，发送时随机选取；行尾可写 | 级别 | 权重）").FontSize(10.5).Font(o.Mono).TextColor(lblCol).SingleLine()
					in := a.opsFieldInput(c, o, "ops-in-templates", fs, f, 92).Label("消息内容")
					if hitField["templates"] {
						in.BorderColor(o.Accent)
					}
					hs["templates"] = in
				})
			}
			// 应用当前命中：文本字段内选中命中词并滚入视窗；「定位修改」再把键盘焦点交给该字段（直接键入覆盖）。
			if len(hits) > 0 && st.tuneFindIdx >= 0 && st.tuneFindIdx < len(hits) {
				h := hits[st.tuneFindIdx]
				el := hs[h.field]
				if st.tuneFindApply {
					if h.selectable {
						el.SetTextSelection(h.start, h.end)
						st.tuneFindSel = [2]int{h.start, h.end}
					}
					if st.tuneFindFocus && h.editable {
						el.Focus()
					}
					st.tuneFindApply = false
					st.tuneFindFocus = false
				}
			} else {
				st.tuneFindApply = false
				st.tuneFindFocus = false
			}
		})
	})
}

// sendFooter 底部动作条：预览报文 + 状态提示 + 5 个原生 Form 按钮（顺序固定：开始发送 / 停止 / 保存配置档 / 删除配置档 / 自检）
// + 紧挨「开始发送」的「发送记录」按钮（点开弹层看逐条发送结果）。
func (a *App) sendFooter(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState, form *tool.FormSpec) {
	actions := t.Actions()
	// 底部动作条在主体之后构建：此刻输入框已把本帧的新值写回 fs，再比对一次 → 修改当帧即高亮「保存配置档」。
	st.sendSyncDirty(fs)
	ui.Row(c.Key("send-footer")).FillWidth().Height(54).Shrink(0).Padding(0, 12).
		BorderWidth(1, 0, 0, 0).BorderColor(o.Line).AlignItems(ui.Center).Gap(8).Children(func() {
		if opsBtn(c, o, "send-preview-btn", "预览报文", opsBtnCard, true, false).Clicked() {
			// 预览输出写进系统事件日志：直接在「发送日志」弹层按「系统事件」筛选展示。
			st.listOpen = true
			st.listFilter = "sys"
			st.listExpand = 0
			st.pendingAction = "preview"
		}
		sub := sendModeNote(st.mode)
		subCol := o.Ink3
		switch {
		case ts.running["start"] != nil:
			sub = "发送中… 停止按钮随时可停"
		case st.footNote != "" && time.Since(st.footNoteAt) < sendFootNoteDur:
			sub, subCol = st.footNote, o.Err
		case st.payloadErr != "":
			sub = st.payloadErr
		case st.dirty:
			sub = "配置已修改 · 未保存（点「保存配置档」保存）"
		case len(st.payloads) == 0 && st.mode == sendModeRaw:
			sub = "先在左侧粘贴一条现场报文"
		}
		ui.Text(c, sub).FontSize(11).TextColor(subCol).SingleLine().Grow(1)

		for _, b := range form.Buttons {
			b := b
			act := findAction(actions, b.ActionID)
			if act == nil {
				continue
			}
			running := ts.running[b.ActionID] != nil
			kind := opsBtnCard
			switch {
			case b.Primary:
				kind = opsBtnPrimary
			case b.Danger:
				kind = opsBtnDanger
			case b.ActionID == "save_profile" && st.dirty && !running:
				// 配置有未保存的修改（含改了配置名称 / 地址 / 报文 / 语义等）→ 高亮「保存配置档」提示保存。
				kind = opsBtnDirty
			}
			// 动作完成后该按钮短暂高亮（成功绿 / 失败红），取代原先浮在底部的提示条。
			if fok, active := a.actFlash(ts.id, b.ActionID, ""); active {
				if fok {
					kind = opsBtnOk
				} else {
					kind = opsBtnErr
				}
			}
			btn := opsBtn(c, o, "act-"+b.ActionID, b.Label, kind, false, running)
			if b.ActionID == "save_profile" && st.dirty && !running {
				btn.Tooltip("配置有未保存的修改，点此保存配置档")
			}
			if btn.Clicked() {
				// 「开始发送」= 新一轮发送记录：圆点与读数清零、重新计时。
				if b.ActionID == "start" {
					st.beginRun()
				}
				params := fs.params()
				if b.ActionID == "save_profile" {
					// 改了配置名称：把当前表单对应的配置档名带上 → 后端原地重命名，而不是另存一份。
					if old := strings.TrimSpace(st.savedName); old != "" && old != strings.TrimSpace(fs.text["name"]) {
						params["_old_name"] = old
					}
				}
				a.startAction(ts, t, act, params)
			}
			// 「发送记录」紧挨「开始发送」：点开弹层列表看逐条发送结果（页面布局不变）。
			if b.ActionID == "start" {
				a.sendLogBtn(c, o, ts, st)
			}
		}
	})
}

// ---------- 弹层：发送日志 / 完整配置 / 脚本参数 ----------

func (a *App) sendModals(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	// 03 发送记录 → 列表视图（弹层，不改页面布局）
	a.sendLogListModal(c, o, t, ts, st, fs)
	if fs == nil {
		return
	}
	switch st.modal {
	case "fullcfg":
		a.sendFullCfgModal(c, o, t, ts, st, fs)
	case "script":
		a.sendScriptModal(c, o, t, ts, st, fs)
	}
}

// sendFullCfgModal 「完整配置」：全部专业参数集中于此（不叫高级模式），A 报文头字段 / B 时间与预览 / C 故障注入 / D 模板变量。
func (a *App) sendFullCfgModal(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	form := sendFormSpec(t)
	if form == nil {
		return
	}
	flds := sendFieldMap(form)
	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c.Key("fc-root")).Width(760).Gap(10).Children(func() {
			ui.Row(c.Key("fc-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "完整配置").FontSize(14).Bold().TextColor(o.Ink).SingleLine()
				ui.Text(c, "全部专业参数集中在此，不叫高级模式").FontSize(11).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				if opsBtn(c, o, "fc-close", "关闭 ESC", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})

			ui.Scroll(c.Key("fc-scroll")).FillWidth().Height(520).Children(func() {
				ui.Column(c.Key("fc-col")).FillWidth().Gap(10).Padding(0, 4, 0, 0).Children(func() {
					section := func(key, title string, fn func()) {
						ui.Column(c.Key(key)).FillWidth().Background(o.Plate).Border(1, o.Line).Radius(6).Padding(10, 12).Gap(8).Children(func() {
							ui.Text(c, title).FontSize(11.5).FontWeight(700).TextColor(o.Ink).SingleLine()
							fn()
						})
					}

					// A 报文头字段
					section("fc-a", "A　报文头字段（PROCID / MSGID / SD / RFC3164 进程号）", func() {
						ui.Row(c.Key("fc-a-row")).FillWidth().Wrap().AlignItems(ui.End).Gap(8).Children(func() {
							for _, it := range []struct {
								key, label string
								w          float32
							}{
								{"procid", "PROCID", 150}, {"msgid", "MSGID", 150},
								{"sd", "STRUCTURED-DATA sd", 250}, {"pid3164", "进程号 PID（3164：TAG[pid]）", 230},
							} {
								it := it
								f := flds[it.key]
								if f.Key == "" || !a.fieldVisible(fs, f) {
									continue
								}
								a.opsFieldCol(c, o, "fc-"+it.key, fs, f, it.label, it.w, 0, 0, 30)
							}
						})
					})

					// B 时间来源、编码与预览
					section("fc-b", "B　时间来源、编码与预览", func() {
						ui.Row(c.Key("fc-b-row")).FillWidth().Wrap().AlignItems(ui.End).Gap(8).Children(func() {
							if f := flds["time_source"]; f.Key != "" {
								a.opsFieldCol(c, o, "fc-time_source", fs, f, "报文头时间来源", 230, 0, 0, 30)
							}
							if f := flds["fixed_time"]; f.Key != "" && a.fieldVisible(fs, f) {
								a.opsFieldCol(c, o, "fc-fixed_time", fs, f, "固定起始时间（如 2024-09-10T19:14:55+08:00）", 280, 0, 0, 30)
							}
						})
						if f := flds["bom"]; f.Key != "" {
							ui.Row(c.Key("fc-bom-row")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								bom := fs.flag["bom"]
								a.sendCheckToggle(c, o, "fc-bom", "消息体前加 UTF-8 BOM（部分防火墙会带）", bom, func(v bool) {
									fs.flag["bom"] = v
								})
							})
						}
					})

					// C 故障注入
					section("fc-c", "C　故障注入（默认 0 = 不注入、不改动字节）", func() {
						ui.Row(c.Key("fc-c-row")).FillWidth().Wrap().AlignItems(ui.End).Gap(8).Children(func() {
							if f := flds["chaos_truncate"]; f.Key != "" {
								a.opsFieldCol(c, o, "fc-chaos_truncate", fs, f, "异常测试：随机截断比例（0-1）", 210, 0, 0, 30)
							}
							if f := flds["chaos_bad_pri"]; f.Key != "" {
								a.opsFieldCol(c, o, "fc-chaos_bad_pri", fs, f, "非法 PRI 比例（0-1）", 180, 0, 0, 30)
							}
							if f := flds["chaos_non_standard"]; f.Key != "" {
								a.opsFieldCol(c, o, "fc-chaos_non_standard", fs, f, "非标准行比例（0-1）", 180, 0, 0, 30)
							}
						})
						sum := sendChaosSum(fs)
						note := fmt.Sprintf("异常比例总和 %.2f / 1.00 · 正常流量 %.0f%%", sum, (1-sum)*100)
						ui.Text(c, note).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					})

					// D 模板变量、常用场景与权重
					section("fc-d", "D　模板变量、常用场景与权重（作用于消息内容正文模板）", func() {
						tf := flds["templates"]
						if tf.Key == "" {
							return
						}
						for _, g := range tf.VarGroups {
							g := g
							ui.Row(c.Key("fc-vg-" + g.Label)).FillWidth().Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
								ui.Text(c, g.Label).Width(88).FontSize(10.5).TextColor(o.Ink3).SingleLine()
								for _, tok := range g.Tokens {
									tok := tok
									b := ui.ButtonBase(c.Key("fc-tok-"+tok)).Padding(2, 6).Radius(4).Background(o.Plate2).Border(1, o.Line2).TextColor(o.Ink)
									if b.Hovered() {
										b.BorderColor(o.Accent)
										b.TextColor(o.Accent)
									}
									b.Children(func() {
										ui.Text(c, tok).FontSize(10.5).Font(o.Mono).SingleLine()
									})
									if b.Clicked() {
										fs.text["templates"] = appendToken(fs.text["templates"], tok)
									}
								}
							})
						}

						// 常用场景示例
						if len(tf.Presets) > 0 {
							opts := make([]string, 0, len(tf.Presets)+1)
							opts = append(opts, "插入常用场景示例…")
							for _, p := range tf.Presets {
								opts = append(opts, p.Label)
							}
							cur := st.presetSel
							if cur == "" {
								cur = opts[0]
							}
							ui.Box(c.Key("fc-preset-box")).Width(230).Children(func() {
								ui.Select(c.Key("fc-preset"), &cur, opts).FillWidth().FontSize(11.5)
							})
							if cur != st.presetSel {
								if cur != opts[0] {
									for _, p := range tf.Presets {
										if p.Label == cur {
											fs.text["templates"] = appendPreset(fs.text["templates"], p.Value)
											break
										}
									}
								}
								st.presetSel = ""
							}
						}

						ui.Text(c, "当前正文模板（每行一条；行尾可写「 | 级别 | 权重」）").FontSize(10.5).TextColor(o.Ink3).SingleLine()
						ui.Box(c.Key("fc-tmpl-preview")).FillWidth().Padding(6, 8).Radius(4).Background(o.Plate2).Border(1, o.Line).Children(func() {
							txt := fs.text["templates"]
							if strings.TrimSpace(txt) == "" {
								txt = "（空）"
							}
							ui.Text(c, txt).FontSize(11).Font(o.Mono).TextColor(o.Ink2).MaxLines(4)
						})
						if strings.TrimSpace(tf.Help) != "" {
							ui.Text(c, tf.Help).FontSize(10.5).TextColor(o.Ink3).MaxLines(4)
						}
					})
				})
			})
		})
	})
	if !open {
		st.modal = ""
	}
}

// sendChaosSum 计算三个故障注入比例之和（与发送端 buildSendConfig 的校验口径一致）。
func sendChaosSum(fs *formState) float64 {
	sum := 0.0
	for _, k := range []string{"chaos_truncate", "chaos_bad_pri", "chaos_non_standard"} {
		if v, err := strconv.ParseFloat(strings.TrimSpace(fs.text[k]), 64); err == nil && v > 0 {
			sum += v
		}
	}
	return sum
}

// sendScriptModal 「脚本参数」：可复现的完整参数快照（JSON），支持复制、原地修改后回填表单。
func (a *App) sendScriptModal(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *sendUIState, fs *formState) {
	open := true
	ui.Modal(c, &open, func() {
		if st.scriptText == "" {
			st.scriptText = sendSnapshot(fs, st)
		}
		ui.Column(c.Key("sc-root")).Width(660).Gap(10).Children(func() {
			ui.Row(c.Key("sc-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "脚本参数（回放 JSON）").FontSize(14).Bold().TextColor(o.Ink).SingleLine()
				ui.Text(c, "完整参数快照，可复现 / 可回填").FontSize(11).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				if opsBtn(c, o, "sc-close", "关闭 ESC", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})
			ui.Text(c, "字段与「完整配置」一一对应（含 send_mode / sample_raw / 全部表单字段）。").FontSize(11).TextColor(o.Ink3).SingleLine()
			ui.TextArea(c.Key("sc-ta"), &st.scriptText).FillWidth().Height(340).FontSize(11.5).Font(o.Mono).
				Padding(8, 10).Radius(5).Background(o.Plate).Border(1, o.Line2)
			if st.scriptErr != "" {
				ui.Text(c, st.scriptErr).FontSize(11.5).TextColor(o.Err).SingleLine()
			}
			ui.Row(c.Key("sc-foot")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if opsBtn(c, o, "sc-refresh", "刷新为当前配置", opsBtnGhost, true, false).Clicked() {
					st.scriptText = sendSnapshot(fs, st)
					st.scriptErr = ""
				}
				if opsBtn(c, o, "sc-copy", "复制 JSON", a.sendFlashKind("send|sc-copy", opsBtnCard), true, false).Clicked() {
					c.Services().WriteClipboard(st.scriptText)
					a.flashBtn("send|sc-copy", true)
				}
				ui.Box(c).Grow(1)
				if opsBtn(c, o, "sc-apply", "应用并回填表单", opsBtnPrimary, true, false).Clicked() {
					if msg := a.sendApplySnapshot(t, ts, st, fs, st.scriptText); msg != "" {
						st.scriptErr = msg
					} else {
						st.scriptErr = ""
						st.scriptText = ""
						open = false
					}
				}
			})
		})
	})
	if !open {
		st.modal = ""
		if st.scriptErr == "" {
			st.scriptText = ""
		}
	}
}
