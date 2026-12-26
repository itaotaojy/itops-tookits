package ui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/model"
	"it-ops-tookits/internal/tool"
)

// 本文件实现「MIB 解析 · F 精密仪器」整页（与 design/ui-redesign/MIB-Parse-F-Instrument.html 对齐）：
// 01 输入源与解析（左栏）+ 02 结果工作台（右栏：OID 表格 / OID 树 + 节点详情折叠区 + 底部动作条）。
// 顶栏「解析台 / 历史任务」切换，右上角「Python 环境」弹层；文件明细 / 解析日志均为弹层，不改变整页布局。
// 数据读写仍走 mibparse 的只读方法 + 同一套 tool.Action（parse / cancel / export_* / delete_task）。

// mibInstrumentPage 是 MIB 解析「F 精密仪器」整页入口。
func (a *App) mibInstrumentPage(c *ui.Context, t tool.Tool, p appPalette) {
	o := opsPaletteFor(p.Dark)
	sendApplyTheme(c, o)

	d := t.Descriptor()
	ts := a.stateFor(t)
	st := a.mibState(ts)

	// 视图索引（插件 / 描述符可能变化）
	ts.pages = map[string][]tool.ViewSpec{}
	for _, pg := range d.Pages {
		ts.pages[pg.ID] = pg.Views
	}
	mt, ok := t.(*mibparse.Tool)
	if !ok {
		ui.Text(c, "MIB 解析工具不可用").FontSize(13).TextColor(o.Err)
		return
	}
	a.mibPrepare(mt, t, ts, st)
	a.mibEnsurePython(st)

	ui.Column(c.Key("mib-page")).Grow(1).FillHeight().Background(o.BG).Children(func() {
		a.mibTopbar(c, o, ts, st)
		ui.Column(c.Key("mib-workarea")).Grow(1).FillWidth().MinHeight(0).Shrink(1).Padding(12, 14).Children(func() {
			if st.tab == "history" {
				a.mibHistoryView(c, o, t, ts, st)
			} else {
				a.mibConsole(c, o, t, ts, st, mt)
			}
		})
	})

	a.mibModals(c, o, ts, st, mt)
}

// ---------- 顶栏 ----------

func (a *App) mibTopbar(c *ui.Context, o opsPalette, ts *toolState, st *mibUIState) {
	ui.Row(c.Key("mib-top")).FillWidth().Height(46).Shrink(0).Background(o.Plate).
		BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Padding(0, 14).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, "MIB 解析").FontSize(14).Bold().TextColor(o.Ink).SingleLine()
		ui.Text(c, "MIB PARSE · SMIv1 / SMIv2").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()

		// 解析台 / 历史任务
		ui.Row(c.Key("mib-seg")).Background(o.Plate2).Border(1, o.Line).Radius(6).Padding(2).Gap(2).AlignItems(ui.Center).Children(func() {
			a.sendSegTab(c, o, "mib-tab-console", "解析台", st.tab != "history", func() {
				st.tab = "console"
				st.deleteArmID = 0
			})
			a.sendSegTab(c, o, "mib-tab-history", fmt.Sprintf("历史任务 %d", len(st.tasks)), st.tab == "history", func() {
				st.tab = "history"
				st.deleteArmID = 0
			})
		})

		// 快速载入任务（与左/右栏同源，不重复配置任务条）
		if len(st.tasks) > 0 {
			opts := make([]string, 0, len(st.tasks)+1)
			opts = append(opts, "载入任务…")
			for _, tk := range st.tasks {
				opts = append(opts, fmt.Sprintf("#%d · %s", tk.ID, mibShortPath(tk.SourcePath, 26)))
			}
			cur := st.taskSel
			if cur == "" {
				cur = opts[0]
			}
			ui.Box(c.Key("mib-task-sel")).Width(190).Children(func() {
				ui.Select(c.Key("mib-task-select"), &cur, opts).FillWidth().FontSize(11.5)
			})
			if cur != st.taskSel {
				if cur != opts[0] {
					for i := range st.tasks {
						if fmt.Sprintf("#%d · %s", st.tasks[i].ID, mibShortPath(st.tasks[i].SourcePath, 26)) == cur {
							st.selectTask(&st.tasks[i])
							st.tab = "console"
							break
						}
					}
				}
				st.taskSel = ""
			}
		}

		ui.Box(c).Grow(1)

		// Python 环境（状态灯 + 弹层入口）
		pyOK := st.pyErr == ""
		pyBtn := ui.ButtonBase(c.Key("mib-py-btn")).Padding(4, 10).Radius(5).AlignItems(ui.Center).Gap(6).
			Background(o.Card).Border(1, o.Line2)
		if pyBtn.Hovered() {
			pyBtn.Background(o.Plate2)
			pyBtn.BorderColor(o.Ink3)
		}
		pyBtn.Children(func() {
			dot := o.OkBright
			if !pyOK {
				dot = o.Err
			}
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Text(c, "Python 环境").FontSize(11.5).FontWeight(600).TextColor(o.Ink).SingleLine()
		})
		if pyBtn.Clicked() {
			st.modal = "python"
		}
	})
}

// ---------- 双栏工作台 ----------

func (a *App) mibConsole(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState, mt *mibparse.Tool) {
	ui.Row(c.Key("mib-bench")).Grow(1).FillWidth().MinHeight(0).Gap(12).Children(func() {
		a.mibLeftPlate(c, o, t, ts, st)
		a.mibRightPlate(c, o, t, ts, st, mt)
	})
}

// ---------- 01 左栏：输入源与解析 ----------

func (a *App) mibLeftPlate(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState) {
	running := ts.running["parse"] != nil

	ui.Column(c.Key("mib-src")).Width(340).FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 面板头
		modeTag := "目录 DIR"
		if mibSrcMode(st.source) == "file" {
			modeTag = "文件 FILE"
		}
		ui.Row(c.Key("mib-src-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "01").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "输入源与解析").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "SOURCE · INGEST").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			ui.Box(c.Key("mib-mode-tag")).Padding(1.5, 6).Radius(3).Border(1, o.Line).
				Children(func() {
					ui.Text(c, modeTag).FontSize(9.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				})
		})

		ui.Column(c.Key("mib-src-bd")).Grow(1).FillWidth().Padding(12).Gap(10).Children(func() {
			// 目录 / 文件路径
			ui.Column(c.Key("mib-src-field")).FillWidth().Shrink(0).Gap(4).Children(func() {
				ui.Row(c.Key("mib-src-lab")).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "目录 / 文件路径").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					ui.Box(c).Grow(1)
					ui.Text(c, "source").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				})
				val := st.source
				in := ui.TextInput(c.Key("mib-src-in"), &val).Placeholder(`例如 D:\mibs\all_mibs`).FillWidth().FontSize(12.5).
					Padding(4, 8).Radius(5).Height(34).Background(o.Field).Border(1, o.Line2)
				if notice, ok, live := st.mibNoticeLive(time.Now()); live && !ok && strings.TrimSpace(st.source) == "" && !running {
					in.BorderColor(o.Err)
					_ = notice
				}
				if val != st.source {
					st.source = val
				}
				ui.Row(c.Key("mib-pick-row")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					if opsBtn(c, o, "mib-pick-dir", "选目录", opsBtnCard, true, running).Grow(1).Clicked() {
						a.mibPickSource(st, "dir")
					}
					if opsBtn(c, o, "mib-pick-file", "选文件", opsBtnCard, true, running).Grow(1).Clicked() {
						a.mibPickSource(st, "file")
					}
				})
			})

			// 最近解析过的路径
			if len(st.tasks) > 0 {
				opts := []string{"选择最近解析过的路径…"}
				seen := map[string]bool{}
				for _, tk := range st.tasks {
					if seen[tk.SourcePath] {
						continue
					}
					seen[tk.SourcePath] = true
					opts = append(opts, tk.SourcePath)
					if len(opts) >= 21 {
						break
					}
				}
				ui.Row(c.Key("mib-recent-row")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "最近").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
					cur := st.recentSel
					if cur == "" {
						cur = opts[0]
					}
					ui.Box(c.Key("mib-recent-box")).Grow(1).Children(func() {
						ui.Select(c.Key("mib-recent-select"), &cur, opts).FillWidth().FontSize(11)
					})
					if cur != st.recentSel {
						if cur != opts[0] {
							st.source = cur
							st.srcNotice = ""
						}
						st.recentSel = ""
					}
				})
			}

			// 离线解析开关
			ui.Column(c.Key("mib-offline-row")).FillWidth().Shrink(0).Gap(2).Children(func() {
				a.sendCheckToggle(c, o, "mib-offline", "离线解析（--no-http）", st.noHTTP, func(v bool) {
					st.noHTTP = v
				})
				ui.Text(c, "禁止网络下载依赖；缺失依赖直接记为文件失败，不访问外网").
					FontSize(10).TextColor(o.Ink3).Wrap()
			})

			// 解析状态卡
			a.mibSourceStatus(c, o, t, ts, st)

			// 动作行
			ui.Row(c.Key("mib-src-acts")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(7).Children(func() {
				if opsBtn(c, o, "mib-reparse", "重新解析当前源", opsBtnCard, true, false).Grow(1).Clicked() {
					if running {
						a.mibNotice(st, "已有解析任务正在运行", false)
					} else {
						a.mibStartParse(t, ts, st)
					}
				}
				if opsBtn(c, o, "mib-clear-src", "清空", opsBtnGhost, true, false).Clicked() {
					if running {
						a.mibNotice(st, "解析运行中，暂不清空源路径", false)
					} else {
						st.source = ""
						st.srcNotice = ""
					}
				}
			})

			// 当前任务读数
			a.mibReadoutBox(c, o, st)
		})
	})
}

// mibSourceStatus 左栏状态卡：运行中（不定长进度条 + 当前文件）/ 当前任务摘要 / 就地提示 / 就绪。
func (a *App) mibSourceStatus(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState) {
	running := ts.running["parse"] != nil
	now := time.Now()

	// 运行中：已处理 N 个文件（成功 X / 失败 Y）+ 当前文件名 + 不定长进度条
	if running {
		ui.Column(c.Key("mib-status")).FillWidth().Shrink(0).Background(o.Plate2).Border(1, o.Warn.Alpha(0.45)).
			Radius(5).Padding(8, 10).Gap(5).Children(func() {
			ui.Row(c.Key("mib-status-l1")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(o.Accent).Shrink(0)
				ui.Text(c, fmt.Sprintf("正在解析 · 已处理 %d 个文件", st.runSuccess+st.runFailed)).
					FontSize(11.5).FontWeight(650).TextColor(o.Ink).SingleLine()
				ui.Box(c).Grow(1)
				label := "任务运行中"
				if st.runTaskID != 0 {
					label = fmt.Sprintf("成功 %d · 失败 %d", st.runSuccess, st.runFailed)
				}
				ui.Text(c, label).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			})
			// 不定长进度条：一段橙色滑块沿轨道循环移动（真实总文件数由后端动态发现）
			pos := float64(now.UnixMilli()%1400) / 1400.0
			leftW := float32(pos * 200)
			const segW float32 = 54
			ui.Row(c.Key("mib-ind-bar")).FillWidth().Height(4).Radius(2).Background(o.Line).Children(func() {
				if leftW > 1 {
					ui.Box(c).Width(leftW).Height(4).Background(o.Plate2)
				}
				ui.Box(c).Width(segW).Height(4).Radius(2).Background(o.Accent).Shrink(0)
				ui.Box(c).Grow(1)
			})
			cur := st.runCurFile
			if cur == "" {
				cur = "正在启动 Python 子进程…"
			}
			ui.Text(c, cur).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})
		return
	}

	// 左栏就地提示（空路径 / 已填入历史路径 等）
	if notice, ok, live := st.mibNoticeLive(now); live {
		led, bg, lineCol := o.Warn, o.WarnSoft, o.Warn.Alpha(0.5)
		if ok {
			led, bg, lineCol = o.OkBright, o.OkSoft, o.Ok.Alpha(0.5)
		}
		ui.Row(c.Key("mib-status")).FillWidth().Height(34).Shrink(0).Background(bg).Border(1, lineCol).Radius(5).
			Padding(0, 10).AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(led).Shrink(0)
			ui.Text(c, notice).FontSize(11).TextColor(o.Ink2).SingleLine().Grow(1)
		})
		return
	}

	// 当前任务摘要
	tk := st.curTask
	if tk == nil {
		ui.Row(c.Key("mib-status")).FillWidth().Height(34).Shrink(0).Background(o.Plate2).Border(1, o.Line).
			Radius(5).Padding(0, 10).AlignItems(ui.Center).Gap(7).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(o.Ink3).Shrink(0)
			ui.Text(c, "就绪 · 填写目录或文件路径后开始解析").FontSize(11).TextColor(o.Ink2).SingleLine()
		})
		return
	}

	led, lineCol := o.OkBright, o.Ok.Alpha(0.45)
	title := fmt.Sprintf("任务 #%d 解析完成", tk.ID)
	switch {
	case tk.Status == "running":
		led, lineCol, title = o.Warn, o.Warn.Alpha(0.45), fmt.Sprintf("任务 #%d 运行中", tk.ID)
	case tk.Status == "cancelled":
		led, lineCol, title = o.Warn, o.Warn.Alpha(0.45), fmt.Sprintf("任务 #%d 已取消（保留部分结果）", tk.ID)
	case tk.Status == "failed":
		led, lineCol, title = o.Err, o.Err.Alpha(0.45), fmt.Sprintf("任务 #%d 解析失败", tk.ID)
	case tk.FailedFiles > 0:
		led, lineCol, title = o.Warn, o.Warn.Alpha(0.45), fmt.Sprintf("任务 #%d 完成 · 部分文件失败", tk.ID)
	}
	ui.Column(c.Key("mib-status")).FillWidth().Shrink(0).Background(o.Plate2).Border(1, lineCol).
		Radius(5).Padding(8, 10).Gap(4).Children(func() {
		ui.Row(c.Key("mib-status-l1")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(led).Shrink(0)
			ui.Text(c, title).FontSize(11.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Box(c).Grow(1)
			ui.Text(c, mibTaskDuration(tk)).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})
		ui.Row(c.Key("mib-status-l2")).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, "已处理").FontSize(10.5).TextColor(o.Ink2).SingleLine()
			ui.Text(c, fmt.Sprint(tk.SuccessFiles+tk.FailedFiles)).FontSize(11).Font(o.Mono).FontWeight(700).TextColor(o.Ink).SingleLine()
			ui.Text(c, "个文件").FontSize(10.5).TextColor(o.Ink2).SingleLine()
			ui.Text(c, "·").FontSize(10.5).TextColor(o.Ink3).SingleLine()
			ui.Text(c, fmt.Sprintf("成功 %d", tk.SuccessFiles)).FontSize(10.5).TextColor(o.Ok).SingleLine()
			if tk.FailedFiles > 0 {
				ui.Text(c, "·").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				if opsBtn(c, o, "mib-status-failed", fmt.Sprintf("失败 %d（查看）", tk.FailedFiles), opsBtnDanger, true, false).Clicked() {
					st.modal = "files"
					st.fileFilter = "error"
					st.fileSel = 0
					st.filesKey = "\x00"
				}
			}
		})
	})
}

// mibReadoutBox 当前任务读数（左栏底部 KV 盒）。
func (a *App) mibReadoutBox(c *ui.Context, o opsPalette, st *mibUIState) {
	tk := st.curTask
	kvRow := func(k, v string) {
		ui.Row(c.Key("mib-kv-" + k)).FillWidth().Height(20).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, k).Width(90).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Text(c, v).Grow(1).FontSize(11).Font(o.Mono).TextColor(o.Ink).SingleLine()
		})
	}
	ui.Column(c.Key("mib-kvbox")).FillWidth().Shrink(0).Background(o.Card).Border(1, o.Line).Radius(5).
		Padding(8, 10).Gap(2).Children(func() {
		ui.Row(c.Key("mib-kv-hd")).FillWidth().Height(20).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "当前任务读数").FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			idTxt := "—"
			if tk != nil {
				idTxt = fmt.Sprintf("#%d", tk.ID)
			}
			ui.Text(c, idTxt).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		})
		modeTxt := "—"
		if tk != nil {
			modeTxt = strings.ToUpper(tk.Mode)
		}
		kvRow("模式", modeTxt)
		offTxt := "关闭"
		if st.noHTTP {
			offTxt = "开启"
		}
		kvRow("离线 --no-http", offTxt)
		pyTxt := "未就绪"
		if st.pyErr == "" && st.pyPath != "" {
			pyTxt = "就绪 · " + filepath.Base(st.pyPath)
		}
		kvRow("解释器", pyTxt)
		succTxt, failTxt, oidTxt, createdTxt, finishTxt := "—", "—", "—", "—", "—"
		if tk != nil {
			succTxt = fmt.Sprintf("%d 个", tk.SuccessFiles)
			failTxt = fmt.Sprintf("%d 个", tk.FailedFiles)
			oidTxt = fmt.Sprintf("%s 条", mibCommaInt(tk.TotalOids))
			createdTxt = mibFmtStamp(tk.CreatedAt, false)
			if tk.FinishedAt != "" {
				finishTxt = mibFmtStamp(tk.FinishedAt, false)
			} else if tk.Status == "running" {
				finishTxt = "运行中"
			}
		}
		kvRow("成功文件", succTxt)
		// 失败文件：>0 时红色可点（打开文件明细并筛选失败）
		ui.Row(c.Key("mib-kv-失败文件")).FillWidth().Height(20).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "失败文件").Width(90).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			if tk != nil && tk.FailedFiles > 0 {
				if opsBtn(c, o, "mib-kv-failed-link", failTxt+"（查看）", opsBtnDanger, true, false).Clicked() {
					st.modal = "files"
					st.fileFilter = "error"
					st.fileSel = 0
					st.filesKey = "\x00"
				}
			} else {
				ui.Text(c, failTxt).Grow(1).FontSize(11).Font(o.Mono).TextColor(o.Ink).SingleLine()
			}
		})
		kvRow("OID 总数", oidTxt)
		kvRow("创建时间", createdTxt)
		kvRow("结束时间", finishTxt)
	})
}

// mibCommaInt 千分位整数（如 12,345）。
func mibCommaInt(n int) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// mibPickSource 调用系统目录 / 文件选择框把路径填入左栏输入源（对话框阻塞，放到 goroutine 后回主线程写状态）。
func (a *App) mibPickSource(st *mibUIState, kind string) {
	opts := mygo.OpenDialogOptions{Title: "选择 MIB 目录", Directory: true}
	if kind == "file" {
		opts = mygo.OpenDialogOptions{
			Title:   "选择 MIB 文件",
			Filters: []mygo.FileFilter{{Name: "MIB 文件", Extensions: []string{"mib", "txt", "my"}}, {Name: "所有文件", Extensions: []string{"*"}}},
		}
	}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		if err != nil || len(paths) == 0 {
			return
		}
		p := paths[0]
		a.post(func() { st.source = p })
	}()
}

// ---------- 02 右栏：结果工作台 ----------

func (a *App) mibRightPlate(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState, mt *mibparse.Tool) {
	ui.Column(c.Key("mib-right")).Grow(1).MinWidth(0).FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 面板头（任务切换统一走顶栏「载入任务…」下拉，这里只读显示当前任务）
		ui.Row(c.Key("mib-right-hd")).Height(36).FillWidth().Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "02").FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Accent).SingleLine()
			ui.Text(c, "结果工作台").FontSize(12.5).FontWeight(650).TextColor(o.Ink).SingleLine()
			ui.Text(c, "TASK · OID · EXPORT").FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			var parts []string
			if ts.running["parse"] != nil {
				parts = append(parts, "正在跟随当前解析任务")
			}
			if st.curTaskID != 0 {
				parts = append(parts, fmt.Sprintf("任务 #%d", st.curTaskID))
			}
			parts = append(parts, "结果来自本地库")
			ui.Text(c, strings.Join(parts, " · ")).FontSize(11).TextColor(o.Ink3).SingleLine()
		})

		ui.Column(c.Key("mib-right-bd")).Grow(1).FillWidth().MinHeight(0).Padding(12).Gap(10).Children(func() {
			// 视图 Rocker
			ui.Row(c.Key("mib-mode-row")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Row(c.Key("mib-rocker")).Background(o.Plate2).Border(1, o.Line).Radius(6).Padding(2).Gap(2).AlignItems(ui.Center).Children(func() {
					a.sendSegTab(c, o, "mib-view-table", "OID 表格", st.viewMode != "tree", func() {
						st.viewMode = "table"
					})
					a.sendSegTab(c, o, "mib-view-tree", "OID 树", st.viewMode == "tree", func() {
						st.viewMode = "tree"
						st.treeMatchIdx = 0
					})
				})
				note := "每行一条 OID 条目，点击展开下方详情"
				if st.viewMode == "tree" {
					note = "智能合并单链数字弧，只在分叉与对象处展开"
				}
				ui.Text(c, note).FontSize(10.5).TextColor(o.Ink3).SingleLine()
			})

			// 载荷区：标题/搜索/导出 + 表格或树 + 页码条
			ui.Column(c.Key("mib-payload")).Grow(1).FillWidth().MinHeight(0).Gap(8).Children(func() {
				a.mibEnsureRows(mt, st)
				a.mibPayloadHead(c, o, t, ts, st, mt)
				if st.viewMode == "tree" {
					a.mibTreeBody(c, o, st, mt)
				} else {
					a.mibTableBody(c, o, st, mt)
				}
			})

			// 节点详情折叠区
			a.mibDetailPanel(c, o, st, mt)
		})

		// 底部动作条：解析日志 / 文件明细 / 最近导出 / 开始解析
		a.mibFooter(c, o, t, ts, st, mt)
	})
}

// mibApplySearch 更新搜索词并复位分页 / 命中；树视图下自动展开并选中第一条命中。
func (a *App) mibApplySearch(mt *mibparse.Tool, st *mibUIState, v string) {
	if v == st.search {
		return
	}
	st.search = v
	st.page = 1
	st.treeMatchIdx = 0
	st.rowsKey = "\x00"
	st.matchKey = "\x00"
	if st.viewMode == "tree" && strings.TrimSpace(v) != "" {
		if ms := a.mibTreeMatches(mt, st); len(ms) > 0 {
			st.mibExpandAncestors(ms[0])
			st.treeSelected = ms[0]
			st.selectedOid = ms[0]
			st.treeScrollTo = ms[0]
		}
	}
}

// mibStepMatch 树搜索命中跳转（‹ / ›）。
func (a *App) mibStepMatch(mt *mibparse.Tool, st *mibUIState, d int) {
	ms := a.mibTreeMatches(mt, st)
	if len(ms) == 0 {
		return
	}
	idx := (st.treeMatchIdx + d + len(ms)) % len(ms)
	st.treeMatchIdx = idx
	target := ms[idx]
	st.mibExpandAncestors(target)
	st.treeSelected = target
	st.selectedOid = target
	st.treeScrollTo = target
	st.detailOpen = true
}

// mibPayloadHead 载荷区标题行：标题 + 计数 + 智能聚合开关（树）/ 搜索框 / 命中翻页 / 导出。
func (a *App) mibPayloadHead(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState, mt *mibparse.Tool) {
	title, count := "OID 条目", "共 0 条"
	if st.viewMode == "tree" {
		title = "OID 前缀树"
		if st.curTask != nil {
			count = fmt.Sprintf("%s 条 OID", mibCommaInt(st.curTask.TotalOids))
		} else {
			count = "点击节点查看详情"
		}
	} else {
		count = fmt.Sprintf("共 %s 条", mibCommaInt(st.rowsTotal))
	}
	ui.Row(c.Key("mib-ps-hd")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(7).Children(func() {
		ui.Text(c, title).FontSize(12.5).FontWeight(700).TextColor(o.Ink).SingleLine()
		ui.Text(c, count).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		ui.Box(c).Grow(1)

		if st.viewMode == "tree" {
			a.sendCheckToggle(c, o, "mib-smart-agg", "智能聚合", st.smartAgg, func(v bool) {
				st.smartAgg = v
				oid := st.selectedOid
				if oid == "" {
					oid = st.treeSelected
				}
				if oid != "" {
					st.mibExpandAncestors(oid)
					st.treeScrollTo = oid
				}
			})
		}

		// 搜索框
		val := st.search
		ui.Box(c.Key("mib-search-box")).Width(206).Children(func() {
			si := ui.TextInput(c.Key("mib-search"), &val).Placeholder("搜索 名称 / OID / 模块").
				FillWidth().FontSize(11.5).Padding(3, 8).Radius(5).Background(o.Field).Border(1, o.Line2)
			if val != st.search {
				a.mibApplySearch(mt, st, val)
				si.BorderColor(o.Accent)
			}
		})
		if strings.TrimSpace(st.search) != "" {
			if opsBtn(c, o, "mib-search-clear", "×", opsBtnGhost, true, false).Tooltip("清除搜索").Clicked() {
				a.mibApplySearch(mt, st, "")
			}
		}

		// 树搜索命中翻页
		if st.viewMode == "tree" && strings.TrimSpace(st.search) != "" {
			ms := a.mibTreeMatches(mt, st)
			pos := 0
			if len(ms) > 0 {
				if st.treeMatchIdx < 0 || st.treeMatchIdx >= len(ms) {
					st.treeMatchIdx = 0
				}
				pos = st.treeMatchIdx + 1
			}
			if opsNavBtn(c, o, "mib-match-prev", "‹", "上一处命中", true).Clicked() {
				a.mibStepMatch(mt, st, -1)
			}
			ui.Text(c, fmt.Sprintf("%d / %d", pos, len(ms))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink2).SingleLine()
			if opsNavBtn(c, o, "mib-match-next", "›", "下一处命中", true).Clicked() {
				a.mibStepMatch(mt, st, 1)
			}
		}

		noTask := st.curTaskID == 0
		if opsBtn(c, o, "mib-export-csv", "导出 CSV", opsBtnCard, true, noTask).Clicked() && !noTask {
			a.mibStartExport(t, ts, st, "export_csv")
		}
		if opsBtn(c, o, "mib-export-json", "导出 JSON", opsBtnCard, true, noTask).Clicked() && !noTask {
			a.mibStartExport(t, ts, st, "export_json")
		}
	})
}

// mibTableBody OID 表格：表头 + 滚动行区 + 页码条。
func (a *App) mibTableBody(c *ui.Context, o opsPalette, st *mibUIState, mt *mibparse.Tool) {
	a.mibEnsureRows(mt, st)

	ui.Column(c.Key("mib-table-box")).Grow(1).FillWidth().MinHeight(0).Background(o.Card).Border(1, o.Line).Radius(5).Children(func() {
		// 表头
		ui.Row(c.Key("mib-tbl-head")).FillWidth().Height(28).Shrink(0).Padding(0, 10).AlignItems(ui.Center).
			Background(o.Plate2).BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			hd := func(label string, w float32) {
				txt := ui.Text(c, label).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				if w > 0 {
					txt.Width(w).Shrink(0)
				} else {
					txt.Grow(1)
				}
			}
			hd("对象名称", 180)
			hd("OID", 190)
			hd("数据类型", 100)
			hd("模块", 110)
			hd("描述", 0)
		})

		// 行区
		ui.Scroll(c.Key("mib-tbl-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			switch {
			case st.curTaskID == 0:
				mibEmptyState(c, o, "mib-tbl-empty", "尚未选择结果任务", "在上方选择历史任务，或确认左侧路径后点击右下「开始解析」", "", nil)
			case st.rowsErr != "":
				mibEmptyState(c, o, "mib-tbl-empty", "读取 OID 条目失败", st.rowsErr, "", nil)
			case len(st.rows) == 0:
				if strings.TrimSpace(st.search) != "" {
					q := strings.TrimSpace(st.search)
					mibEmptyState(c, o, "mib-tbl-empty", fmt.Sprintf("没有匹配「%s」的 OID", q), "", "清除搜索", func() {
						a.mibApplySearch(mt, st, "")
					})
				} else {
					mibEmptyState(c, o, "mib-tbl-empty", "该任务未提取到 OID 条目", "可打开「文件明细」查看依赖缺失或语法报错原因", "", nil)
				}
			default:
				ui.Column(c.Key("mib-tbl-rows")).FillWidth().Children(func() {
					for i := range st.rows {
						row := st.rows[i]
						oidKey := strings.TrimSpace(row.Oid)
						sel := oidKey != "" && oidKey == strings.TrimPrefix(strings.TrimSpace(st.selectedOid), ".")
						btn := ui.ButtonBase(c.Key("mib-trow-"+oidKey)).FillWidth().Height(32).Padding(0, 10).AlignItems(ui.Center).
							Background(o.Card).BorderWidth(0, 0, 1, 0).BorderColor(o.Dashed)
						if sel {
							btn.Background(o.AccentSoft)
						} else if btn.Hovered() {
							btn.Background(o.Plate2)
						}
						btn.Children(func() {
							ui.Row(c.Key("mib-trow-in-" + oidKey)).FillWidth().AlignItems(ui.Center).Children(func() {
								name := ui.Text(c, mibDash(row.Name)).Width(180).Shrink(0).FontSize(11.5).FontWeight(600).TextColor(o.Ink).SingleLine()
								name.Tooltip(row.Name)
								oidT := ui.Text(c, mibDash(row.Oid)).Width(190).Shrink(0).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()
								oidT.Tooltip(row.Oid)
								ui.Box(c.Key("mib-trow-type-" + oidKey)).Width(100).Shrink(0).Justify(ui.Start).Children(func() {
									mibTypePill(c, o, "mib-tp-"+oidKey, row.DataType)
								})
								modT := ui.Text(c, mibDash(row.MibModule)).Width(110).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
								modT.Tooltip(row.MibModule)
								descT := ui.Text(c, mibOneLine(row.Description)).Grow(1).FontSize(11.5).TextColor(o.Ink2).SingleLine()
								descT.Tooltip(row.Description)
							})
						})
						if btn.Clicked() {
							st.selectedOid = oidKey
							st.treeSelected = oidKey
							st.detailOpen = true
						}
					}
				})
			}
		})
	})

	// 页码条
	pages := (st.rowsTotal + mibPageSize - 1) / mibPageSize
	if pages < 1 {
		pages = 1
	}
	if st.page > pages {
		st.page = pages
	}
	from, to := 0, 0
	if st.rowsTotal > 0 {
		from = (st.page-1)*mibPageSize + 1
		to = st.page * mibPageSize
		if to > st.rowsTotal {
			to = st.rowsTotal
		}
	}
	ui.Row(c.Key("mib-table-pager")).FillWidth().Height(28).Shrink(0).Padding(0, 2).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, fmt.Sprintf("显示第 %d–%d 条 · 每页 %d 条", from, to, mibPageSize)).
			FontSize(10.5).TextColor(o.Ink3).SingleLine()
		ui.Box(c).Grow(1)
		if opsBtn(c, o, "mib-page-prev", "上一页", opsBtnGhost, true, st.page <= 1).Clicked() && st.page > 1 {
			st.page--
			st.rowsKey = "\x00"
		}
		ui.Text(c, fmt.Sprintf("第 %d / %d 页", st.page, pages)).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()
		if opsBtn(c, o, "mib-page-next", "下一页", opsBtnGhost, true, st.page >= pages).Clicked() && st.page < pages {
			st.page++
			st.rowsKey = "\x00"
		}
	})
}

// mibEmptyState 表格 / 树空态（居中提示 + 可选动作按钮）。
func mibEmptyState(c *ui.Context, o opsPalette, key, title, sub, actionLabel string, onAction func()) {
	ui.Column(c.Key(key)).FillWidth().Shrink(0).Padding(34, 16).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
		ui.Text(c, "—").FontSize(16).Font(o.Mono).TextColor(o.Ink3)
		ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(o.Ink2).Wrap()
		if sub != "" {
			ui.Text(c, sub).FontSize(11).TextColor(o.Ink3).Wrap()
		}
		if actionLabel != "" && onAction != nil {
			if opsBtn(c, o, key+"-act", actionLabel, opsBtnCard, true, false).Clicked() {
				onAction()
			}
		}
	})
}

// ---------- OID 前缀树（智能聚合） ----------

// mibKnownArcs 已知标准 OID 弧名（没有具体对象名的中间节点用可读名称显示，减少纯数字层级）。
var mibKnownArcs = map[string]string{
	"1":                 "iso",
	"1.3":               "org",
	"1.3.6":             "dod",
	"1.3.6.1":           "internet",
	"1.3.6.1.2":         "mgmt",
	"1.3.6.1.2.1":       "mib-2",
	"1.3.6.1.2.1.1":     "system",
	"1.3.6.1.2.1.2":     "interfaces",
	"1.3.6.1.2.1.2.2":   "ifTable",
	"1.3.6.1.2.1.2.2.1": "ifEntry",
	"1.3.6.1.2.1.4":     "ip",
	"1.3.6.1.2.1.6":     "tcp",
	"1.3.6.1.2.1.7":     "udp",
	"1.3.6.1.2.1.47":    "entityMIB",
	"1.3.6.1.4":         "private",
	"1.3.6.1.4.1":       "enterprises",
}

// mibTreeRow 是树视图中一行（已按智能聚合规则折叠单链中间弧）。
type mibTreeRow struct {
	Node   mibparse.OidTreeNode
	Depth  int
	Label  string
	Merged int // 合并段数（1 = 未折叠）
}

// mibNodeName 返回节点可读名：具体对象优先用对象名，否则查已知弧名表。
func mibNodeName(n mibparse.OidTreeNode) string {
	if n.HasEntry {
		return n.Name
	}
	return mibKnownArcs[n.Oid]
}

// buildMibTreeRows 按当前展开状态把前缀树扁平化为可见行。
// 智能聚合：压缩「只有一个子节点且自身不是具体 OID 对象」的连续数字弧，只留下分叉点 / 对象 / 已知弧名终点。
func buildMibTreeRows(tr *mibparse.OidTree, expanded map[string]bool, smart bool) []mibTreeRow {
	if tr == nil {
		return nil
	}
	var out []mibTreeRow
	var walk func(kids []mibparse.OidTreeNode, depth int)
	walk = func(kids []mibparse.OidTreeNode, depth int) {
		for _, k := range kids {
			if !smart {
				out = append(out, mibTreeRow{Node: k, Depth: depth, Label: mibNodeName(k), Merged: 1})
				if k.ChildCount > 0 && expanded[k.Oid] {
					walk(tr.Children(k.Oid), depth+1)
				}
				continue
			}
			cur, chain := k, 0
			var names []string
			for cur.ChildCount == 1 && !cur.HasEntry {
				if nm := mibNodeName(cur); nm != "" {
					names = append(names, nm)
				}
				chain++
				next := tr.Children(cur.Oid)
				if len(next) == 0 {
					break
				}
				cur = next[0]
			}
			label := mibNodeName(cur)
			if label == "" {
				if chain > 0 && len(names) > 0 {
					label = names[len(names)-1]
				} else {
					label = cur.Seg
				}
			}
			out = append(out, mibTreeRow{Node: cur, Depth: depth, Label: label, Merged: chain + 1})
			if cur.ChildCount > 0 && expanded[cur.Oid] {
				walk(tr.Children(cur.Oid), depth+1)
			}
		}
	}
	walk(tr.Children(""), 0)
	return out
}

// mibTreeBody OID 树：聚合/原始行 + 底部节点数与已选提示。
func (a *App) mibTreeBody(c *ui.Context, o opsPalette, st *mibUIState, mt *mibparse.Tool) {
	tr := mt.TreeFor(st.curTaskID)
	flat := buildMibTreeRows(tr, st.expanded, st.smartAgg)
	ms := a.mibTreeMatches(mt, st)
	matchActive := ""
	if len(ms) > 0 && strings.TrimSpace(st.search) != "" {
		if st.treeMatchIdx < 0 || st.treeMatchIdx >= len(ms) {
			st.treeMatchIdx = 0
		}
		matchActive = ms[st.treeMatchIdx]
	}
	// 前缀列宽按当前可见节点的最长 OID 计算（上限 210），避免深层 OID 被截断。
	maxOidLen := 0
	for _, r := range flat {
		if n := len(r.Node.Oid); n > maxOidLen {
			maxOidLen = n
		}
	}
	prefixW := float32(maxOidLen)*6.2 + 8
	if prefixW < 56 {
		prefixW = 56
	}
	if prefixW > 210 {
		prefixW = 210
	}

	ui.Column(c.Key("mib-tree-box")).Grow(1).FillWidth().MinHeight(0).Background(o.Card).Border(1, o.Line).Radius(5).Children(func() {
		if len(flat) == 0 {
			if st.curTaskID == 0 {
				mibEmptyState(c, o, "mib-tree-empty", "尚未选择结果任务", "在上方选择历史任务，或确认左侧路径后点击右下「开始解析」", "", nil)
			} else {
				mibEmptyState(c, o, "mib-tree-empty", "当前任务暂无可用于构树的 OID", "", "", nil)
			}
			return
		}
		ui.Scroll(c.Key("mib-tree-scroll")).Grow(1).FillWidth().MinHeight(0).Padding(4).Children(func() {
			ui.Column(c.Key("mib-tree-rows")).FillWidth().Children(func() {
				for _, r := range flat {
					n := r.Node
					hasKids := n.ChildCount > 0
					exp := hasKids && st.expanded[n.Oid]
					sel := st.treeSelected == n.Oid || (n.HasEntry && st.selectedOid == n.Oid)
					isMatch := matchActive != "" && matchActive == n.Oid

					btn := ui.ButtonBase(c.Key("mib-tn-"+n.Oid)).FillWidth().Height(28).Radius(3).
						Padding(0, 8, 0, 8+float32(r.Depth)*14).AlignItems(ui.Center).Background(o.Card)
					if sel {
						btn.Background(o.AccentSoft)
					} else if btn.Hovered() {
						btn.Background(o.Plate2)
					}
					btn.Children(func() {
						ui.Row(c.Key("mib-tn-in-" + n.Oid)).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
							arrow := " "
							if hasKids {
								arrow = "▸"
								if exp {
									arrow = "▾"
								}
							}
							ui.Text(c, arrow).Width(14).Shrink(0).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
							if st.smartAgg {
								ui.Text(c, n.Oid).Width(prefixW).Shrink(0).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
								nameCol := o.Ink
								if isMatch {
									nameCol = o.Accent
								}
								nameT := ui.Text(c, r.Label).Shrink(0).FontSize(11.5).FontWeight(600).TextColor(nameCol).SingleLine()
								nameT.Tooltip(r.Label)
								if r.Merged > 1 {
									ui.Box(c.Key("mib-merged-"+n.Oid)).Padding(0.5, 5).Radius(3).Background(o.Plate2).
										Border(1, o.Line).Shrink(0).Children(func() {
										ui.Text(c, fmt.Sprintf("合并 %d 段", r.Merged)).FontSize(9.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
									})
								}
								if n.HasEntry && n.DataType != "" {
									ui.Text(c, mibShortRunes(n.DataType, 18)).Shrink(0).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
								}
								ui.Box(c).Grow(1)
							} else {
								ui.Text(c, n.Seg).Width(34).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
								nameCol := o.Ink
								if isMatch {
									nameCol = o.Accent
								}
								ui.Text(c, r.Label).Shrink(0).FontSize(11.5).FontWeight(600).TextColor(nameCol).SingleLine()
								detail := n.Oid
								if n.HasEntry && n.DataType != "" {
									detail += " · " + n.DataType
								}
								ui.Text(c, detail).Grow(1).FontSize(10).Font(o.Mono).TextColor(o.Ink3).SingleLine()
							}
						})
					})
					if btn.Clicked() {
						if hasKids {
							if st.expanded[n.Oid] {
								delete(st.expanded, n.Oid)
							} else {
								st.expanded[n.Oid] = true
							}
						}
						st.treeSelected = n.Oid
						if n.HasEntry {
							st.selectedOid = n.Oid
							st.detailOpen = true
						}
					}
					if st.treeScrollTo != "" && st.treeScrollTo == n.Oid {
						btn.ScrollIntoView()
						st.treeScrollTo = ""
					}
				}
			})
		})
	})

	// 树底部提示条
	modeTxt := "原始数字弧逐段展示"
	if st.smartAgg {
		modeTxt = "智能聚合已开启（单链合并，原始数字弧见开关）"
	}
	selectedTxt := st.treeSelected
	if selectedTxt == "" {
		selectedTxt = "—"
	}
	ui.Row(c.Key("mib-tree-pager")).FillWidth().Height(28).Shrink(0).Padding(0, 2).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, fmt.Sprintf("可见 %d 个节点 · %s", len(flat), modeTxt)).FontSize(10.5).TextColor(o.Ink3).SingleLine().Grow(1)
		ui.Text(c, "已选 "+selectedTxt).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
	})
}

// ---------- 节点详情折叠区 ----------

// mibSelectedEntry 取当前选中 OID 的完整条目（树 / 表格共用同一份 Trie 缓存）。
func (a *App) mibSelectedEntry(mt *mibparse.Tool, st *mibUIState) (*model.OidEntry, bool) {
	if st.curTaskID == 0 || strings.TrimSpace(st.selectedOid) == "" {
		return nil, false
	}
	oid := strings.TrimSpace(st.selectedOid)
	if e, ok := mt.TreeFor(st.curTaskID).Entry(oid); ok {
		return e, true
	}
	for i := range st.rows {
		if strings.TrimPrefix(strings.TrimSpace(st.rows[i].Oid), ".") == strings.TrimPrefix(oid, ".") {
			return &st.rows[i], true
		}
	}
	return nil, false
}

func (a *App) mibDetailPanel(c *ui.Context, o opsPalette, st *mibUIState, mt *mibparse.Tool) {
	e, hasEntry := a.mibSelectedEntry(mt, st)
	summary := "点击任意行或树节点展开"
	if hasEntry {
		summary = e.Name + " · 完整描述 / 枚举映射 / 索引字段"
	} else if st.detailOpen {
		summary = "未选中"
	}
	arrow := "▸"
	if st.detailOpen {
		arrow = "▾"
	}
	bar := ui.ButtonBase(c.Key("mib-detail-bar")).FillWidth().Shrink(0).Padding(6, 9).Radius(5).AlignItems(ui.Center).Gap(7).
		Background(o.Plate2).Border(1, o.Line)
	if bar.Hovered() {
		bar.BorderColor(o.Line2)
	}
	bar.Children(func() {
		ui.Text(c, arrow).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
		ui.Text(c, "节点详情").FontSize(11.5).FontWeight(650).TextColor(o.Ink).SingleLine()
		ui.Text(c, summary).FontSize(10.5).TextColor(o.Ink3).SingleLine().Grow(1)
	})
	if bar.Clicked() {
		st.detailOpen = !st.detailOpen
	}
	if !st.detailOpen {
		return
	}

	ui.Column(c.Key("mib-detail-panel")).FillWidth().Shrink(0).Background(o.Card).Border(1, o.Line).Radius(5).
		Padding(9, 12).Gap(6).Children(func() {
		if !hasEntry {
			ui.Text(c, "当前未选中 OID 条目。点击上方表格行或树中的具体对象节点即可查看完整详情。").
				FontSize(11.5).TextColor(o.Ink3).Wrap()
			return
		}
		// 顶部：名称 / OID / 类型 / 来源 + 操作按钮
		ui.Row(c.Key("mib-dp-top")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c.Key("mib-dp-title")).Grow(1).Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
				nameT := ui.Text(c, mibDash(e.Name)).FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
				nameT.Tooltip(e.Name)
				ui.Text(c, e.Oid).FontSize(11).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				mibTypePill(c, o, "mib-dp-type", e.DataType)
				var meta []string
				if e.MibModule != "" {
					meta = append(meta, "模块 "+e.MibModule)
				}
				if e.Brand != "" {
					meta = append(meta, e.Brand)
				}
				if e.DeviceType != "" {
					meta = append(meta, e.DeviceType)
				}
				if len(meta) > 0 {
					ui.Text(c, strings.Join(meta, " · ")).FontSize(10.5).TextColor(o.Ink3).SingleLine()
				}
			})
			ui.Row(c.Key("mib-dp-acts")).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
				if opsBtn(c, o, "mib-dp-copy-oid", "复制 OID", a.sendFlashKind("mib|copy-oid", opsBtnGhost), true, false).Clicked() {
					c.Services().WriteClipboard(e.Oid)
					a.flashBtn("mib|copy-oid", true)
				}
				if opsBtn(c, o, "mib-dp-copy-name", "复制名称", a.sendFlashKind("mib|copy-name", opsBtnGhost), true, false).Clicked() {
					c.Services().WriteClipboard(e.Name)
					a.flashBtn("mib|copy-name", true)
				}
				if opsBtn(c, o, "mib-dp-tree", "在树中定位", opsBtnGhost, true, false).Clicked() {
					oid := strings.TrimPrefix(strings.TrimSpace(e.Oid), ".")
					st.viewMode = "tree"
					st.search = ""
					st.page = 1
					st.treeMatchIdx = 0
					st.rowsKey = "\x00"
					st.matchKey = "\x00"
					st.treeSelected = oid
					st.selectedOid = oid
					st.detailOpen = true
					st.mibExpandAncestors(oid)
					st.treeScrollTo = oid
				}
				if opsBtn(c, o, "mib-dp-table", "表格中查看", opsBtnGhost, true, false).Clicked() {
					st.viewMode = "table"
					st.selectedOid = strings.TrimPrefix(strings.TrimSpace(e.Oid), ".")
					st.treeSelected = st.selectedOid
					st.detailOpen = true
				}
			})
		})

		// 完整描述（较长时在固定高度内滚动）
		ui.Column(c.Key("mib-dp-desc-wrap")).FillWidth().Shrink(0).Gap(2).Children(func() {
			ui.Text(c, "完整描述").FontSize(9.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Scroll(c.Key("mib-dp-desc-scroll")).FillWidth().Height(56).Background(o.Plate2).Border(1, o.Line).Radius(4).
				Padding(6, 8).Children(func() {
				desc := strings.TrimSpace(e.Description)
				if desc == "" {
					desc = "（无描述）"
				}
				ui.Text(c, desc).FontSize(11.5).TextColor(o.Ink2).Wrap()
			})
		})

		// 值映射（枚举 chips）
		ui.Row(c.Key("mib-dp-map")).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
			ui.Text(c, "值映射").Width(54).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			chips := mibParseEnums(e.ValueMappingJSON)
			if len(chips) == 0 {
				ui.Text(c, "无枚举值映射").FontSize(11).TextColor(o.Ink3).SingleLine().Grow(1)
				return
			}
			limit := len(chips)
			if limit > 24 {
				limit = 24
			}
			ui.Row(c.Key("mib-dp-chips")).Grow(1).Wrap().Gap(4).Children(func() {
				for i := 0; i < limit; i++ {
					ch := chips[i]
					ui.Box(c.Key(fmt.Sprintf("mib-chip-%d", i))).Padding(1, 5).Radius(3).Background(o.Plate2).Border(1, o.Line).Children(func() {
						ui.Text(c, ch).FontSize(10).Font(o.Mono).TextColor(o.Ink2).SingleLine()
					})
				}
				if len(chips) > limit {
					ui.Text(c, fmt.Sprintf("… 共 %d 项", len(chips))).FontSize(10.5).TextColor(o.Ink3).SingleLine()
				}
			})
		})

		// 索引字段
		ui.Row(c.Key("mib-dp-index")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "索引字段").Width(54).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			idx := mibParseIndexFields(e.IndexFieldsJSON)
			txt := "（标量对象，无索引）"
			fg := o.Ink3
			if len(idx) > 0 {
				txt = strings.Join(idx, ", ")
				fg = o.Ink2
			}
			idxT := ui.Text(c, txt).Grow(1).FontSize(11.5).Font(o.Mono).TextColor(fg).SingleLine()
			idxT.Tooltip(txt)
		})
	})
}

// mibParseEnums 解析值映射 JSON（[{"itemName":"ethernetCsmacd","itemValue":6}]）成 "name = value" 文本列表。
func mibParseEnums(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var items []struct {
		ItemName  string          `json:"itemName"`
		ItemValue json.RawMessage `json:"itemValue"`
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ItemName) == "" && len(it.ItemValue) == 0 {
			continue
		}
		v := strings.TrimSpace(string(it.ItemValue))
		if len(v) >= 2 && v[0] == '"' {
			var s string
			if err := json.Unmarshal(it.ItemValue, &s); err == nil {
				v = s
			}
		}
		name := it.ItemName
		if name == "" {
			name = "?"
		}
		if v == "" || v == "null" {
			out = append(out, name)
		} else {
			out = append(out, name+" = "+v)
		}
	}
	return out
}

// mibParseIndexFields 解析索引字段 JSON（["ifIndex"]）。
func mibParseIndexFields(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var idx []string
	if err := json.Unmarshal([]byte(raw), &idx); err != nil {
		return nil
	}
	out := make([]string, 0, len(idx))
	for _, s := range idx {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---------- 底部动作条 ----------

func (a *App) mibFooter(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState, mt *mibparse.Tool) {
	running := ts.running["parse"] != nil

	// 解析日志错误数（按钮上标红）
	errN := 0
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		for _, ln := range ls.lines {
			if ln.Level == "error" {
				errN++
			}
		}
	}

	ui.Row(c.Key("mib-footer")).FillWidth().Height(52).Shrink(0).Padding(0, 12).
		BorderWidth(1, 0, 0, 0).BorderColor(o.Line).AlignItems(ui.Center).Gap(8).Children(func() {
		// 解析日志（弹层）
		logBtn := ui.ButtonBase(c.Key("mib-log-btn")).Padding(5, 10).Radius(5).AlignItems(ui.Center).Gap(5).
			Background(ui.Transparent).Border(1, ui.Transparent).Shrink(0)
		if st.modal == "logs" {
			logBtn.Background(o.Plate2)
		} else if logBtn.Hovered() {
			logBtn.Background(o.Plate2)
		}
		logBtn.Children(func() {
			ui.Text(c, "解析日志").FontSize(11.5).FontWeight(600).TextColor(o.Ink2).SingleLine()
			if errN > 0 {
				ui.Text(c, fmt.Sprint(errN)).FontSize(10.5).FontWeight(700).Font(o.Mono).TextColor(o.Err).SingleLine()
			}
		})
		if logBtn.Clicked() {
			st.modal = "logs"
			st.logFilter = "all"
		}

		if opsBtn(c, o, "mib-files-btn", "文件明细", opsBtnGhost, false, false).Clicked() {
			st.modal = "files"
			st.fileFilter = "all"
			st.fileSel = 0
			st.filesKey = "\x00"
		}

		footNote := "数据源：本地 SQLite · 解析子进程 mib_service.py · 不改动原始 MIB 文件"
		if st.lastExportPath != "" {
			footNote = "最近导出：" + st.lastExportPath
		}
		fn := ui.Text(c, footNote).Grow(1).FontSize(10.5).TextColor(o.Ink3).SingleLine()
		fn.Tooltip(footNote)

		if st.lastExportPath != "" {
			if opsBtn(c, o, "mib-copy-export", "复制路径", a.sendFlashKind("mib|copy-export", opsBtnGhost), true, false).Clicked() {
				c.Services().WriteClipboard(st.lastExportPath)
				a.flashBtn("mib|copy-export", true)
			}
		}

		if running {
			opsBtn(c, o, "mib-running-btn", "解析中…", opsBtnPrimary, false, true)
			if opsBtn(c, o, "mib-cancel-btn", "取消解析", opsBtnDanger, false, ts.running["cancel"] != nil).Clicked() {
				a.mibCancelParse(t, ts)
			}
		} else {
			kind := opsBtnPrimary
			if ok, active := a.actFlash(ts.id, "parse", ""); active {
				if ok {
					kind = opsBtnOk
				} else {
					kind = opsBtnErr
				}
			}
			if opsBtn(c, o, "mib-start-btn", "开始解析", kind, false, false).Clicked() {
				a.mibStartParse(t, ts, st)
			}
		}
	})
}

// ---------- 历史任务列表（解析台 / 历史任务 页签） ----------

func (a *App) mibHistoryView(c *ui.Context, o opsPalette, t tool.Tool, ts *toolState, st *mibUIState) {
	ui.Column(c.Key("mib-hist")).FillWidth().FillHeight().Background(o.Plate).Border(1, o.Line).Radius(6).Children(func() {
		// 工具条：标题 + 过滤框 + 返回解析台
		ui.Row(c.Key("mib-hist-bar")).FillWidth().Height(46).Shrink(0).Padding(0, 12).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
			ui.Text(c, "解析历史任务").FontSize(13).FontWeight(700).TextColor(o.Ink).SingleLine()
			cntTxt := fmt.Sprintf("共 %d 个任务 · 数据来自本地 parse_tasks 表", st.tasksTotal)
			ui.Text(c, cntTxt).FontSize(11).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			ui.Box(c).Grow(1)
			fval := st.histFilter
			ui.Box(c.Key("mib-hist-filter-box")).Width(260).Children(func() {
				ui.TextInput(c.Key("mib-hist-filter"), &fval).Placeholder("按源路径或 #ID 过滤").
					FillWidth().FontSize(11.5).Padding(3, 8).Radius(5).Background(o.Field).Border(1, o.Line2)
			})
			if fval != st.histFilter {
				st.histFilter = fval
			}
			if opsBtn(c, o, "mib-hist-back", "返回解析台", opsBtnCard, false, false).Clicked() {
				st.tab = "console"
				st.deleteArmID = 0
			}
		})

		// 本地过滤（源路径或 #ID）
		q := strings.ToLower(strings.TrimSpace(st.histFilter))
		list := make([]model.ParseTask, 0, len(st.tasks))
		for i := range st.tasks {
			tk := st.tasks[i]
			if q == "" || strings.Contains(strings.ToLower(tk.SourcePath), q) ||
				strings.Contains(fmt.Sprintf("#%d", tk.ID), q) {
				list = append(list, tk)
			}
		}

		// 表头
		ui.Row(c.Key("mib-hist-head")).FillWidth().Height(30).Shrink(0).Padding(0, 12).AlignItems(ui.Center).Gap(8).
			Background(o.Plate2).BorderWidth(1, 0, 1, 0).BorderColor(o.Line).Children(func() {
			col := func(label string, w float32) {
				txt := ui.Text(c, label).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				if w > 0 {
					txt.Width(w).Shrink(0)
				} else {
					txt.Grow(1)
				}
			}
			col("任务", 68)
			col("源路径", 0)
			col("模式", 54)
			col("状态", 108)
			col("文件 成/败", 92)
			col("OID 数", 76)
			col("创建时间", 120)
			ui.Box(c.Key("mib-hist-ops-hd")).Width(244).Shrink(0).Justify(ui.End).Children(func() {
				ui.Text(c, "操作").FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
			})
		})

		// 行区
		ui.Scroll(c.Key("mib-hist-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			if len(list) == 0 {
				title, sub := "没有匹配的解析任务", "换个关键字（源路径或 #ID）再试"
				if len(st.tasks) == 0 {
					title, sub = "还没有解析任务", "在解析台填写 MIB 目录 / 文件路径并开始解析"
				}
				mibEmptyState(c, o, "mib-hist-empty", title, sub, "", nil)
				return
			}
			ui.Column(c.Key("mib-hist-rows")).FillWidth().Children(func() {
				for _, tk := range list {
					tk := tk
					ui.Row(c.Key(fmt.Sprintf("mib-hrow-%d", tk.ID))).FillWidth().Height(44).Padding(0, 12).AlignItems(ui.Center).Gap(8).
						BorderWidth(0, 0, 1, 0).BorderColor(o.Dashed).Children(func() {
						ui.Text(c, fmt.Sprintf("#%d", tk.ID)).Width(68).Shrink(0).FontSize(11.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink).SingleLine()
						srcT := ui.Text(c, tk.SourcePath).Grow(1).FontSize(11.5).TextColor(o.Ink2).SingleLine()
						srcT.Tooltip(tk.SourcePath)
						ui.Text(c, strings.ToUpper(tk.Mode)).Width(54).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
						ui.Box(c.Key(fmt.Sprintf("mib-hstatus-%d", tk.ID))).Width(108).Shrink(0).AlignItems(ui.Start).Children(func() {
							mibStatusStamp(c, o, fmt.Sprintf("mib-hstamp-%d", tk.ID), tk.Status, tk.FailedFiles)
						})
						ui.Row(c.Key(fmt.Sprintf("mib-hfiles-%d", tk.ID))).Width(92).Shrink(0).AlignItems(ui.Center).Gap(3).Children(func() {
							ui.Text(c, fmt.Sprintf("%d /", tk.SuccessFiles)).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()
							failCol := o.Ink2
							if tk.FailedFiles > 0 {
								failCol = o.Err
							}
							ui.Text(c, fmt.Sprint(tk.FailedFiles)).FontSize(11).Font(o.Mono).FontWeight(650).TextColor(failCol).SingleLine()
						})
						ui.Text(c, fmt.Sprint(tk.TotalOids)).Width(76).Shrink(0).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()
						ui.Text(c, mibFmtStamp(tk.CreatedAt, false)).Width(120).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()

						ui.Row(c.Key(fmt.Sprintf("mib-hops-%d", tk.ID))).Width(244).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Gap(6).Children(func() {
							if opsBtn(c, o, fmt.Sprintf("mib-hview-%d", tk.ID), "查看结果", opsBtnPrimary, true, false).Clicked() {
								for i := range st.tasks {
									if st.tasks[i].ID == tk.ID {
										st.selectTask(&st.tasks[i])
										break
									}
								}
								st.tab = "console"
								st.deleteArmID = 0
							}
							if opsBtn(c, o, fmt.Sprintf("mib-hfill-%d", tk.ID), "填入源路径", opsBtnCard, true, false).Clicked() {
								st.source = tk.SourcePath
								st.noHTTP = tk.NoHTTP
								st.tab = "console"
								st.deleteArmID = 0
								a.mibNotice(st, fmt.Sprintf("已填入任务 #%d 的源路径，核对后点击「开始解析」", tk.ID), true)
							}
							armed := st.deleteArmID == tk.ID && time.Since(st.deleteArmAt) < mibHistArm
							if armed {
								if opsBtn(c, o, fmt.Sprintf("mib-hdelok-%d", tk.ID), "确认删除", opsBtnErr, true, false).Clicked() {
									a.mibDeleteTask(t, ts, st, tk.ID)
								}
							} else {
								if opsBtn(c, o, fmt.Sprintf("mib-hdel-%d", tk.ID), "删除", opsBtnDanger, true, false).Clicked() {
									st.deleteArmID = tk.ID
									st.deleteArmAt = time.Now()
									armID, armAt := tk.ID, st.deleteArmAt
									a.later(mibHistArm, func() {
										if st.deleteArmID == armID && st.deleteArmAt.Equal(armAt) {
											st.deleteArmID = 0
										}
									})
								}
							}
						})
					})
				}
			})
		})
	})
}

// ---------- 小工具 ----------

// mibStatusStamp 任务状态小徽标。
func mibStatusStamp(c *ui.Context, o opsPalette, key any, status string, failed int) ui.Element {
	label, fg, bg := "已完成", o.Ok, o.OkSoft
	switch status {
	case "running":
		label, fg, bg = "运行中", o.Warn, o.WarnSoft
	case "cancelled":
		label, fg, bg = "已取消", o.Ink3, o.Plate2
	case "failed":
		label, fg, bg = "失败", o.Err, o.ErrSoft
	default:
		if failed > 0 {
			label, fg, bg = "部分文件失败", o.Warn, o.WarnSoft
		}
	}
	return opsPill(c, o, key, label, fg, bg)
}

// mibTypePill 数据类型小徽标（按数值 / 字符串 / OID 三类着色）。
func mibTypePill(c *ui.Context, o opsPalette, key any, typ string) ui.Element {
	fg, bg := o.Ink2, o.Plate2
	tl := strings.ToLower(typ)
	switch {
	case strings.Contains(tl, "integer"), strings.Contains(tl, "counter"), strings.Contains(tl, "gauge"), strings.Contains(tl, "timetick"):
		fg, bg = o.Accent, o.AccentSoft
	case strings.Contains(tl, "string"), strings.Contains(tl, "address"), strings.Contains(tl, "octet"):
		fg, bg = o.Ok, o.OkSoft
	case strings.Contains(tl, "oid"), strings.Contains(tl, "identifier"), strings.Contains(tl, "object"):
		fg, bg = o.Warn, o.WarnSoft
	}
	txt := strings.TrimSpace(typ)
	if txt == "" {
		txt = "—"
	}
	txt = mibShortRunes(txt, 16)
	return opsPill(c, o, key, txt, fg, bg)
}

// mibDash 空文本显示为破折号。
func mibDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// mibOneLine 把多行文本压成一行（表格描述列）。
func mibOneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// mibShortRunes 按 rune 截断并追加省略号。
func mibShortRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
