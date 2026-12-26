package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/logging"
	"it-ops-tookits/internal/plugin"
)

// settingsState 设置页的界面状态。
type settingsState struct {
	loaded     bool
	pythonPath string
	ipmiPath   string
	installDir string
	installMsg string
	installOK  bool
	probeBusy  bool // Python 探测是否正在后台执行（防止重复点击 / 主线程阻塞）
	probeSeq   int  // 探测代次（R2 过期守卫：结果落地前比对，过期丢弃）
}

// pluginsState 插件列表缓存（dataVersion 变化时刷新）。
type pluginsState struct {
	items         []plugin.Installed
	loaded        bool
	loadedVersion int
}

func newPluginsState() *pluginsState { return &pluginsState{} }

// settingsPage 渲染设置页：标题 + 单列卡片（Python 环境 / IPMI 工具链 / 插件管理 / 外观 / 运行日志 / 目录与关于）。
func (a *App) settingsPage(c *ui.Context, p appPalette) {
	if !a.settings.loaded {
		a.settings.pythonPath, _ = a.core.Store.GetSetting("python_path")
		a.settings.ipmiPath, _ = a.core.Store.GetSetting("ipmitool_path")
		a.settings.loaded = true
	}

	ui.Column(c.Key("settings-page")).Grow(1).FillWidth().Children(func() {
		pageTitle(c, p, "set-title", "设置", "运行环境、插件、外观与软件运行日志")
		ui.Scroll(c.Key("settings-scroll")).TrackScroll(&a.settingsScroll).Grow(1).FillWidth().Children(func() {
			ui.Column(c.Key("settings-col")).FillWidth().Gap(16).Padding(16, 18, 16, 0).Children(func() {
				a.settingsPythonCard(c, p)
				a.settingsIPMICard(c, p)
				a.pluginsCard(c, p)
				a.settingsAppearanceCard(c, p)
				a.appLogCard(c, p)
				a.settingsAboutCard(c, p)
			})
		})
	})
}

func (a *App) settingsPythonCard(c *ui.Context, p appPalette) {
	card := p.card(ui.Column(c.Key("set-python")).FillWidth().Padding(18, 20).Gap(10))
	card.Children(func() {
		sectionTitle(c, p, "set-python-sec", "Python 运行环境",
			"MIB / SNMP / IPMI 脚本由 Python 执行（需要 3.11+）；Syslog 解析/发送/模板已为 Go 原生", iconSliders)
		ui.Text(c, "留空自动探测：环境变量 ITOPS_PYTHON → 项目根 .venv → PATH 的 python/python3 → Windows 的 py -3 启动器，自动跳过应用商店占位别名。修改后新启动的动作立即生效。").
			FontSize(12).TextColor(p.TextMuted).Wrap()

		val := a.settings.pythonPath
		ui.TextInput(c.Key("set-python-path"), &val).Placeholder(`例如 mib-parser\.venv\Scripts\python.exe`).FillWidth()
		a.settings.pythonPath = val

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			pySave := a.styleAppBtn(appBtn(c, p, "set-python-save", "保存", btnOpts{kind: btnPrimary, icon: iconSave}), p, "set|python-save")
			if pySave.Clicked() {
				if err := a.core.Store.SetSetting("python_path", a.settings.pythonPath); err != nil {
					a.flashBtn("set|python-save", false)
				} else {
					a.flashBtn("set|python-save", true)
				}
			}
			probeLabel := "探测"
			if a.settings.probeBusy {
				probeLabel = "探测中…"
			}
			probeBtn := a.styleAppBtn(appBtn(c, p, "set-python-probe", probeLabel, btnOpts{
				kind:     btnSecondary,
				icon:     iconRefresh,
				disabled: a.settings.probeBusy,
				tip:      "在后台实测可用的 Python 解释器（≥3.11），不会阻塞界面",
			}), p, "set|python-probe")
			if probeBtn.Clicked() && !a.settings.probeBusy {
				// R1：探测涉及多次子进程版本检查（最多 8s/次），必须放到后台 goroutine，
				// 结果经 post() 投递回主线程；主线程只复制入参，不读取 Store。
				configured := a.settings.pythonPath
				rootDir := a.core.RootDir
				a.settings.probeBusy = true
				a.settings.probeSeq++
				seq := a.settings.probeSeq
				go func() {
					_, err := appinit.ResolvePythonPath(configured, rootDir)
					a.post(func() {
						// R2：页面已离开 / 发起过新的探测时丢弃过期结果
						if a.settings.probeSeq != seq {
							return
						}
						a.settings.probeBusy = false
						// 结果反馈：按钮短暂高亮（找到可用解释器 = 绿，未找到 = 红），不弹底部提示。
						a.flashBtn("set|python-probe", err == nil)
					})
				}()
			}
		})
	})
}

func (a *App) settingsIPMICard(c *ui.Context, p appPalette) {
	card := p.card(ui.Column(c.Key("set-ipmi")).FillWidth().Padding(18, 20).Gap(10))
	card.Children(func() {
		sectionTitle(c, p, "set-ipmi-sec", "IPMI 工具链（ipmitool）",
			"IPMI 数据解析依赖外部 ipmitool 可执行文件", iconServer)
		ui.Text(c, "留空则从 PATH 查找；未安装时会给出提示。").
			FontSize(12).TextColor(p.TextMuted).Wrap()

		val := a.settings.ipmiPath
		ui.TextInput(c.Key("set-ipmi-path"), &val).Placeholder(`例如 D:\tools\ipmitool\ipmitool.exe`).FillWidth()
		a.settings.ipmiPath = val

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ipmiSave := a.styleAppBtn(appBtn(c, p, "set-ipmi-save", "保存", btnOpts{kind: btnPrimary, icon: iconSave}), p, "set|ipmi-save")
			if ipmiSave.Clicked() {
				if err := a.core.Store.SetSetting("ipmitool_path", a.settings.ipmiPath); err != nil {
					a.flashBtn("set|ipmi-save", false)
				} else {
					a.flashBtn("set|ipmi-save", true)
				}
			}
		})
	})
}

// pluginsCard 插件管理卡片：已安装插件列表 + 启用/禁用/卸载 + 从本地目录安装。
func (a *App) pluginsCard(c *ui.Context, p appPalette) {
	if !a.plugins.loaded || a.plugins.loadedVersion != a.dataVersion {
		if a.pl != nil {
			a.plugins.items = a.pl.List()
		}
		a.plugins.loaded = true
		a.plugins.loadedVersion = a.dataVersion
	}
	card := p.card(ui.Column(c.Key("set-plugins")).FillWidth().Padding(18, 20).Gap(10))
	card.Children(func() {
		sectionTitle(c, p, "set-plugins-sec", "插件管理",
			"独立可执行程序，通过 stdio JSON-RPC 协议提供工具", iconPlug)

		// 安装
		ui.Row(c.Key("plugin-install")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			val := a.settings.installDir
			ui.TextInput(c.Key("plugin-install-dir"), &val).Placeholder(`插件源目录（含 plugin.yaml），例如 plugins\ping-batch 的父目录`).Grow(1)
			a.settings.installDir = val
			installBtn := a.styleAppBtn(appBtn(c, p, "plugin-install-btn", "安装并启用", btnOpts{kind: btnPrimary}), p, "set|plugin-install")
			if installBtn.Clicked() {
				if a.settings.installDir == "" {
					a.flashBtn("set|plugin-install", false)
				} else if err := a.pl.Install(a.settings.installDir); err != nil {
					a.flashBtn("set|plugin-install", false)
				} else {
					a.flashBtn("set|plugin-install", true)
					a.dataVersion++
				}
			}
			if appBtn(c, p, "plugin-refresh-btn", "刷新", btnOpts{kind: btnSecondary, icon: iconRefresh}).Clicked() {
				a.dataVersion++
			}
		})
		if a.settings.installMsg != "" {
			col := p.TextMuted
			if !a.settings.installOK {
				col = p.DangerText
			}
			ui.Text(c, a.settings.installMsg).FontSize(12).TextColor(col).Wrap()
		}

		if len(a.plugins.items) == 0 {
			ui.Text(c, "（未安装任何插件）").FontSize(12.5).TextColor(p.TextFaint).Padding(4, 0)
			return
		}
		for _, it := range a.plugins.items {
			it := it
			// 状态徽章
			stateLabel, stateFG, stateBG, stateDot := "未启用", p.TextMuted, p.NeutralSoft, false
			switch {
			case it.Enabled && it.Alive:
				stateLabel, stateFG, stateBG, stateDot = "运行中", p.SuccessText, p.SuccessSoft, true
			case it.Enabled:
				stateLabel, stateFG, stateBG, stateDot = "进程已退出", p.DangerText, p.DangerSoft, true
			}
			ui.Row(c.Key("plg-"+it.Name)).FillWidth().AlignItems(ui.Center).Gap(10).Padding(8, 10).Radius(8).
				Background(p.SurfaceAlt).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, it.Name).FontSize(13).FontWeight(600)
						if it.Version != "" {
							ui.Text(c, "v"+it.Version).FontSize(11).TextColor(p.TextMuted)
						}
						chip(c, "plg-state-"+it.Name, stateLabel, stateFG, stateBG, stateDot)
					})
					if it.Description != "" {
						ui.Text(c, it.Description).FontSize(11.5).TextColor(p.TextMuted).SingleLine()
					}
					if it.Error != "" {
						ui.Text(c, "错误: "+it.Error).FontSize(11.5).TextColor(p.DangerText).Wrap()
					}
				})
				if !it.Enabled || !it.Alive {
					key := "set|enable-" + it.Name
					btn := a.styleAppBtn(appBtn(c, p, "enable-"+it.Name, "启用", btnOpts{kind: btnSecondary, small: true}), p, key)
					if btn.Clicked() {
						if err := a.pl.Enable(it.Name); err != nil {
							a.flashBtn(key, false)
						} else {
							a.flashBtn(key, true)
						}
						a.dataVersion++
					}
				} else {
					key := "set|disable-" + it.Name
					btn := a.styleAppBtn(appBtn(c, p, "disable-"+it.Name, "禁用", btnOpts{kind: btnSecondary, small: true}), p, key)
					if btn.Clicked() {
						_ = a.pl.Disable(it.Name)
						a.flashBtn(key, true)
						a.dataVersion++
					}
				}
				unKey := "set|uninstall-" + it.Name
				unBtn := a.styleAppBtn(appBtn(c, p, "uninstall-"+it.Name, "卸载", btnOpts{kind: btnDanger, small: true}), p, unKey)
				if unBtn.Clicked() {
					if err := a.pl.Uninstall(it.Name); err != nil {
						a.flashBtn(unKey, false)
					} else {
						a.flashBtn(unKey, true)
					}
					a.dataVersion++
				}
			})
		}
	})
}

func (a *App) settingsAppearanceCard(c *ui.Context, p appPalette) {
	card := p.card(ui.Column(c.Key("set-appearance")).FillWidth().Padding(18, 20).Gap(10))
	card.Children(func() {
		sectionTitle(c, p, "set-appearance-sec", "外观", "主题颜色跟随系统或手动切换", iconPalette)
		idx := 0
		switch a.themePref {
		case "light":
			idx = 1
		case "dark":
			idx = 2
		}
		orig := idx
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			fieldLabel(c, p, "set-appearance-label", "主题")
			ui.Segmented(c.Key("theme-seg"), &idx, "跟随系统", "浅色", "深色")
		})
		if idx != orig {
			switch idx {
			case 1:
				a.themePref = "light"
			case 2:
				a.themePref = "dark"
			default:
				a.themePref = "system"
			}
		}
	})
}

// ---------- 软件运行日志 ----------

// reloadAppLogPreview 读取软件自身日志 logs/itops.log 末尾最近 200 行，供设置页预览。
// 只在首次打开设置页或点击“刷新日志”时读盘，避免每帧都读文件。
func (a *App) reloadAppLogPreview() {
	a.appLogLoaded = true
	a.appLogLastCopied = ""
	a.appLogCopied = ""
	logDir := a.logsDir()
	data, err := os.ReadFile(filepath.Join(logDir, logging.AppLogName))
	if err != nil {
		a.appLogLines = []string{"读取 " + logging.AppLogName + " 失败: " + err.Error()}
		return
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	// 去掉末尾多余空行
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	// 只展示末尾 200 行，避免长日志拖慢界面（R9）
	const maxLines = 200
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	a.appLogLines = lines
}

// logsDir 返回软件自身日志目录（Core 未注入时回退到数据目录下的 logs）。
func (a *App) logsDir() string {
	if a.core.LogsDir != "" {
		return a.core.LogsDir
	}
	return filepath.Join(a.core.DataDir, "logs")
}

// appLogLineColor 按日志级别给预览行着色：WARN 黄、ERROR 红、其余使用弱化文字色。
func appLogLineColor(p appPalette, line string) ui.Color {
	u := strings.ToUpper(line)
	switch {
	case strings.Contains(u, " ERROR ") || strings.Contains(u, "LEVEL=ERROR") || strings.Contains(u, "PANIC") || strings.Contains(u, "FATAL"):
		return p.DangerText
	case strings.Contains(u, " WARN ") || strings.Contains(u, "LEVEL=WARN"):
		return p.WarningText
	default:
		return p.TextMuted
	}
}

// appLogCard 设置页“软件运行日志”卡片：
//   - 显示日志目录（可直接打开资源管理器），以及保留策略说明；
//   - 预览 logs/itops.log 末尾 200 行，并提供“刷新日志”按钮；
//   - 若 logs/crash.log 非空，提示存在本次运行尚未合并的崩溃输出。
func (a *App) appLogCard(c *ui.Context, p appPalette) {
	if !a.appLogLoaded {
		a.reloadAppLogPreview()
	}
	logDir := a.logsDir()
	lines := a.appLogLines

	// crash.log 非空说明本次运行（或刚崩溃的进程）写入了未捕获崩溃堆栈
	crashSize := int64(0)
	if info, err := os.Stat(filepath.Join(logDir, logging.CrashLogName)); err == nil {
		crashSize = info.Size()
	}

	card := p.card(ui.Column(c.Key("applog-card"))).FillWidth().Padding(18, 20).Gap(12)
	card.Children(func() {
		// 标题行：图标 + 标题说明 + 右侧操作按钮
		ui.Row(c.Key("applog-head")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			sectionTitle(c, p, "applog-sec", "软件运行日志", "记录运行与崩溃信息，最多保留 3 天", iconTerminal).Grow(1)
			if applogOpen := a.styleAppBtn(appBtn(c, p, "applog-open", "打开日志目录", btnOpts{kind: btnSecondary, icon: iconFolder, small: true, tip: "在文件管理器中打开 logs 目录"}), p, "set|applog-open"); applogOpen.Clicked() {
				if err := os.MkdirAll(logDir, 0o700); err != nil {
					a.flashBtn("set|applog-open", false)
				} else if err := openFolder(logDir); err != nil {
					a.flashBtn("set|applog-open", false)
				} else {
					a.flashBtn("set|applog-open", true)
				}
			}
			if appBtn(c, p, "applog-refresh", "刷新日志", btnOpts{kind: btnSecondary, icon: iconRefresh, small: true, tip: "重新读取 itops.log 末尾内容"}).Clicked() {
				a.reloadAppLogPreview()
			}
		})

		// 日志目录：内嵌路径条
		dirRow := p.inset(ui.Row(c.Key("applog-dir-row"))).FillWidth().Padding(6, 10).Gap(8).AlignItems(ui.Center)
		dirRow.Children(func() {
			ui.Icon(c, iconFolder).FontSize(13).TextColor(p.TextMuted)
			ui.Text(c.Key("applog-dir"), logDir).FontSize(12).Font("monospace").TextColor(p.TextSecondary).Grow(1).SingleLine().Tooltip(logDir)
		})

		// crash.log 提示 / 文件说明
		if crashSize > 0 {
			warn := ui.Row(c.Key("applog-crash-row")).FillWidth().Padding(8, 12).Radius(8).Background(p.WarningSoft).Border(1, p.Warning.Alpha(0.35)).AlignItems(ui.Center)
			warn.Children(func() {
				ui.Icon(c, iconAlert).FontSize(13).TextColor(p.WarningText).Shrink(0)
				ui.Text(c.Key("applog-crash"), fmt.Sprintf("logs/crash.log 当前有 %d 字节的崩溃堆栈（下次启动会自动合并到 %s）。", crashSize, logging.AppLogName)).
					FontSize(12).TextColor(p.WarningText).SingleLine()
			})
		} else {
			ui.Text(c.Key("applog-files"), "文件：logs/itops.log（当天运行日志，跨天/5MB 归档为 itops.log.<日期>）、logs/crash.log（运行时崩溃堆栈）").
				FontSize(11.5).TextColor(p.TextMuted).SingleLine()
		}

		// 日志预览区：拖动鼠标可选中文/英文日志，选中后自动复制到剪贴板
		// （Selectable 挂在滚动容器上：滚动条节点本身可聚焦，挂在内层列上会被打断选中作用域）。
		// 长行自动折行展示，不做单行截断，保证日志内容完整可见。
		preview := p.inset(ui.Scroll(c.Key("applog-scroll")).Selectable().SelectionColor(p.Accent.Alpha(0.28))).FillWidth().Height(280)
		preview.Children(func() {
			linesCol := ui.Column(c.Key("applog-preview")).FillWidth().Padding(10, 12).Gap(5)
			linesCol.Children(func() {
				if len(lines) == 0 {
					ui.Text(c.Key("applog-empty"), "itops.log 暂无日志记录。").FontSize(12).TextColor(p.TextMuted).Padding(4)
					return
				}
				for i, line := range lines {
					ui.Text(c.Key("applog-line-"+strconv.Itoa(i)), line).FontSize(11.5).Font("monospace").
						TextColor(appLogLineColor(p, line)).Padding(1, 0)
				}
			})
			a.autoCopyAppLogSelection(c, preview)
		})

		// 选择提示 / 自动复制状态
		ui.Row(c.Key("applog-sel-hint-row")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, iconCopy).FontSize(12.5).TextColor(p.TextMuted).Shrink(0)
			hintText := "按住鼠标拖动选择日志文本，松开后自动复制到剪贴板（也可 Ctrl+C 复制、Ctrl+A 全选）。"
			if a.appLogCopied != "" {
				hintText = fmt.Sprintf("已自动复制 %d 个字符到剪贴板，可直接粘贴。", utf8.RuneCountInString(a.appLogCopied))
			}
			ui.Text(c.Key("applog-sel-hint"), hintText).FontSize(11.5).TextColor(p.TextMuted).Grow(1)
			if a.appLogCopied != "" {
				chip(c, "applog-copied-chip", "已复制", p.SuccessText, p.SuccessSoft, true)
			}
		})
	})
}

// autoCopyAppLogSelection 读取日志选择区当前选中的文本；内容变化且非空时写入剪贴板。
// 选区清空后重置去重标记，便于再次选择同一段日志时重新复制。
func (a *App) autoCopyAppLogSelection(c *ui.Context, preview ui.Element) {
	selected := selectedAppLogText(preview.SelectedTexts())
	if selected == "" {
		a.appLogLastCopied = ""
		a.appLogCopied = ""
		return
	}
	if selected == a.appLogLastCopied {
		return
	}
	c.WriteClipboard(selected)
	a.appLogLastCopied = selected
	a.appLogCopied = selected
}

// selectedAppLogText 把 mygo 选区片段拼成纯文本（多行按行拼接）。
func selectedAppLogText(parts []ui.SelectedText) string {
	var sb strings.Builder
	for i, part := range parts {
		runes := []rune(part.Text)
		start, end := part.Start, part.End
		if start < 0 {
			start = 0
		}
		if end > len(runes) {
			end = len(runes)
		}
		if start > end {
			start = end
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(runes[start:end]))
	}
	return sb.String()
}

func (a *App) settingsAboutCard(c *ui.Context, p appPalette) {
	card := p.card(ui.Column(c.Key("set-about")).FillWidth().Padding(18, 20).Gap(8))
	card.Children(func() {
		sectionTitle(c, p, "set-about-sec", "目录与关于", "应用版本与本地数据存放位置", iconInfo)
		rows := [][2]string{
			{"版本", "v" + a.Version},
			{"数据目录", a.core.DataDir},
			{"数据库", a.core.DBPath},
			{"项目根", a.core.RootDir},
			{"Python 脚本目录", a.core.PythonDir},
			{"日志目录", a.logsDir()},
			{"插件目录", a.pl.Dir()},
		}
		for _, r := range rows {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, r[0]).FontSize(12).TextColor(p.TextMuted).Width(110)
				ui.Text(c, r[1]).FontSize(12).Selectable().SingleLine().TextColor(p.TextSecondary)
			})
		}
	})
}
