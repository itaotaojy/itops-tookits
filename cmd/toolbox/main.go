// IT Ops Toolkit —— 运维工具箱（Go + MyGo 原生 UI）。
//
// 启动流程：
//
//	appinit.Init（数据目录 / SQLite / 项目根）
//	→ tool.NewRegistry + 注册内置工具（MIB 解析、Syslog 解析、IPMI 解析、SNMP Mock、Syslog 发送、IPMI Mock）
//	→ plugin.NewManager(plugins 目录) + LoadEnabled（加载已启用插件）
//	→ ui.NewApp → App.Run（阻塞进入 MyGo 事件循环）
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"it-ops-tookits/internal/appinit"
	"it-ops-tookits/internal/builtin/ipmi"
	"it-ops-tookits/internal/builtin/mibparse"
	"it-ops-tookits/internal/builtin/snmpmock"
	"it-ops-tookits/internal/builtin/syslog"
	"it-ops-tookits/internal/logging"
	"it-ops-tookits/internal/plugin"
	"it-ops-tookits/internal/tool"
	"it-ops-tookits/internal/ui"
)

const appVersion = "1.0.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

func run() error {
	core, err := appinit.Init(appinit.Options{})
	if err != nil {
		return err
	}
	defer core.Close()
	// 后注册 → 先执行：panic 被 recover 时日志文件仍处于打开状态，可先写堆栈再退出。
	defer logging.RecoverAndExit()

	if core.RootDir == "" {
		// 项目根缺失时仍允许启动（设置页会提示），但后台脚本无法运行
		wd, _ := os.Getwd()
		core.RootDir = wd
	}

	reg := tool.NewRegistry()
	for _, t := range []tool.Tool{
		mibparse.New(core.Store, core.RootDir),
		syslog.NewParseTool(core.Store, core.RootDir),
		syslog.NewTemplateTool(core.Store, core.RootDir),
		ipmi.NewParseTool(core.Store, core.RootDir),
		snmpmock.New(core.Store, core.RootDir),
		syslog.NewSendTool(core.Store, core.RootDir),
		syslog.NewRecvTool(core.Store, core.RootDir),
		ipmi.NewMockTool(core.Store, core.RootDir),
	} {
		if err := reg.Register(t); err != nil {
			return fmt.Errorf("注册内置工具失败: %w", err)
		}
	}

	pluginsDir := filepath.Join(core.RootDir, "plugins")
	pl := plugin.NewManager(pluginsDir, reg)
	pl.LoadEnabled()

	app := ui.NewApp(core, reg, pl, appVersion)
	return app.Run()
}
