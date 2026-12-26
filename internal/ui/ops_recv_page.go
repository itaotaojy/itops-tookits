package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	syseng "it-ops-tookits/internal/syslog"
	"it-ops-tookits/internal/tool"
)

// 本文件是「Syslog 接收 · F 精密仪器」整页（与 Syslog 发送页同一套视觉 / 布局 / 交互）：
// 顶栏（标题 + 接收台 / 配置档分段 + 快速载入）、双栏工作台（01 监听配置 / 02 实时报文）、
// 底部日志细栏；数据读写既有的 recv-form 表单状态 fs，动作仍走同一套 tool.Action。

// recvSnapshotter 是 RecvTool 暴露给界面的实时数据接口（类型断言，避免 ui 直接依赖具体实现字段）。
type recvSnapshotter interface {
	Snapshot() ([]syseng.RecvMsg, syseng.RecvStats)
	ListenAddr() string
	Status() string
}

// recvState 取得（必要时创建）接收页专属状态。
func (a *App) recvState(ts *toolState) *recvUIState {
	if ts.recv == nil {
		ts.recv = newRecvUIState()
	}
	return ts.recv
}

// recvFormSpec 取出 syslog-recv 控制台页的表单规格。
func recvFormSpec(t tool.Tool) *tool.FormSpec {
	for _, pg := range t.Descriptor().Pages {
		for i := range pg.Views {
			if pg.Views[i].Kind == tool.ViewForm && pg.Views[i].Form != nil {
				return pg.Views[i].Form
			}
		}
	}
	return nil
}

// recvInstrumentPage 是 Syslog 接收的整页入口。
func (a *App) recvInstrumentPage(c *ui.Context, t tool.Tool, p appPalette) {
	o := opsPaletteFor(p.Dark)
	sendApplyTheme(c, o)

	d := t.Descriptor()
	ts := a.stateFor(t)
	st := a.recvState(ts)

	ts.pages = map[string][]tool.ViewSpec{}
	for _, pg := range d.Pages {
		ts.pages[pg.ID] = pg.Views
	}
	page := ts.pageFor(d)
	fs := ts.forms["recv-form"]

	a.recvPull(t, st)
	running, addr := recvLive(ts, t)
	if fs != nil {
		if st.baseSnap == "" {
			st.bindProfile(ts.detailID, fs)
		}
		st.syncDirty(fs)
	}
	a.recvRefreshProfiles(t, st, page)

	ui.Column(c.Key("recv-page")).Grow(1).FillHeight().Background(o.BG).Children(func() {
		a.recvTopbar(c, o, t, ts, st, fs, running, addr)
		ui.Column(c.Key("recv-workarea")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Padding(12, 14).Children(func() {
			if ts.mode == "list" || fs == nil {
				a.recvProfilesView(c, o, t, ts, st, page, running)
			} else {
				a.recvConsole(c, o, t, ts, st, fs, running, addr)
			}
		})
		a.recvLogStrip(c, o, ts, st)
	})
}

// recvLive 判断是否正在监听，并取实际监听地址。
func recvLive(ts *toolState, t tool.Tool) (bool, string) {
	status, addr := "", ""
	if snap, ok := t.(recvSnapshotter); ok {
		status = snap.Status()
		addr = snap.ListenAddr()
	}
	running := ts.running["start"] != nil || status == "running" || status == "starting"
	return running, addr
}

// recvPull 从接收工具拉取最新快照（主线程，每帧一次）；同时维护速率与选中项。
func (a *App) recvPull(t tool.Tool, st *recvUIState) {
	snap, ok := t.(recvSnapshotter)
	if !ok {
		return
	}
	msgs, stats := snap.Snapshot()
	now := time.Now()
	if stats.Total < st.prevTotal {
		st.prevTotal = stats.Total
		st.rateVal = 0
	} else if stats.Total != st.prevTotal {
		if !st.rateAt.IsZero() {
			if dt := now.Sub(st.rateAt).Seconds(); dt > 0.05 {
				inst := float64(stats.Total-st.prevTotal) / dt
				if st.rateVal == 0 {
					st.rateVal = inst
				} else {
					st.rateVal = st.rateVal*0.5 + inst*0.5
				}
			}
		}
		st.prevTotal = stats.Total
		st.rateAt = now
	}
	if !st.rateAt.IsZero() && now.Sub(st.rateAt) > 3*time.Second {
		st.rateVal = 0
	}
	st.msgs = msgs
	st.stats = stats
	if len(msgs) == 0 {
		st.selSeq = 0
		return
	}
	found := false
	for _, m := range msgs {
		if m.Seq == st.selSeq {
			found = true
			break
		}
	}
	if !found {
		st.selSeq = msgs[len(msgs)-1].Seq
	}
}

// recvRefreshProfiles 刷新顶栏「快速载入配置档」的条目缓存（随 dataVersion 失效）。
func (a *App) recvRefreshProfiles(t tool.Tool, st *recvUIState, page tool.Page) {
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

// recvRefreshProfileList 刷新配置档列表视图（按过滤词，随 dataVersion 失效）。
func (a *App) recvRefreshProfileList(st *recvUIState, pv *tool.ViewSpec) {
	if pv == nil || pv.Profiles == nil {
		return
	}
	if !st.profLoadedF || st.profVerF != a.dataVersion {
		if entries, err := pv.Profiles.Source(st.profFilter); err == nil {
			st.profEntriesF = entries
		}
		st.profLoadedF = true
		st.profVerF = a.dataVersion
	}
}

// recvSetFootNote 在底部说明位写入一条临时错误提示（到时自动恢复）。
func (a *App) recvSetFootNote(st *recvUIState, msg string) {
	st.footNote = msg
	st.footNoteAt = time.Now()
	stamp := st.footNoteAt
	a.later(recvFootNoteDur, func() {
		if st.footNoteAt.Equal(stamp) {
			st.footNote = ""
		}
	})
}

// recvLoadProfile 从顶栏下拉 / 配置档列表载入一个配置档到表单（LoadEntry → 回填 → 绑定基线）。
func (a *App) recvLoadProfile(t tool.Tool, ts *toolState, st *recvUIState, name string) {
	loader, ok := t.(tool.ProfileLoader)
	if !ok {
		return
	}
	params, err := loader.LoadEntry(name)
	if err != nil {
		a.recvSetFootNote(st, "载入配置档失败: "+err.Error())
		a.post(func() {})
		return
	}
	a.applyParamsToForms(ts, t, params)
	if fs := ts.forms["recv-form"]; fs != nil {
		st.bindProfile(name, fs)
	}
	ts.mode = "detail"
	ts.detailID = name
	a.recordRecent(recvToolID, name, name, "")
}

// recvStartProfile 从配置档列表直接启动某个配置档的监听（先回填表单再启动）。
func (a *App) recvStartProfile(t tool.Tool, ts *toolState, st *recvUIState, entryID string) {
	loader, ok := t.(tool.ProfileLoader)
	if !ok {
		return
	}
	params, err := loader.LoadEntry(entryID)
	if err != nil {
		return
	}
	a.applyParamsToForms(ts, t, params)
	if fs := ts.forms["recv-form"]; fs != nil {
		st.bindProfile(entryID, fs)
	}
	ts.detailID = entryID
	st.activeProfile = entryID
	if act := findAction(t.Actions(), "start"); act != nil {
		ts.pendingRow = entryID
		a.startAction(ts, t, act, params)
	}
}

// recvStopProfile 停止监听（行内或底部按钮共用）。
func (a *App) recvStopProfile(t tool.Tool, ts *toolState, st *recvUIState, rowID string) {
	if st != nil {
		st.activeProfile = ""
	}
	act := findAction(t.Actions(), "stop")
	if act == nil {
		return
	}
	ts.pendingRow = rowID
	a.startAction(ts, t, act, map[string]any{})
}

// recvDeleteProfile 删除配置档（行内 / 底部按钮共用）。rowID 非空时按行定位目标（不走表单当前名称）。
func (a *App) recvDeleteProfile(t tool.Tool, ts *toolState, st *recvUIState, rowID string) {
	act := findAction(t.Actions(), "delete_profile")
	if act == nil {
		return
	}
	params := map[string]any{}
	if rowID != "" {
		params["name"] = rowID
		params["_entry_id"] = rowID
		if st != nil {
			st.deleting = rowID
		}
	} else {
		// 控制台删除：优先删掉当前关联的已保存配置档（即使输入框里改了名但还没保存）；
		// 全新且未保存的配置则按当前输入框里的名称删除同名配置档。
		target := ""
		if st != nil && st.savedName != "" {
			target = st.savedName
		} else if fs := ts.forms["recv-form"]; fs != nil {
			target = strings.TrimSpace(fs.text["name"])
		}
		params["name"] = target
		if st != nil {
			st.deleting = ""
		}
	}
	ts.pendingRow = rowID
	a.startAction(ts, t, act, params)
}

// onRecvProfileChanged 接收配置档保存 / 删除成功后的状态同步（基线、标签页标题、最近配置）。
func (a *App) onRecvProfileChanged(ts *toolState, action string) {
	st := ts.recv
	fs := ts.forms["recv-form"]
	if st == nil || fs == nil {
		return
	}
	name := strings.TrimSpace(fs.text["name"])
	t := a.reg.Get(recvToolID)
	toolName := "Syslog 接收"
	if t != nil {
		toolName = t.Descriptor().Name
	}
	switch action {
	case "save_profile":
		if name == "" {
			return
		}
		old := st.savedName
		st.bindProfile(name, fs)
		ts.detailID = name
		if old != "" && old != name {
			a.dropRecent(recvToolID, old)
			title := truncateRunes(toolName+" · "+name, 24)
			for i := range a.tabs {
				if tab := &a.tabs[i]; tab.ToolID == recvToolID && tab.Profile == old {
					tab.Profile = name
					tab.Title = title
				}
			}
			if st.activeProfile == old {
				st.activeProfile = name
			}
		}
		if old == "" || old != name {
			title := truncateRunes(toolName+" · "+name, 24)
			for i := range a.tabs {
				if tab := &a.tabs[i]; tab.ToolID == recvToolID && tab.Profile == "" {
					tab.Profile = name
					tab.Title = title
				}
			}
		}
		a.recordRecent(recvToolID, name, name, "")
	case "delete_profile":
		del := st.deleting
		st.deleting = ""
		if del == "" {
			del = name
			if st.savedName != "" && st.savedName != name {
				del = st.savedName
			}
		}
		if del == "" {
			return
		}
		a.dropRecent(recvToolID, del)
		if ts.detailID == del {
			ts.detailID = ""
		}
		for i := range a.tabs {
			if tab := &a.tabs[i]; tab.ToolID == recvToolID && tab.Profile == del {
				tab.Profile = ""
				tab.Title = truncateRunes(toolName, 20)
			}
		}
		if st.savedName == del {
			st.savedName = ""
		}
		if st.activeProfile == del {
			st.activeProfile = ""
		}
	}
}

// ---------- 顶栏 ----------

func (a *App) recvTopbar(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, fs *formState, running bool, addr string) {
	ui.Row(c.Key("recv-top")).FillWidth().Height(46).Shrink(0).Background(o.Plate).
		BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Padding(0, 14).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, "Syslog 接收").FontSize(14).Bold().TextColor(o.Ink).SingleLine()
		ui.Text(c, "FIELD CAPTURE · UDP / TCP / TLS").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()

		// 接收台 / 配置档
		ui.Row(c.Key("recv-seg")).Background(o.Plate2).Border(1, o.Line).Radius(6).Padding(2, 2).Gap(2).AlignItems(ui.Center).Children(func() {
			activeTab := ts.mode != "list"
			a.sendSegTab(c, o, "recv-tab-console", "接收台", activeTab, func() {
				ts.mode = "detail"
			})
			a.sendSegTab(c, o, "recv-tab-list", fmt.Sprintf("配置档 %d", len(st.profEntries)), !activeTab, func() {
				ts.mode = "list"
			})
		})

		// 快速载入配置档
		if len(st.profEntries) > 0 {
			opts := make([]string, 0, len(st.profEntries)+1)
			opts = append(opts, "快速载入配置档…")
			for _, e := range st.profEntries {
				opts = append(opts, e.Title)
			}
			cur := st.profileSel
			if cur == "" {
				cur = opts[0]
			}
			ui.Box(c.Key("recv-prof-sel")).Width(184).Children(func() {
				ui.Select(c.Key("recv-prof-select"), &cur, opts).FillWidth().FontSize(11.5)
			})
			if cur != st.profileSel {
				if cur != opts[0] {
					a.recvLoadProfile(t, ts, st, cur)
				}
				st.profileSel = ""
			}
		}

		ui.Box(c).Grow(1)

		// 右侧状态（LISTENING · addr / STANDBY）
		ledCol := o.Ink3
		stateTxt := "STANDBY 待机"
		if running {
			ledCol = o.OkBright
			stateTxt = "LISTENING 监听中"
			if addr != "" {
				stateTxt = "LISTENING · " + addr
			}
		}
		ui.Row(c.Key("recv-top-state")).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			ui.Box(c.Key("recv-top-led")).Size(6, 6).Radius(3).Background(ledCol)
			ui.Text(c, stateTxt).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})
	})
}

// ---------- 双栏工作台 ----------

func (a *App) recvConsole(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, fs *formState, running bool, addr string) {
	form := recvFormSpec(t)
	if form == nil {
		return
	}
	flds := map[string]tool.Field{}
	for _, f := range form.Fields {
		flds[f.Key] = f
	}
	ui.Row(c.Key("recv-bench")).Grow(1).FillWidth().Gap(12).Children(func() {
		a.recvConfigPlate(c, o, st, fs, flds, running, addr)
		a.recvCapturePlate(c, o, t, ts, st, fs, form, running)
	})
}

// recvFieldLabel 字段标签：中文标签 + 等宽字段名。
func recvFieldLabel(c *ui.Context, o opsPalette, label, sub string) {
	ui.Row(c.Key("rl-" + sub)).AlignItems(ui.End).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(o.Ink2).SingleLine()
		if sub != "" {
			ui.Text(c, sub).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		}
	})
}

// recvTextInput 仪器台输入框（写回 fs.text）。
func recvTextInput(c *ui.Context, o opsPalette, key string, fs *formState, field, placeholder string, mono bool, height float32) {
	orig := fs.text[field]
	val := orig
	in := ui.TextInput(c.Key(key), &val).FillWidth().FontSize(12).Padding(3, 8).Radius(4).
		Background(o.Card).Border(1, o.Line2).Placeholder(placeholder)
	if mono {
		in.Font(o.Mono)
	}
	if height > 0 {
		in.Height(height)
	}
	if val != orig {
		fs.text[field] = val
	}
}

// recvChip 快捷填充 chip（高亮 = 当前值匹配）。
func (a *App) recvChip(c *ui.Context, o opsPalette, key, label string, on bool, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Padding(2, 7).Radius(3).Shrink(0)
	if on {
		b.Background(o.AccentSoft).TextColor(o.Accent).Border(1, o.Accent)
	} else {
		b.Background(o.Plate2).TextColor(o.Ink2).Border(1, o.Line)
		if b.Hovered() {
			b.Background(o.Card).BorderColor(o.Line2)
			b.TextColor(o.Ink)
		}
	}
	b.Children(func() {
		w := 400
		if on {
			w = 700
		}
		ui.Text(c, label).FontSize(10.5).Font(o.Mono).FontWeight(w).SingleLine()
	})
	if b.Clicked() {
		onClick()
	}
}

// recvConfigPlate 左栏「01 监听配置」。
func (a *App) recvConfigPlate(c *ui.Context, o opsPalette, st *recvUIState, fs *formState, flds map[string]tool.Field, running bool, addr string) {
	ui.Column(c.Key("recv-cfg")).Width(368).FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 面板头
		saveTxt, saveKind := st.saveState()
		ui.Row(c.Key("recv-cfg-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "01").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "监听配置").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "LISTEN · ENDPOINT").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			dotCol, txtCol := o.Ok, o.Ink3
			switch saveKind {
			case "dirty":
				dotCol, txtCol = o.Accent, o.Accent
			case "new":
				dotCol, txtCol = o.Warn, o.Warn
			}
			w := 500
			if saveKind != "" {
				w = 650
			}
			ui.Row(c.Key("recv-save-state")).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
				ui.Box(c.Key("recv-save-dot")).Size(6, 6).Radius(3).Background(dotCol)
				ui.Text(c, saveTxt).FontSize(10.5).FontWeight(w).TextColor(txtCol).SingleLine()
			})
		})

		// 配置体（可滚动，窗口小的时候也能到达全部字段）
		ui.Scroll(c.Key("recv-cfg-scroll")).Grow(1).FillWidth().Children(func() {
			ui.Column(c.Key("recv-cfg-bd")).FillWidth().Padding(12, 12).Gap(11).Children(func() {
				// 配置名称（第一行）
				ui.Column(c.Key("recv-f-name")).FillWidth().Gap(4).Children(func() {
					recvFieldLabel(c, o, "配置名称", "name")
					recvTextInput(c, o, "recv-name", fs, "name", "给这套接收配置起个名字，如：本机回环验证", false, 30)
				})

				// 生效监听端点读数屏
				a.recvEndpointBox(c, o, st, fs, running, addr)

				// 监听地址
				host := strings.TrimSpace(fs.text["host"])
				ui.Column(c.Key("recv-f-host")).FillWidth().Gap(4).Children(func() {
					recvFieldLabel(c, o, "监听地址", "host")
					recvTextInput(c, o, "recv-host", fs, "host", "0.0.0.0", true, 30)
					ui.Row(c.Key("recv-host-chips")).Gap(4).Wrap().Children(func() {
						a.recvChip(c, o, "recv-host-chip-all", "0.0.0.0 · 所有网卡", host == "0.0.0.0", func() { fs.text["host"] = "0.0.0.0" })
						a.recvChip(c, o, "recv-host-chip-lo", "127.0.0.1 · 仅本机回环", host == "127.0.0.1", func() { fs.text["host"] = "127.0.0.1" })
					})
				})

				// 监听端口 + 传输协议
				port := strings.TrimSpace(fs.text["port"])
				transport := strings.TrimSpace(fs.text["transport"])
				ui.Row(c.Key("recv-f-row")).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("recv-f-port")).Grow(1).MinWidth(0).Gap(4).Children(func() {
						recvFieldLabel(c, o, "监听端口", "port")
						recvTextInput(c, o, "recv-port", fs, "port", "1514", true, 30)
						ui.Row(c.Key("recv-port-chips")).Gap(4).Wrap().Children(func() {
							a.recvChip(c, o, "recv-port-chip-1514", "1514", port == "1514", func() { fs.text["port"] = "1514" })
							a.recvChip(c, o, "recv-port-chip-514", "514 需管理员", port == "514", func() { fs.text["port"] = "514" })
						})
					})
					ui.Column(c.Key("recv-f-transport")).Width(138).Gap(4).Children(func() {
						recvFieldLabel(c, o, "传输协议", "transport")
						ui.Row(c.Key("recv-transport-seg")).Height(30).FillWidth().Background(o.Plate2).Border(1, o.Line2).Radius(4).Padding(2, 2).Gap(2).AlignItems(ui.Center).Children(func() {
							for _, opt := range []string{"udp", "tcp", "tls"} {
								opt := opt
								sel := strings.EqualFold(transport, opt)
								b := ui.ButtonBase(c.Key("recv-transport-" + opt)).Grow(1).Height(24).Radius(3).AlignItems(ui.Center).Justify(ui.Center)
								if sel {
									b.Background(o.Card).TextColor(o.Ink).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.12))
								} else {
									b.Background(ui.Transparent).TextColor(o.Ink2)
									if b.Hovered() {
										b.TextColor(o.Ink)
									}
								}
								b.Children(func() {
									w := 600
									if sel {
										w = 700
									}
									ui.Text(c, strings.ToUpper(opt)).FontSize(10.5).Font(o.Mono).FontWeight(w).SingleLine()
								})
								if b.Clicked() {
									fs.text["transport"] = opt
								}
							}
						})
					})
				})

				// 内存保留条数
				maxEv := strings.TrimSpace(fs.text["max_events"])
				ui.Column(c.Key("recv-f-max")).FillWidth().Gap(4).Children(func() {
					recvFieldLabel(c, o, "内存保留条数", "max_events")
					recvTextInput(c, o, "recv-max", fs, "max_events", "1000", true, 30)
					ui.Row(c.Key("recv-max-chips")).Gap(4).Wrap().Children(func() {
						for _, opt := range []string{"500", "1000", "5000", "10000"} {
							opt := opt
							a.recvChip(c, o, "recv-max-chip-"+opt, opt, maxEv == opt, func() { fs.text["max_events"] = opt })
						}
					})
					ui.Text(c, "超出后丢弃最旧报文，防止内存无限增长。").FontSize(11).TextColor(o.Ink3).SingleLine()
				})

				// 怎么用
				portTxt := strings.TrimSpace(fs.text["port"])
				if portTxt == "" {
					portTxt = "—"
				}
				ui.Column(c.Key("recv-howto")).FillWidth().Background(o.Plate2).Border(1, o.Line2).BorderStyle(ui.BorderDashed).Radius(5).Padding(8, 10).Children(func() {
					ui.Text(c, fmt.Sprintf("怎么用：启动监听后，设备把日志发到本机 IP 的 %s 端口（本机自发自收用 127.0.0.1:%s）；收到的报文实时出现在右侧，可导出 CSV / JSON 复核。", portTxt, portTxt)).
						FontSize(11).TextColor(o.Ink2).Wrap()
				})
			})
		})
	})
}

// recvEndpointBox 暗色「生效监听端点」读数屏。
func (a *App) recvEndpointBox(c *ui.Context, o opsPalette, st *recvUIState, fs *formState, running bool, addr string) {
	errTxt := recvCfgErr(fs)
	host := strings.TrimSpace(fs.text["host"])
	port := strings.TrimSpace(fs.text["port"])
	trans := strings.ToUpper(strings.TrimSpace(fs.text["transport"]))
	maxEv := strings.TrimSpace(fs.text["max_events"])

	box := ui.Column(c.Key("recv-endpoint")).FillWidth().Shrink(0).Background(o.Bezel).Border(1, ui.Hex("#101114")).Radius(5).Padding(10, 12)
	switch {
	case errTxt != "":
		box.BorderColor(o.Err)
	case running:
		box.BorderColor(o.OkBright)
	}
	box.Children(func() {
		// 顶部：标题 + 状态徽标
		ui.Row(c.Key("recv-ep-top")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "LISTEN ENDPOINT · 生效监听端点").FontSize(10).Font(o.Mono).TextColor(ui.Hex("#8C919B")).Grow(1).SingleLine()
			// 状态徽标
			stateTxt := "STANDBY 待机"
			stateBg, stateFg, ledCol := ui.Hex("#2A2E35"), ui.Hex("#8C919B"), ui.Hex("#6C717B")
			switch {
			case errTxt != "":
				stateTxt = "CONFIG ERROR"
				stateBg, stateFg, ledCol = o.ErrSoft, ui.Hex("#FF8A7A"), o.Err
			case running:
				stateTxt = "LISTENING 监听中"
				stateBg, stateFg, ledCol = ui.Hex("#1E3A2C"), o.OkBright, o.OkBright
			}
			ui.Row(c.Key("recv-ep-state")).Padding(2, 7).Radius(3).Background(stateBg).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
				ui.Box(c.Key("recv-ep-led")).Size(6, 6).Radius(3).Background(ledCol)
				ui.Text(c, stateTxt).FontSize(9.5).Font(o.Mono).FontWeight(700).TextColor(stateFg).SingleLine()
			})
		})

		// 主读数：host:port
		addrTxt := host + ":" + port
		if host == "" {
			addrTxt = ":" + port
		}
		if errTxt != "" {
			ui.Text(c, "— 配置有误 —").FontSize(19).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FF8A7A")).SingleLine()
			ui.Text(c, errTxt).FontSize(11).Font(o.Mono).TextColor(ui.Hex("#FF8A7A")).SingleLine()
		} else {
			if running && addr != "" {
				addrTxt = addr
			}
			ui.Text(c, recvShort(addrTxt, 26)).FontSize(25).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			metaTxt := fmt.Sprintf("%s · 内存保留 %s 条", trans, maxEv)
			metaCol := ui.Hex("#B7BCC4")
			if running {
				metaTxt = fmt.Sprintf("%s · 正在监听", trans)
				metaCol = o.OkBright
			}
			ui.Text(c, metaTxt).FontSize(11).Font(o.Mono).TextColor(metaCol).SingleLine()
		}

		// 底部说明条
		ui.Row(c.Key("recv-ep-foot")).FillWidth().Margin(8, 0, 0, 0).Padding(6, 0).BorderWidth(1, 0, 0, 0).
			BorderColor(ui.Hex("#2A2E35")).AlignItems(ui.Center).Gap(8).Children(func() {
			left := "未监听"
			if running {
				left = fmt.Sprintf("运行中 · 已接收 %d 条", st.stats.Total)
			}
			right := "0.0.0.0 = 接收所有网卡"
			if host == "127.0.0.1" {
				right = "127.0.0.1 = 仅本机回环"
			}
			ui.Text(c, left).FontSize(10).Font(o.Mono).TextColor(ui.Hex("#B7BCC4")).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, right).FontSize(10).Font(o.Mono).TextColor(ui.Hex("#B7BCC4")).SingleLine()
		})
	})
}

// ---------- 右栏：实时报文 ----------

func (a *App) recvCapturePlate(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, fs *formState, form *tool.FormSpec, running bool) {
	msgs := st.msgs
	total := len(msgs)
	parsed, failed := st.stats.Parsed, st.stats.Failed
	if total == 0 && st.stats.Total > 0 {
		// 统计已收到但快照尚未刷新时，以统计为准展示计数
		total = st.stats.Total
	}
	if parsed+failed == 0 && total > 0 {
		// 兜底
		parsed = st.stats.Parsed
	}
	// 统计口径：优先使用快照 msgs 的条数（与列表一致）
	if len(msgs) > 0 {
		total = len(msgs)
		parsed, failed = 0, 0
		for _, m := range msgs {
			if m.Parsed {
				parsed++
			} else {
				failed++
			}
		}
	} else if st.stats.Total == 0 {
		total, parsed, failed = 0, 0, 0
	}

	ui.Column(c.Key("recv-cap")).Grow(1).FillHeight().MinWidth(0).Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 面板头
		liveTxt := "STANDBY"
		if running {
			liveTxt = "LISTENING"
		}
		ui.Row(c.Key("recv-cap-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "02").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "实时报文").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "CAPTURE · STREAM").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("%d 条 · %s", total, liveTxt)).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})

		// 主体（遥测 + 工具条 + 列表 + 详情）
		ui.Column(c.Key("recv-cap-bd")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Padding(10, 12).Gap(9).Children(func() {
			a.recvTelemetry(c, o, st, msgs, total, parsed, failed, running, fs)
			filtered := recvFilterMsgs(msgs, st.filterText, st.filterSev)
			a.recvToolbar(c, o, st, msgs)
			a.recvMsgTable(c, o, st, msgs, filtered, strings.TrimSpace(fs.text["port"]))
			a.recvDetailBox(c, o, st, msgs)
		})

		// 底部动作条（合并动作 + 提示）
		a.recvFooter(c, o, t, ts, st, fs, form, running)
	})
}

// recvTelemetry 读数屏 + 级别分布。
func (a *App) recvTelemetry(c *ui.Context, o opsPalette, st *recvUIState, msgs []syseng.RecvMsg, total, parsed, failed int, running bool, fs *formState) {
	ui.Row(c.Key("recv-telemetry")).FillWidth().Shrink(0).Gap(10).Children(func() {
		// 总数读数屏
		ui.Column(c.Key("recv-tally")).Width(246).Shrink(0).Background(o.Bezel).Border(1, ui.Hex("#101114")).Radius(5).Padding(9, 12).Gap(0).Children(func() {
			ui.Text(c, "RECEIVED · 已接收").FontSize(10).Font(o.Mono).TextColor(ui.Hex("#8C919B")).SingleLine()
			ui.Text(c, strconv.Itoa(total)).FontSize(32).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			rate := 0
			if running {
				rate = int(st.rateVal + 0.5)
			}
			ui.Row(c.Key("recv-tally-sub")).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Text(c, "可解析").FontSize(10.5).Font(o.Mono).TextColor(ui.Hex("#B7BCC4")).SingleLine()
				ui.Text(c, strconv.Itoa(parsed)).FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				ui.Text(c, "·").FontSize(10.5).Font(o.Mono).TextColor(ui.Hex("#4A4F59")).SingleLine()
				ui.Text(c, "未解析").FontSize(10.5).Font(o.Mono).TextColor(ui.Hex("#B7BCC4")).SingleLine()
				ui.Text(c, strconv.Itoa(failed)).FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				ui.Text(c, "·").FontSize(10.5).Font(o.Mono).TextColor(ui.Hex("#4A4F59")).SingleLine()
				ui.Text(c, "速率").FontSize(10.5).Font(o.Mono).TextColor(ui.Hex("#B7BCC4")).SingleLine()
				ui.Text(c, strconv.Itoa(rate)+"/s").FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			})
		})

		// 级别分布
		cnt := recvCountSevs(msgs)
		distColors := map[string]ui.Color{
			"err": ui.Hex("#D13B2B"), "warn": ui.Hex("#D9822B"), "info": ui.Hex("#2E9E6B"),
			"debug": ui.Hex("#9AA0A6"), "unp": ui.Hex("#C9A227"),
		}
		distNames := []struct{ key, name string }{
			{"err", "err 及以上"}, {"warn", "warning"}, {"info", "info / notice"}, {"debug", "debug"}, {"unp", "未解析"},
		}
		ui.Column(c.Key("recv-dist")).Grow(1).MinWidth(0).Background(o.Card).Border(1, o.Line).Radius(5).Padding(8, 12).Gap(5).Children(func() {
			ui.Row(c.Key("recv-dist-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "级别分布 SEVERITY").FontSize(10).Font(o.Mono).TextColor(o.Ink3).Grow(1).SingleLine()
				meta := "等待报文"
				if total > 0 {
					worst := "—"
					worstSev := 99
					for _, m := range msgs {
						if m.Parsed && m.Severity < worstSev {
							worstSev = m.Severity
							worst = syseng.SeverityName(m.Severity)
						}
					}
					meta = fmt.Sprintf("共 %d 条 · 最严重 %s", total, worst)
				}
				ui.Text(c, meta).FontSize(11).TextColor(o.Ink2).SingleLine()
			})

			// 分布条
			ui.Row(c.Key("recv-dist-bar")).FillWidth().Height(6).Background(o.Plate2).Radius(3).Gap(1).Children(func() {
				if total == 0 {
					ui.Box(c).Grow(1).Height(6).Background(o.Plate2)
					return
				}
				for _, g := range []struct {
					k string
					n int
				}{{"err", cnt.High}, {"warn", cnt.Warn}, {"info", cnt.Info}, {"debug", cnt.Debug}, {"unp", cnt.Unp}} {
					if g.n <= 0 {
						continue
					}
					ui.Box(c).Grow(float32(g.n)).Height(6).Background(distColors[g.k])
				}
			})

			// 图例
			ui.Row(c.Key("recv-dist-legend")).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				if total == 0 {
					ui.Text(c, "暂无报文 · 启动监听后自动统计").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					return
				}
				counts := map[string]int{"err": cnt.High, "warn": cnt.Warn, "info": cnt.Info, "debug": cnt.Debug, "unp": cnt.Unp}
				for _, dn := range distNames {
					if counts[dn.key] <= 0 {
						continue
					}
					ui.Row(c.Key("recv-lg-" + dn.key)).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
						ui.Box(c.Key("recv-lg-sw-"+dn.key)).Size(7, 7).Radius(2).Background(distColors[dn.key])
						ui.Text(c, dn.name).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).SingleLine()
						ui.Text(c, strconv.Itoa(counts[dn.key])).FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(o.Ink).SingleLine()
					})
				}
			})

			ui.Box(c).Grow(1)

			// 运行时长 / 启动于 / 内存保留
			ui.Row(c.Key("recv-dist-foot")).FillWidth().AlignItems(ui.Center).Gap(14).BorderWidth(1, 0, 0, 0).BorderColor(o.Dashed).Padding(4, 0).Children(func() {
				uptime := "00:00:00"
				startTxt := "—"
				if running && st.stats.StartedAt != "" {
					if ts, err := time.Parse(time.RFC3339, st.stats.StartedAt); err == nil {
						uptime = recvDur(time.Since(ts).Seconds())
						startTxt = ts.Format("15:04:05")
					}
				}
				recvKV(c, o, "运行时长", uptime)
				recvKV(c, o, "启动于", startTxt)
				maxTxt := strings.TrimSpace(fs.text["max_events"])
				if maxTxt == "" {
					maxTxt = "—"
				}
				recvKV(c, o, "内存保留", maxTxt+" 条")
			})
		})
	})
}

func recvKV(c *ui.Context, o opsPalette, label, val string) {
	ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(10.5).TextColor(o.Ink3).SingleLine()
		ui.Text(c, val).FontSize(10.5).Font(o.Mono).FontWeight(600).TextColor(o.Ink2).SingleLine()
	})
}

// recvToolbar 筛选工具条：搜索框 + 级别 chips + 自动滚屏开关。
func (a *App) recvToolbar(c *ui.Context, o opsPalette, st *recvUIState, msgs []syseng.RecvMsg) {
	cnt := recvCountSevs(msgs)
	ui.Row(c.Key("recv-toolbar")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
		// 搜索框
		orig := st.filterText
		val := orig
		in := ui.TextInput(c.Key("recv-search"), &val).Width(214).Height(29).FontSize(12).Padding(3, 8).Radius(4).
			Background(o.Card).Border(1, o.Line2).Placeholder("筛选内容 / 主机 / 标签 / 对端…")
		if val != orig {
			st.filterText = val
		}
		_ = in

		// 级别 chips
		group := func() string { return st.filterSev }()
		ui.Row(c.Key("recv-sevchips")).AlignItems(ui.Center).Gap(4).Children(func() {
			items := []struct {
				val, label string
				n          int
			}{
				{"", "全部", cnt.All}, {"high", "err+", cnt.High}, {"warn", "warning", cnt.Warn},
				{"info", "info", cnt.Info}, {"debug", "debug", cnt.Debug}, {"unparsed", "未解析", cnt.Unp},
			}
			for _, it := range items {
				it := it
				active := group == it.val || (group == "all" && it.val == "")
				b := ui.ButtonBase(c.Key("recv-sevchip-"+it.val)).Height(25).Padding(0, 7).Radius(3).AlignItems(ui.Center).Shrink(0)
				if active {
					b.Background(o.Ink).Border(1, o.Ink).TextColor(o.Card)
				} else {
					b.Background(o.Card).Border(1, o.Line).TextColor(o.Ink2)
					if b.Hovered() {
						b.BorderColor(o.Line2)
						b.TextColor(o.Ink)
					}
				}
				b.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						w := 500
						if active {
							w = 600
						}
						ui.Text(c, it.label).FontSize(11).FontWeight(w).SingleLine()
						ui.Text(c, strconv.Itoa(it.n)).FontSize(10).Font(o.Mono).FontWeight(700).SingleLine()
					})
				})
				if b.Clicked() {
					st.filterSev = it.val
				}
			}
		})

		ui.Box(c).Grow(1)
		a.recvAutoScrollSwitch(c, o, "recv-autoscroll", "自动滚屏", st.autoScroll, func(v bool) {
			st.autoScroll = v
		})
	})
}

// recvAutoScrollSwitch 自动滚屏开关（29×16 胶囊）。
func (a *App) recvAutoScrollSwitch(c *ui.Context, o opsPalette, key, label string, on bool, set func(bool)) {
	b := ui.ButtonBase(c.Key(key)).Padding(2, 3).Radius(4).AlignItems(ui.Center).Gap(6).Shrink(0).Background(ui.Transparent)
	if b.Hovered() {
		b.Background(o.Plate2)
	}
	b.Children(func() {
		track := ui.Box(c.Key(key+"-track")).Width(29).Height(16).Radius(8).AlignItems(ui.Center).Padding(0, 2)
		if on {
			track.Background(o.Ok).Justify(ui.End)
		} else {
			track.Background(o.Line2).Justify(ui.Start)
		}
		track.Children(func() {
			ui.Box(c.Key(key+"-knob")).Size(12, 12).Radius(6).Background(ui.Hex("#FFFFFF"))
		})
		ui.Text(c, label).FontSize(11).TextColor(o.Ink2).SingleLine()
	})
	if b.Clicked() {
		set(!on)
	}
}

// ---------- 报文列表 ----------

func (a *App) recvMsgTable(c *ui.Context, o opsPalette, st *recvUIState, all, filtered []syseng.RecvMsg, port string) {
	ui.Column(c.Key("recv-table")).Grow(1).FillWidth().MinHeight(120).Shrink(1).Background(o.Card).Border(1, o.Line).Radius(5).Children(func() {
		// 表头
		ui.Row(c.Key("recv-thead")).Height(30).FillWidth().Shrink(0).Padding(0, 12).AlignItems(ui.Center).
			Background(o.Plate2).BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			recvColHeader(c, o, "#", 48)
			recvColHeader(c, o, "接收时间", 92)
			recvColHeader(c, o, "对端", 120)
			recvColHeader(c, o, "主机", 100)
			recvColHeader(c, o, "级别", 78)
			recvColHeader(c, o, "标签", 100)
			ui.Text(c, "内容").FontSize(10.5).FontWeight(600).TextColor(o.Ink3).Grow(1).SingleLine()
		})

		// 列表体
		if len(all) == 0 {
			if port == "" {
				port = "1514"
			}
			ui.Column(c.Key("recv-empty")).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(24, 20).Gap(4).Children(func() {
				ui.Text(c, "等待报文…").FontSize(12.5).FontWeight(600).TextColor(o.Ink2).SingleLine()
				ui.Text(c, "启动监听后，发送端发来的 syslog 会实时出现在这里。").FontSize(12).TextColor(o.Ink3).SingleLine()
				ui.Text(c, "可以配合「Syslog 发送」把目标指向本机 127.0.0.1:"+port+" 发一条试试。").FontSize(12).TextColor(o.Ink3).SingleLine()
			})
			return
		}
		if len(filtered) == 0 {
			ui.Column(c.Key("recv-nomatch")).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(24, 16).Children(func() {
				ui.Text(c, "没有符合筛选条件的报文").FontSize(12).TextColor(o.Ink3).SingleLine()
			})
			return
		}
		st.msgList.FollowEnd = st.autoScroll
		st.msgList.Key = func(i int) any { return filtered[i].Seq }
		ui.List(c.Key("recv-msg-list"), &st.msgList, len(filtered), func(i int) {
			m := filtered[i]
			sel := m.Seq == st.selSeq
			bg := ui.Transparent
			if sel {
				bg = o.AccentSoft
			}
			row := ui.ButtonBase(c.Key(fmt.Sprintf("recv-msg-%d", m.Seq))).FillWidth().Height(34).Shrink(0).
				Padding(0, 12).Radius(0).Background(bg).BorderWidth(0, 0, 1, 0).BorderColor(o.Line).
				AlignItems(ui.Center)
			if !sel && row.Hovered() {
				row.Background(o.Plate)
			}
			row.Children(func() {
				seqCol := o.Ink3
				if sel {
					seqCol = o.Accent
				}
				ui.Text(c, fmt.Sprintf("#%d", m.Seq)).FontSize(10.5).Font(o.Mono).FontWeight(700).TextColor(seqCol).Width(48).SingleLine()
				ui.Text(c, recvFmtTime(m.Received)).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).Width(92).SingleLine()
				ui.Text(c, m.Peer).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).Width(120).SingleLine()
				host := m.Host
				if host == "" {
					host = "—"
				}
				ui.Text(c, host).FontSize(12).FontWeight(600).TextColor(o.Ink).Width(100).SingleLine()
				// 级别徽标
				ui.Box(c.Key(fmt.Sprintf("recv-sev-%d", m.Seq))).Width(78).AlignItems(ui.Start).Children(func() {
					recvSevBadge(c, o, m)
				})
				tag := m.Tag
				if tag == "" {
					tag = "—"
				}
				ui.Text(c, tag).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).Width(100).SingleLine()
				contentCol := o.Ink2
				if !m.Parsed {
					contentCol = o.Warn
				}
				ui.Text(c, recvSnippet(m)).FontSize(11.5).Font(o.Mono).TextColor(contentCol).Grow(1).SingleLine()
			})
			if row.Clicked() {
				st.selSeq = m.Seq
			}
		}).Grow(1).FillWidth()
	})
}

func recvColHeader(c *ui.Context, o opsPalette, label string, w float32) {
	ui.Text(c, label).FontSize(10.5).FontWeight(600).TextColor(o.Ink3).Width(w).SingleLine()
}

// recvSevBadge 级别徽标（err 红 / warn 琥珀 / info 绿 / debug 灰 / 未解析虚线）。
func recvSevBadge(c *ui.Context, o opsPalette, m syseng.RecvMsg) {
	label := recvSevLabel(m)
	group := recvSevGroup(m)
	var bg, fg ui.Color
	switch group {
	case "err":
		bg, fg = o.ErrSoft, o.Err
	case "warn":
		bg, fg = o.WarnSoft, o.Warn
	case "info":
		bg, fg = o.OkSoft, o.Ok
	case "unp":
		bg, fg = o.Plate2, o.Ink2
	default:
		bg, fg = o.Plate2, o.Ink3
	}
	b := ui.Box(c).Padding(1.5, 7).Radius(3).Background(bg).Shrink(0)
	if group == "unp" {
		b.Border(1, o.Line2).BorderStyle(ui.BorderDashed)
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(fg).SingleLine()
	})
}

// ---------- 选中报文详情 ----------

func (a *App) recvDetailBox(c *ui.Context, o opsPalette, st *recvUIState, msgs []syseng.RecvMsg) {
	box := ui.Column(c.Key("recv-detail")).FillWidth().Height(188).Shrink(0).Background(o.Card).Border(1, o.Line).Radius(5)
	var sel *syseng.RecvMsg
	for i := range msgs {
		if msgs[i].Seq == st.selSeq {
			m := msgs[i]
			sel = &m
			break
		}
	}
	if sel == nil {
		box.AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			txt := "收到报文后，这里会显示字段解析与原始内容"
			if len(msgs) > 0 {
				txt = "点选上方任意一条报文，查看字段解析与已接收原文"
			}
			ui.Text(c, txt).FontSize(12).TextColor(o.Ink3).SingleLine()
		})
		return
	}
	m := *sel
	h := recvParseHead(m.Raw)
	parsed := m.Parsed
	if parsed && !h.OK {
		// 兜底：用 RecvMsg 字段补齐（无 pri 时由 facility/severity 还原）
		pri := m.Facility*8 + m.Severity
		if m.Facility < 0 || m.Severity < 0 {
			pri = 0
		}
		h = recvHead{Fmt: recvFmtLabel(m), OK: true, Pri: pri, Ver: "1", Ts: m.Ts, Host: m.Host, App: m.Tag, Msg: m.Content}
	}

	box.Padding(9, 11).Gap(7).Children(func() {
		fmtLabel := recvFmtLabel(m)
		// 头行：序号徽标 + 格式徽标 + 级别徽标 + meta + 复制原文
		ui.Row(c.Key("recv-detail-hd")).FillWidth().AlignItems(ui.Center).Gap(7).Shrink(0).Children(func() {
			ui.Box(c.Key("recv-detail-seq")).Padding(1.5, 6).Radius(3).Background(o.AccentSoft).
				Border(1, o.Accent.Alpha(0.28)).Shrink(0).Children(func() {
				ui.Text(c, fmt.Sprintf("#%d", m.Seq)).FontSize(11).Font(o.Mono).FontWeight(700).TextColor(o.Accent).SingleLine()
			})
			pillBg, pillFg := o.Bezel, o.BezelInk
			if !parsed {
				pillBg, pillFg = o.WarnSoft, o.Warn
			}
			ui.Box(c.Key("recv-detail-fmt")).Padding(1.5, 7).Radius(3).Background(pillBg).Shrink(0).Children(func() {
				ui.Text(c, fmtLabel).FontSize(10).Font(o.Mono).FontWeight(700).TextColor(pillFg).SingleLine()
			})
			if parsed {
				recvSevBadge(c, o, m)
			}
			ui.Text(c, fmt.Sprintf("对端 %s · 接收 %s · %d 字节", m.Peer, recvFmtTime(m.Received), len(m.Raw))).
				FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).Grow(1).SingleLine()
			if opsBtn(c, o, "recv-copy-raw", "复制原文", a.sendFlashKind("recv|recv-copy-raw", opsBtnCard), true, false).Clicked() {
				c.Services().WriteClipboard(m.Raw)
				a.flashBtn("recv|recv-copy-raw", true)
			}
		})

		if parsed && h.OK {
			a.recvStructBar(c, o, m, h, fmtLabel)
			a.recvMetaInline(c, o, m, h)
		} else {
			ui.Row(c.Key("recv-unp-note")).FillWidth().Shrink(0).Background(o.WarnSoft).Border(1, o.Warn.Alpha(0.35)).
				Radius(4).Padding(4, 8).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "未能解析为标准 Syslog 头（缺少 <PRI> 或格式不符），保留原文供核对。").
					FontSize(11).TextColor(o.Warn).SingleLine()
			})
		}

		// 原始报文框（深色）
		ui.Row(c.Key("recv-raw-wrap")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Background(o.Bezel).Radius(4).AlignItems(ui.Stretch).Children(func() {
			barCol := o.OkBright
			if !parsed {
				barCol = o.Warn
			}
			ui.Box(c.Key("recv-raw-bar")).Width(3).Background(barCol)
			ui.Scroll(c.Key("recv-raw-scroll")).Grow(1).FillHeight().Padding(6, 10).Children(func() {
				ui.Column(c.Key("recv-raw-col")).FillWidth().Gap(3).Children(func() {
					ui.Text(c, fmt.Sprintf("RAW · 已接收原文 · %d 字节", len(m.Raw))).FontSize(9.5).Font(o.Mono).
						TextColor(ui.Hex("#8C919B")).SingleLine()
					ui.Text(c, m.Raw).FontSize(11).Font(o.Mono).TextColor(ui.Hex("#D6D9DF")).Wrap()
				})
			})
		})
	})
}

// recvTok 结构色条里的一个小字段块（等宽 · 小字段名 + 值）。
func recvTok(c *ui.Context, o opsPalette, key, k, v string, fg, bg ui.Color, border ui.Color) {
	b := ui.Box(c.Key(key)).Padding(0, 6).Radius(3).Background(bg).Shrink(0)
	if border.A > 0 {
		b.Border(1, border)
	}
	b.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, k).FontSize(9).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Text(c, v).FontSize(10.5).Font(o.Mono).FontWeight(600).TextColor(fg).SingleLine()
		})
	})
}

// recvStructBar 字段结构色条（PRI / VER / TS / HOST / APP / PID / MSGID / SD / MSG）。
func (a *App) recvStructBar(c *ui.Context, o opsPalette, m syseng.RecvMsg, h recvHead, fmtLabel string) {
	ui.Row(c.Key("recv-struct")).FillWidth().Shrink(0).Background(o.Plate2).Border(1, o.Line).Radius(4).
		Padding(5, 8).Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
		recvTok(c, o, "recv-tok-pri", "PRI", fmt.Sprintf("<%d>", h.Pri), o.Accent, o.AccentSoft, ui.Transparent)
		if fmtLabel == "RFC 5424" {
			recvTok(c, o, "recv-tok-ver", "VER", h.Ver, o.Ink2, o.Card, o.Line)
			recvTok(c, o, "recv-tok-ts", "TS", recvShort(h.Ts, 28), o.Ink2, o.Card, o.Line)
			recvTok(c, o, "recv-tok-host", "HOST", recvShort(h.Host, 20), o.Ok, o.OkSoft, ui.Transparent)
			recvTok(c, o, "recv-tok-app", "APP", recvShort(h.App, 18), o.Warn, o.WarnSoft, ui.Transparent)
			recvTok(c, o, "recv-tok-pid", "PID", recvShort(h.Pid, 12), o.Ink2, o.Card, o.Line)
			recvTok(c, o, "recv-tok-msgid", "MSGID", recvShort(h.Msgid, 14), o.Ink2, o.Card, o.Line)
			recvTok(c, o, "recv-tok-sd", "SD", recvShort(h.SD, 30), o.Ink2, o.Card, o.Line)
			recvTok(c, o, "recv-tok-msg", "MSG", recvShort(h.Msg, 48), o.Ink, o.Card, o.Line)
			return
		}
		recvTok(c, o, "recv-tok-ts", "TS", recvShort(h.Ts, 22), o.Ink2, o.Card, o.Line)
		recvTok(c, o, "recv-tok-host", "HOST", recvShort(h.Host, 20), o.Ok, o.OkSoft, ui.Transparent)
		tag := h.App
		if h.Pid != "" {
			tag += "[" + h.Pid + "]"
		}
		recvTok(c, o, "recv-tok-app", "TAG", recvShort(tag, 20), o.Warn, o.WarnSoft, ui.Transparent)
		recvTok(c, o, "recv-tok-msg", "MSG", recvShort(h.Msg, 48), o.Ink, o.Card, o.Line)
	})
}

// recvMetaInline 字段说明行（PRI 含义 / HOST / TAG / PID / MSGID / 时间）。
func (a *App) recvMetaInline(c *ui.Context, o opsPalette, m syseng.RecvMsg, h recvHead) {
	ui.Row(c.Key("recv-metainline")).FillWidth().Shrink(0).Background(o.Plate2).Border(1, o.Line).Radius(4).
		Padding(4, 8).AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
		item := func(k, v string) {
			ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
				ui.Text(c, k).FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Text(c, v).FontSize(10.5).Font(o.Mono).FontWeight(600).TextColor(o.Ink).SingleLine()
			})
		}
		item("PRI", fmt.Sprintf("%d（%s / %s）", h.Pri, syseng.FacilityName(m.Facility), syseng.SeverityName(m.Severity)))
		item("HOST", recvShort(h.Host, 24))
		item("TAG", recvShort(h.App, 20))
		if h.Pid != "" && h.Pid != "-" {
			item("PID", h.Pid)
		}
		if h.Msgid != "" && h.Msgid != "-" {
			item("MSGID", h.Msgid)
		}
		if h.Ts != "" {
			item("时间", recvShort(h.Ts, 32))
		}
	})
}

// ---------- 底部动作条 ----------

func (a *App) recvFooter(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, fs *formState, form *tool.FormSpec, running bool) {
	st.syncDirty(fs)
	actions := t.Actions()
	actByID := func(id string) *tool.Action { return findAction(actions, id) }

	// 左侧动作（清空 / 导出）与右侧动作的按钮高亮统一走 actFlash（成功绿 / 失败红）。
	flashKind := func(actionID string, base opsBtnKind) opsBtnKind {
		if ok, active := a.actFlash(ts.id, actionID, ""); active {
			if ok {
				return opsBtnOk
			}
			return opsBtnErr
		}
		return base
	}

	ui.Row(c.Key("recv-footer")).FillWidth().Shrink(0).Padding(9, 12).BorderWidth(1, 0, 0, 0).BorderColor(o.Line).
		AlignItems(ui.Center).Gap(7).Children(func() {
		total := len(st.msgs)
		if total == 0 && st.stats.Total > 0 {
			total = st.stats.Total
		}

		// 清空已接收
		if actByID("clear") != nil {
			btn := opsBtn(c, o, "recv-act-clear", "清空已接收", flashKind("clear", opsBtnGhost), true, total == 0 || ts.running["clear"] != nil)
			if btn.Clicked() && ts.running["clear"] == nil {
				st.selSeq = 0
				ts.pendingRow = ""
				a.startAction(ts, t, actByID("clear"), fs.params())
			}
		}
		// 导出 CSV / JSON
		for _, ex := range []struct {
			id    string
			label string
		}{{"export_csv", "导出 CSV"}, {"export_json", "导出 JSON"}} {
			ex := ex
			if actByID(ex.id) == nil {
				continue
			}
			busy := ts.running[ex.id] != nil
			btn := opsBtn(c, o, "recv-act-"+ex.id, ex.label, flashKind(ex.id, opsBtnCard), true, total == 0 || busy)
			if btn.Clicked() && total > 0 && !busy {
				ts.pendingRow = ""
				a.startAction(ts, t, actByID(ex.id), fs.params())
			}
		}

		// 说明位：错误 / 临时提示 / 运行状态
		errTxt := recvCfgErr(fs)
		hint := ""
		hintCol := o.Ink3
		switch {
		case st.footNote != "" && time.Since(st.footNoteAt) < recvFootNoteDur:
			hint, hintCol = st.footNote, o.Err
		case errTxt != "":
			hint, hintCol = errTxt, o.Err
		case running:
			disp := strings.TrimSpace(fs.text["host"]) + ":" + strings.TrimSpace(fs.text["port"])
			if _, addr := recvLive(ts, t); addr != "" {
				disp = addr
			}
			hint = fmt.Sprintf("正在监听 %s / %s · 已接收 %d 条", disp, strings.ToUpper(strings.TrimSpace(fs.text["transport"])), total)
		default:
			hint = fmt.Sprintf("当前未监听；点击「启动监听」开始接收（目标指向 %s:%s）",
				strings.TrimSpace(fs.text["host"]), strings.TrimSpace(fs.text["port"]))
		}
		ui.Text(c, hint).FontSize(11).TextColor(hintCol).SingleLine().Grow(1)

		// 启动监听（主按钮）
		if act := actByID("start"); act != nil {
			starting := ts.running["start"] != nil
			label := "启动监听"
			if running || starting {
				label = "监听中…"
			}
			kind := flashKind("start", opsBtnPrimary)
			btn := opsBtn(c, o, "recv-act-start", label, kind, false, running || starting || errTxt != "")
			if btn.Clicked() && !running && !starting && errTxt == "" {
				st.activeProfile = strings.TrimSpace(st.savedName)
				ts.pendingRow = ""
				a.startAction(ts, t, act, fs.params())
			}
		}
		// 停止
		if act := actByID("stop"); act != nil {
			stopping := ts.running["stop"] != nil
			btn := opsBtn(c, o, "recv-act-stop", "停止", flashKind("stop", opsBtnDanger), true, !running || stopping)
			if btn.Clicked() && running && !stopping {
				a.recvStopProfile(t, ts, st, "")
			}
		}
		// 保存配置档（dirty 时高亮）
		if act := actByID("save_profile"); act != nil {
			kind := flashKind("save_profile", opsBtnCard)
			if kind == opsBtnCard && st.dirty {
				kind = opsBtnDirty
			}
			busy := ts.running["save_profile"] != nil
			btn := opsBtn(c, o, "recv-act-save_profile", "保存配置档", kind, true, busy)
			if st.dirty && !busy {
				btn.Tooltip("配置有未保存的修改，点此保存配置档")
			}
			if btn.Clicked() && !busy {
				params := fs.params()
				if old := strings.TrimSpace(st.savedName); old != "" && old != strings.TrimSpace(fs.text["name"]) {
					params["_old_name"] = old
				}
				ts.pendingRow = ""
				a.startAction(ts, t, act, params)
			}
		}
		// 删除配置档
		if act := actByID("delete_profile"); act != nil {
			busy := ts.running["delete_profile"] != nil
			btn := opsBtn(c, o, "recv-act-delete_profile", "删除配置档", flashKind("delete_profile", opsBtnDanger), true, busy)
			if btn.Clicked() && !busy {
				a.recvDeleteProfile(t, ts, st, "")
			}
		}
		// 接收日志（展开 / 收起底部日志细栏）
		if opsBtn(c, o, "recv-act-log", "接收日志", opsBtnCard, true, false).Clicked() {
			st.logOpen = !st.logOpen
		}
	})
}

// ---------- 配置档列表视图 ----------

func (a *App) recvProfilesView(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, page tool.Page, running bool) {
	pv := findProfilesView(page.Views)
	if pv == nil || pv.Profiles == nil {
		return
	}
	a.recvRefreshProfileList(st, pv)
	entries := st.profEntriesF
	spec := pv.Profiles

	ui.Column(c.Key("recv-profiles")).Grow(1).FillWidth().FillHeight().MinHeight(0).Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 工具条：标题 + 计数 + 过滤 + 新建配置
		ui.Row(c.Key("recv-prof-tb")).FillWidth().Height(50).Shrink(0).Padding(0, 16).AlignItems(ui.Center).Gap(10).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "配置档").FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, fmt.Sprintf("%d 个", len(entries))).FontSize(11).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			f := st.profFilter
			in := ui.TextInput(c.Key("recv-prof-search"), &f).Width(270).Height(31).FontSize(12).Padding(3, 10).Radius(5).
				Background(o.Card).Border(1, o.Line2).Placeholder("按名称 / 监听端点过滤…")
			_ = in
			if f != st.profFilter {
				st.profFilter = f
				st.profLoadedF = false
			}
			if opsBtn(c, o, "recv-prof-new", spec.NewLabel, opsBtnPrimary, false, false).Clicked() {
				a.newDetail(ts, t)
			}
		})

		// 表头
		ui.Row(c.Key("recv-prof-head")).FillWidth().Height(34).Shrink(0).Padding(0, 16).AlignItems(ui.Center).Gap(12).
			Background(o.Plate2).BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "配置名称").FontSize(11).FontWeight(600).TextColor(o.Ink3).Grow(1).SingleLine()
			ui.Text(c, "监听端点").FontSize(11).FontWeight(600).TextColor(o.Ink3).Width(200).SingleLine()
			ui.Text(c, "协议").FontSize(11).FontWeight(600).TextColor(o.Ink3).Width(90).SingleLine()
			ui.Text(c, "内存保留").FontSize(11).FontWeight(600).TextColor(o.Ink3).Width(110).SingleLine()
			ui.Text(c, "状态").FontSize(11).FontWeight(600).TextColor(o.Ink3).Width(110).SingleLine()
			ui.Box(c).Width(210).Children(func() {
				ui.Text(c, "操作").FontSize(11).FontWeight(600).TextColor(o.Ink3).SingleLine()
			})
		})

		// 列表体
		if len(entries) == 0 {
			txt := spec.Empty
			if strings.TrimSpace(st.profFilter) != "" {
				txt = "没有符合过滤条件的配置档"
			}
			if txt == "" {
				txt = "（暂无配置档；点击「新建配置」填写并保存）"
			}
			ui.Column(c.Key("recv-prof-empty")).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, txt).FontSize(12).TextColor(o.Ink3).SingleLine()
			})
		} else {
			st.profList.Key = func(i int) any { return entries[i].ID }
			ui.List(c.Key("recv-prof-list"), &st.profList, len(entries), func(i int) {
				entry := entries[i]
				a.recvProfileRow(c, o, t, ts, st, entry, running)
			}).Grow(1).FillWidth()
		}

		// 底部说明
		ui.Row(c.Key("recv-prof-foot")).FillWidth().Height(36).Shrink(0).Padding(0, 16).AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "保存配置档后，可在首页「最近配置」或这里一键载入 / 启动；点击任意一行可把它载入接收台。").
				FontSize(11).TextColor(o.Ink3).SingleLine()
		})
	})
}

// recvProfileRow 配置档表格的一行：名称（点击载入）/ 端点 / 协议 / 内存保留 / 状态 / 操作。
func (a *App) recvProfileRow(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *recvUIState, entry tool.ProfileEntry, running bool) {
	trans := ""
	retain := ""
	if len(entry.Meta) > 0 {
		trans = strings.ToUpper(entry.Meta[0])
	}
	if len(entry.Meta) > 1 {
		retain = strings.TrimPrefix(entry.Meta[1], "保留 ")
	}
	live := running && st.activeProfile == entry.ID

	ui.Row(c.Key("recv-prow-"+entry.ID)).FillWidth().Padding(10, 16).AlignItems(ui.Center).Gap(12).
		BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
		// 名称（点击整块载入接收台）
		nameBtn := ui.ButtonBase(c.Key("recv-pname-"+entry.ID)).Grow(1).Padding(0, 2).AlignItems(ui.Start).Justify(ui.Start).
			Background(ui.Transparent).Border(0, ui.Transparent)
		if nameBtn.Hovered() {
			nameBtn.TextColor(o.Accent)
		}
		nameBtn.Children(func() {
			ui.Column(c.Key("recv-pname-col-" + entry.ID)).FillWidth().Gap(2).Children(func() {
				ui.Text(c, entry.Title).FontSize(13).FontWeight(650).TextColor(o.Ink).SingleLine()
				sub := entry.Sub
				if trans != "" {
					sub += " · " + strings.ToLower(trans)
				}
				ui.Text(c, sub).FontSize(11).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			})
		})
		if nameBtn.Clicked() {
			a.recvLoadProfile(t, ts, st, entry.ID)
		}

		// 监听端点
		ui.Text(c, entry.Sub).FontSize(12).Font(o.Mono).TextColor(o.Ink2).Width(200).SingleLine()

		// 协议
		ui.Box(c.Key("recv-pproto-" + entry.ID)).Width(90).AlignItems(ui.Start).Children(func() {
			if trans != "" {
				ui.Box(c).Padding(1, 6).Radius(3).Background(o.Plate2).Border(1, o.Line).Shrink(0).Children(func() {
					ui.Text(c, trans).FontSize(10).Font(o.Mono).FontWeight(700).TextColor(o.Ink2).SingleLine()
				})
			}
		})

		// 内存保留
		retTxt := retain
		if retTxt == "" {
			retTxt = "—"
		}
		ui.Text(c, retTxt).FontSize(12).Font(o.Mono).TextColor(o.Ink2).Width(110).SingleLine()

		// 状态
		ui.Row(c.Key("recv-pstat-" + entry.ID)).Width(110).AlignItems(ui.Center).Gap(5).Children(func() {
			ledCol := o.Line2
			txtCol := o.Ink2
			txt := "待机"
			w := 500
			if live {
				ledCol, txtCol, txt, w = o.OkBright, o.Ok, "监听中", 600
			}
			ui.Box(c.Key("recv-pled-"+entry.ID)).Size(6, 6).Radius(3).Background(ledCol)
			ui.Text(c, txt).FontSize(11).FontWeight(w).TextColor(txtCol).SingleLine()
		})

		// 操作：启动 / 停止 / 删除
		ui.Row(c.Key("recv-pact-" + entry.ID)).Width(210).AlignItems(ui.Center).Justify(ui.End).Gap(6).Children(func() {
			flash := func(actionID string, base opsBtnKind) opsBtnKind {
				if ok, active := a.actFlash(ts.id, actionID, entry.ID); active {
					if ok {
						return opsBtnOk
					}
					return opsBtnErr
				}
				return base
			}
			if live {
				stopping := ts.running["stop"] != nil
				btn := opsBtn(c, o, "recv-pstop-"+entry.ID, "停止", flash("stop", opsBtnDanger), true, stopping)
				if btn.Clicked() && !stopping {
					a.recvStopProfile(t, ts, st, entry.ID)
				}
			} else {
				starting := ts.running["start"] != nil || ts.running["stop"] != nil
				btn := opsBtn(c, o, "recv-pstart-"+entry.ID, "启动", flash("start", opsBtnPrimary), true, starting)
				if btn.Clicked() && !starting {
					a.recvStartProfile(t, ts, st, entry.ID)
				}
			}
			busyDel := ts.running["delete_profile"] != nil
			del := opsBtn(c, o, "recv-pdel-"+entry.ID, "删除", flash("delete_profile", opsBtnDanger), true, busyDel)
			if del.Clicked() && !busyDel {
				a.recvDeleteProfile(t, ts, st, entry.ID)
			}
		})
	})
}

// recvStamp 生成导出文件名时间戳。
func recvStamp() string { return time.Now().Format("20060102_150405") }

// recvExportText 把文本写到 <项目根>/exports/<name>，返回写入路径。
func (a *App) recvExportText(name, content string) (string, error) {
	root := ""
	if a.core != nil {
		root = a.core.RootDir
	}
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("未配置项目根目录，无法导出")
	}
	dir := filepath.Join(root, "exports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建导出目录失败: %w", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("写入失败: %w", err)
	}
	return path, nil
}
