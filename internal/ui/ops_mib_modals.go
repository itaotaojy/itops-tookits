package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/model"
)

// 本文件是 MIB 解析整页的三个弹层：解析日志 / 文件明细 / Python 运行环境。
// 均为 Overlay 弹层，不改变整页布局；关闭按钮 / ESC 关闭，支持内部跳转（文件失败 → 在日志中查看）。

func (a *App) mibModals(c *ui.Context, o opsPalette, ts *toolState, st *mibUIState, mt *mibparse.Tool) {
	switch st.modal {
	case "logs":
		a.mibLogModal(c, o, ts, st)
	case "files":
		a.mibFilesModal(c, o, st, mt)
	case "python":
		a.mibPythonModal(c, o, st)
	}
}

// mibSegMini 弹层头部的小号分段筛选按钮（全部 / 过程 / 成功 / 错误 …）。
func (a *App) mibSegMini(c *ui.Context, o opsPalette, key, label string, active bool, onClick func()) {
	b := ui.ButtonBase(c.Key(key)).Padding(3, 9).Radius(3).AlignItems(ui.Center)
	if active {
		b.Background(o.Card).TextColor(o.Ink).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.08))
	} else {
		b.Background(ui.Transparent).TextColor(o.Ink2)
		if b.Hovered() {
			b.TextColor(o.Ink)
		}
	}
	w := 500
	if active {
		w = 650
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(w).SingleLine()
	})
	if b.Clicked() {
		onClick()
	}
}

// ---------- 解析日志弹层 ----------

func (a *App) mibLogModal(c *ui.Context, o opsPalette, ts *toolState, st *mibUIState) {
	var lines []logLine
	if ls := ts.logs[ts.firstLogView(ts.pageID)]; ls != nil {
		lines = ls.lines
	}
	filtered := make([]logLine, 0, len(lines))
	for _, ln := range lines {
		switch st.logFilter {
		case "info":
			if ln.Level == "info" {
				filtered = append(filtered, ln)
			}
		case "ok":
			if ln.Level == "ok" {
				filtered = append(filtered, ln)
			}
		case "error":
			if ln.Level == "error" {
				filtered = append(filtered, ln)
			}
		default:
			filtered = append(filtered, ln)
		}
	}

	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c.Key("mib-logmodal")).Width(1020).Children(func() {
			// 头部
			ui.Row(c.Key("mib-log-hd")).FillWidth().Height(52).Padding(0, 14, 0, 16).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "解析日志").FontSize(15).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, fmt.Sprintf("缓冲 %d 行 · 按级别过滤", len(lines))).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				ui.Row(c.Key("mib-log-filter")).Background(o.Plate2).Border(1, o.Line).Radius(5).Padding(2).Gap(2).AlignItems(ui.Center).Children(func() {
					a.mibSegMini(c, o, "mib-lf-all", "全部", st.logFilter == "all" || st.logFilter == "", func() { st.logFilter = "all" })
					a.mibSegMini(c, o, "mib-lf-info", "过程", st.logFilter == "info", func() { st.logFilter = "info" })
					a.mibSegMini(c, o, "mib-lf-ok", "成功", st.logFilter == "ok", func() { st.logFilter = "ok" })
					a.mibSegMini(c, o, "mib-lf-err", "错误", st.logFilter == "error", func() { st.logFilter = "error" })
				})
				if opsBtn(c, o, "mib-log-copy", "复制日志", a.sendFlashKind("mib|copy-logs", opsBtnCard), true, false).Clicked() {
					var b strings.Builder
					for _, ln := range lines {
						fmt.Fprintf(&b, "%s  %s\n", ln.At.Format("15:04:05.000"), ln.Text)
					}
					c.Services().WriteClipboard(b.String())
					a.flashBtn("mib|copy-logs", true)
				}
				if opsBtn(c, o, "mib-log-close", "关闭 ESC", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})

			// 日志控制台
			ui.Column(c.Key("mib-log-body")).FillWidth().Height(500).Padding(0, 16, 16, 16).Children(func() {
				ui.Column(c.Key("mib-log-console")).Grow(1).FillWidth().MinHeight(0).Background(o.Field).Border(1, o.Line).Radius(5).Children(func() {
					if len(filtered) == 0 {
						ui.Column(c.Key("mib-log-empty")).FillWidth().FillHeight().AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
							ui.Text(c, "—").FontSize(16).Font(o.Mono).TextColor(o.Ink3)
							ui.Text(c, "当前筛选条件下没有日志").FontSize(11.5).TextColor(o.Ink3).SingleLine()
						})
						return
					}
					ui.Scroll(c.Key("mib-log-scroll")).Grow(1).FillWidth().MinHeight(0).Padding(10, 12).Children(func() {
						ui.Column(c.Key("mib-log-lines")).FillWidth().Gap(2).Children(func() {
							for i, ln := range filtered {
								ui.Text(c, fmt.Sprintf("%s  %s", ln.At.Format("15:04:05.000"), ln.Text)).
									FontSize(11).Font(o.Mono).TextColor(sendLogColor(o, ln.Level)).Wrap()
								_ = i
							}
						})
					})
				})
			})
		})
	})
	if !open {
		st.modal = ""
	}
}

// ---------- 文件明细弹层 ----------

func (a *App) mibFilesModal(c *ui.Context, o opsPalette, st *mibUIState, mt *mibparse.Tool) {
	a.mibEnsureFiles(mt, st)

	okN, errN := 0, 0
	for _, f := range st.files {
		switch f.Status {
		case "success":
			okN++
		case "error":
			errN++
		}
	}
	filtered := make([]model.ParseFile, 0, len(st.files))
	for _, f := range st.files {
		switch st.fileFilter {
		case "success":
			if f.Status == "success" {
				filtered = append(filtered, f)
			}
		case "error":
			if f.Status == "error" {
				filtered = append(filtered, f)
			}
		default:
			filtered = append(filtered, f)
		}
	}
	if st.fileSel < 0 || st.fileSel >= len(filtered) {
		st.fileSel = 0
	}
	var sel *model.ParseFile
	if len(filtered) > 0 {
		sel = &filtered[st.fileSel]
	}

	taskTxt := "任务 #— · parse_files"
	if st.curTaskID != 0 {
		taskTxt = fmt.Sprintf("任务 #%d · parse_files", st.curTaskID)
	}

	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c.Key("mib-filesmodal")).Width(900).Children(func() {
			// 头部
			ui.Row(c.Key("mib-files-hd")).FillWidth().Height(52).Padding(0, 14, 0, 16).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "文件明细").FontSize(15).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, taskTxt).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				if opsBtn(c, o, "mib-files-close", "关闭 ESC", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})

			ui.Column(c.Key("mib-files-body")).FillWidth().Padding(0, 16, 16, 16).Gap(10).Children(func() {
				// 筛选 + 提示
				ui.Row(c.Key("mib-files-filter-row")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Row(c.Key("mib-files-filter")).Background(o.Plate2).Border(1, o.Line).Radius(5).Padding(2).Gap(2).AlignItems(ui.Center).Children(func() {
						a.mibSegMini(c, o, "mib-ff-all", fmt.Sprintf("全部 %d", len(st.files)), st.fileFilter == "all" || st.fileFilter == "", func() {
							st.fileFilter = "all"
							st.fileSel = 0
						})
						a.mibSegMini(c, o, "mib-ff-ok", fmt.Sprintf("成功 %d", okN), st.fileFilter == "success", func() {
							st.fileFilter = "success"
							st.fileSel = 0
						})
						a.mibSegMini(c, o, "mib-ff-err", fmt.Sprintf("失败 %d", errN), st.fileFilter == "error", func() {
							st.fileFilter = "error"
							st.fileSel = 0
						})
					})
					ui.Text(c, "点击失败行查看完整错误原文").FontSize(11).TextColor(o.Ink3).SingleLine()
				})

				// 文件表
				ui.Column(c.Key("mib-files-table")).FillWidth().Background(o.Card).Border(1, o.Line).Radius(5).Children(func() {
					ui.Row(c.Key("mib-files-cols")).FillWidth().Height(28).Padding(0, 10).AlignItems(ui.Center).
						Background(o.Plate2).BorderWidth(0, 0, 1, 0).BorderColor(o.Line).Children(func() {
						col := func(label string, w float32) {
							txt := ui.Text(c, label).FontSize(9.5).FontWeight(700).Font(o.Mono).TextColor(o.Ink3).SingleLine()
							if w > 0 {
								txt.Width(w).Shrink(0)
							} else {
								txt.Grow(1)
							}
						}
						col("文件名", 230)
						col("模块", 150)
						col("状态", 72)
						col("OID 数", 64)
						col("摘要", 0)
					})
					if len(filtered) == 0 {
						ui.Column(c.Key("mib-files-empty")).FillWidth().Padding(26, 12).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Text(c, "—").FontSize(14).Font(o.Mono).TextColor(o.Ink3)
							ui.Text(c, "当前筛选条件下没有文件记录").FontSize(11.5).TextColor(o.Ink3).SingleLine()
						})
						return
					}
					ui.Scroll(c.Key("mib-files-scroll")).FillWidth().Height(280).Children(func() {
						ui.Column(c.Key("mib-files-rows")).FillWidth().Children(func() {
							for i := range filtered {
								i := i
								f := filtered[i]
								active := i == st.fileSel
								btn := ui.ButtonBase(c.Key(fmt.Sprintf("mib-frow-%d", f.ID))).FillWidth().Height(34).Padding(0, 10).
									AlignItems(ui.Center).Background(o.Card).BorderWidth(0, 0, 1, 0).BorderColor(o.Dashed)
								if active {
									btn.Background(o.AccentSoft)
								} else if btn.Hovered() {
									btn.Background(o.Plate2)
								}
								btn.Children(func() {
									ui.Row(c.Key(fmt.Sprintf("mib-frow-in-%d", f.ID))).FillWidth().AlignItems(ui.Center).Children(func() {
										nameT := ui.Text(c, mibDash(f.FileName)).Width(230).Shrink(0).FontSize(11).Font(o.Mono).FontWeight(600).TextColor(o.Ink).SingleLine()
										nameT.Tooltip(f.FileName)
										modT := ui.Text(c, mibDash(f.ModuleName)).Width(150).Shrink(0).FontSize(10.5).Font(o.Mono).TextColor(o.Ink3).SingleLine()
										modT.Tooltip(f.ModuleName)
										ui.Box(c.Key(fmt.Sprintf("mib-fstatus-%d", f.ID))).Width(72).Shrink(0).AlignItems(ui.Start).Children(func() {
											label, fg, bg := "成功", o.Ok, o.OkSoft
											switch f.Status {
											case "error":
												label, fg, bg = "失败", o.Err, o.ErrSoft
											case "parsing":
												label, fg, bg = "解析中", o.Warn, o.WarnSoft
											}
											opsPill(c, o, fmt.Sprintf("mib-fpill-%d", f.ID), label, fg, bg)
										})
										ui.Text(c, fmt.Sprint(f.OidCount)).Width(64).Shrink(0).FontSize(11).Font(o.Mono).TextColor(o.Ink2).SingleLine()
										sum := "提取成功，无报错"
										if f.Status == "parsing" {
											sum = "解析中…"
										}
										if f.Error != "" {
											sum = strings.Split(strings.ReplaceAll(f.Error, "\r\n", "\n"), "\n")[0]
										}
										sumT := ui.Text(c, sum).Grow(1).FontSize(10.5).TextColor(o.Ink3).SingleLine()
										sumT.Tooltip(f.Error)
									})
								})
								if btn.Clicked() {
									st.fileSel = i
								}
							}
						})
					})
				})

				// 完整错误原文 / 离线模式提示
				if sel != nil && sel.Error != "" {
					ui.Column(c.Key("mib-file-err")).FillWidth().Background(o.ErrSoft).Border(1, o.Err.Alpha(0.35)).Radius(5).
						Padding(10, 12).Gap(8).Children(func() {
						ui.Text(c, sel.Error).FontSize(11).Font(o.Mono).TextColor(o.Err).Wrap()
						ui.Row(c.Key("mib-file-err-acts")).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
							if opsBtn(c, o, "mib-file-err-copy", "复制错误信息", a.sendFlashKind("mib|copy-filerr", opsBtnCard), true, false).Clicked() {
								c.Services().WriteClipboard(sel.Error)
								a.flashBtn("mib|copy-filerr", true)
							}
							if opsBtn(c, o, "mib-file-err-log", "在日志中查看", opsBtnCard, true, false).Clicked() {
								st.modal = "logs"
								st.logFilter = "error"
							}
						})
					})
				} else {
					ui.Row(c.Key("mib-files-tip")).FillWidth().Background(o.Plate2).Border(1, o.Dashed).Radius(5).
						Padding(8, 10).Children(func() {
						ui.Text(c, "提示：离线模式（--no-http）下，私有 MIB 依赖的外部模块若不在本地目录中，会被直接记为失败而不联网下载。点击上方「失败」筛选可集中查看。").
							FontSize(10.5).TextColor(o.Ink3).Wrap()
					})
				}
			})
		})
	})
	if !open {
		st.modal = ""
	}
}

// ---------- Python 运行环境弹层 ----------

func (a *App) mibPythonModal(c *ui.Context, o opsPalette, st *mibUIState) {
	a.mibEnsurePython(st)

	scriptPath, scriptOK := "—", false
	if a.core != nil && a.core.RootDir != "" {
		scriptPath = filepath.Join(a.core.RootDir, "python", "mib_service.py")
		if _, err := os.Stat(scriptPath); err == nil {
			scriptOK = true
		}
	}

	open := true
	ui.Modal(c, &open, func() {
		ui.Column(c.Key("mib-pymodal")).Width(680).Children(func() {
			ui.Row(c.Key("mib-py-hd")).FillWidth().Height(52).Padding(0, 14, 0, 16).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "Python 运行环境").FontSize(15).FontWeight(700).TextColor(o.Ink).SingleLine()
				ui.Text(c, "MIB 解析子进程依赖").FontSize(10.5).TextColor(o.Ink3).SingleLine()
				ui.Box(c).Grow(1)
				if opsBtn(c, o, "mib-py-close", "关闭", opsBtnGhost, true, false).Clicked() {
					open = false
				}
			})

			ui.Column(c.Key("mib-py-body")).FillWidth().Padding(0, 16, 16, 16).Gap(10).Children(func() {
				// Python 解释器
				ui.Column(c.Key("mib-py-sec1")).FillWidth().Background(o.Card).Border(1, o.Line).Radius(5).Padding(10, 12).Gap(5).Children(func() {
					ui.Row(c.Key("mib-py-sec1-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "Python 解释器").FontSize(12).FontWeight(700).TextColor(o.Ink).SingleLine()
						if st.pyErr == "" && st.pyPath != "" {
							opsPill(c, o, "mib-py-ok", "可用", o.Ok, o.OkSoft)
						} else {
							opsPill(c, o, "mib-py-bad", "未就绪", o.Err, o.ErrSoft)
						}
					})
					txt := st.pyPath
					if st.pyErr != "" || txt == "" {
						txt = "未找到可用的 Python 解释器"
						if st.pyErr != "" {
							txt = st.pyErr
						}
					}
					ui.Text(c, txt).FontSize(11.5).Font(o.Mono).TextColor(o.Ink2).Wrap()
					ui.Text(c, "由设置页 python_path 配置，留空时自动探测项目 .venv").FontSize(10.5).TextColor(o.Ink3).Wrap()
				})

				// 解析服务脚本
				ui.Column(c.Key("mib-py-sec2")).FillWidth().Background(o.Card).Border(1, o.Line).Radius(5).Padding(10, 12).Gap(5).Children(func() {
					ui.Row(c.Key("mib-py-sec2-hd")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "解析服务脚本 mib_service.py").FontSize(12).FontWeight(700).TextColor(o.Ink).SingleLine()
						if scriptOK {
							opsPill(c, o, "mib-script-ok", "存在", o.Ok, o.OkSoft)
						} else {
							opsPill(c, o, "mib-script-bad", "缺失", o.Err, o.ErrSoft)
						}
					})
					ui.Text(c, scriptPath).FontSize(11.5).Font(o.Mono).TextColor(o.Ink2).Wrap()
					ui.Text(c, "以 --no-http 启动时透传 --no-http 参数给后端解析器；子进程异常退出码非 0 会原样展示 stderr 尾部。").
						FontSize(10.5).TextColor(o.Ink3).Wrap()
				})

				ui.Row(c.Key("mib-py-acts")).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
					if opsBtn(c, o, "mib-py-gosettings", "前往设置修改路径", opsBtnCard, false, false).Clicked() {
						st.modal = ""
						a.openSettingsPage()
					}
				})
			})
		})
	})
	if !open {
		st.modal = ""
	}
}
