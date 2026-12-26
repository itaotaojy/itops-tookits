# CLAUDE.md — IT Ops Toolkit 仓库速查（面向 AI Agent）

本文件是给在本仓库工作的 AI Agent 的「一页纸说明书」。改代码前先读这里，再按需读 `docs\toolbox-detailed-design.md`（主设计文档 v2）。

## 1. 项目一句话

Go + MyGo（原生自绘 UI）的 IT 运维桌面工具箱；复用旧项目 `mib-parser` 的 Python 解析后台（零改动），IPMI 仍由 Python 脚本驱动；**Syslog 解析 / 模板 / 发送 Mock 已为 Go 原生引擎（internal/syslog，Parser/Encoder/Transport 可插拔注册）**，并支持插件化动态扩展（独立可执行程序 + `plugin.yaml` + stdio NDJSON JSON-RPC）。

## 2. 环境与常用命令（Windows / PowerShell 7）

```powershell
cd it-ops-tookits
$env:GOPROXY = "off"            # 离线；依赖已在本地模块缓存（mygo v0.7.1、modernc sqlite、yaml.v3、x/text）
go build ./...
go vet ./...
go test ./...                   # 全部单测（appinit / cmd/demo-ping / store / proc / builtin/* / plugin / ui 离屏）
go run ./cmd/toolbox            # 启动 GUI（需要桌面会话，AI 一般无法直接验证，用 ui_test 代替）
.\package.ps1                   # vet + test + 交叉编译三平台（windows-x64 / linux-amd64 / linux-arm64）+ 各自 dist 目录与 zip
python tests\ipmi_mock_test.py  # Python 侧端到端（IPMI Mock 推演 + syslog 联动 + probe）
```

- Go：`D:\code_de\go`（go1.25.0，GOTOOLCHAIN=auto 自动用缓存的 go1.27.3 工具链）；GOPATH=`D:\code\go`。
- Python：**项目根 `.venv\Scripts\python.exe`**（Python 3.14.3，已装 pysnmp 7.1.32 / pysmi），宿主探测顺序见 `appinit.ResolvePython`（设置 `python_path` → `ITOPS_PYTHON` → 项目 `.venv` → PATH → Windows `py -3`，每个候选实测 `version_info >= (3, 11)`）。不要直接 `exec.LookPath("python")`：用户 PATH 里的 `WindowsApps\python.exe` 是应用商店占位别名，执行返回 9009。新增脚本纯标准库。
- MyGo 源码：`D:\code\go\pkg\mod\github.com\egoist\mygo@v0.7.1\`；查 API 读 `docs\ui\*.md` 或 `ui\api_gen.go`，离屏测试在 `ui\headless.go`（`ui.NewTester(view, w, h)`：`Frame()` / `Texts()` / `HasText()` / `Find()` / `Click(精确匹配 label 文本)` / `SetDark()` / `Image()`）。

## 3. 架构地图

| 路径 | 职责 | 改这里之前看 |
| --- | --- | --- |
| `cmd\toolbox\main.go` | 入口：`appinit.Init` → 注册 6 个内置工具 → `plugin.NewManager(...).LoadEnabled` → `ui.NewApp(...).Run()` | — |
| `cmd\demo-ping\main.go` | 示例插件（Go 标准库 + 模块内 `x/text` GBK 解码，协议参考实现）；`main_test.go` 覆盖 GBK 中文 ping 输出解析 | `docs\plugin-development.md` |
| `internal\appinit` | 数据目录（`ITOPS_DATA_DIR`）、SQLite、项目根（`ITOPS_ROOT` 或向上找 `python\mib_service.py`）、Python 解析顺序（设置 `python_path` → `ITOPS_PYTHON` → `.venv` → PATH → `py -3`，实测可执行且 ≥3.11，跳过 WindowsApps 占位） | — |
| `internal\store` | SQLite（modernc 纯 Go）：旧 5 表只读/沿用 + 新 4 表 `tool_runs` / `syslog_events` / `ipmi_records` / `tool_profiles`；全部幂等建表/迁移，迁移错误上抛不吞（R12） | 设计文档 §0.3 §2.5 §3.3 |
| `internal\proc` | 子进程托管：`proc.Start(ctx, Options{Program, Dir}, onEvent)` 逐行 NDJSON → `onEvent(map[string]any)`；Windows 进程树清理（job）、UTF-8/GBK 解码 | — |
| `internal\tool` | **Tool SPI**：`Tool{Descriptor(), Actions()}`；可选 `Lifecycle{Start,Stop,Status}`；`ViewForm/ViewTable/ViewLog/ViewTree`；`Field` kinds `text\|int\|bool\|enum\|textarea\|password`；`Sink{Log,Progress,Table,Toast,Refresh,Status}`；`Registry`（`Register/Has/Get/Unregister/List`）；`ParamString/ParamBool/ParamInt`；分组常量 `GroupParse="parse"`、`GroupMock="mock"`、`GroupPlugins="plugins"` | 设计文档 §4 |
| `internal\events` | 工具运行事件 | — |
| `internal\logging` | 软件自身运行日志：`logs/itops.log`（slog 文本，按天/5MB 归档，保留 3 天）、`logs/crash.log`（运行时未捕获崩溃堆栈，下次启动合并进 itops.log）；`Init/RecoverAndExit/SetLevel`，后台 goroutine 不直接读 Store | — |
| `internal\builtin\mibparse` | MIB 解析（驱动 `mib_service.py`，OID 树懒展开，导出） | 设计文档 §5 T05/T06 |
| `internal\builtin\snmpmock` | SNMP Mock（驱动 `snmp_mock.py`，配置档兼容旧 `mock_profiles` 表） | T07 |
| `internal\syslog` | Go 原生 Syslog 引擎（无 Python 依赖）：Parser / Encoder / Transport 三组可插拔注册表；RFC3164/RFC5424 解析、模板 DSL 编译 / probe / test、UDP/TCP/TLS 发送与本地自检 | — |
| `internal\builtin\syslog` | 三个内置工具，协议委托 `internal/syslog`：`syslog-parse`（解析 RFC3164/5424 → syslog_events，导出 CSV(BOM)/JSON）、`syslog-template`（粘贴单条日志字符串预解析模板 → 手改 → 回解析验证，不读文件）、`syslog-send`（UDP/TCP/TLS，模板池/限速/故障注入/自检，配置档存 tool_profiles） | 设计文档 §2 |
| `internal\builtin\ipmi` | `ipmi-parse`（`ipmi_parse.py`，mode local/bmc、fake_output、日志脱敏 `maskArgs`）、`ipmi-mock`（`ipmi_mock.py`，传感器行 10 列 `名称\|类型\|单位\|初值\|策略\|step\|range(lo-hi)\|warn\|crit\|hysteresis`，snapshot 500ms 节流，alert 行 level="alert"） | 设计文档 §3 |
| `internal\plugin` | `manifest.go` 清单校验；`runtime.go` stdio JSON-RPC（descriptor 15s 超时 / invoke 无超时 / log·progress·table 通知 / `{"ok":false}` 转错误）；`manager.go` Install/Enable/Disable/Uninstall/LoadEnabled/lock 文件（`plugins\plugins.lock.yaml`） | `docs\plugin-development.md` |
| `internal\ui` | `app.go`（主线程队列 `queue` + `drain`）、`nav.go`（三分组导航）、`toolhost.go`（工具页宿主：表单状态 `ts.forms[id]`、运行态 `ts.running[actionID]`）、`view_form.go`/`view_table.go`/`view_log.go`（日志 2000 行截断）/`view_tree.go`、`settings.go`（Python / ipmitool / 插件管理 / 主题 / 软件运行日志预览 / 目录；Python 探测后台 goroutine + R2 代次守卫）、`theme.go`、`icons.go` | 设计文档 §1、§4 |
| `internal\model` | 领域模型 + 时间工具 | — |
| `python\` | 旧 MIB/SNMP 脚本（零改动）+ `ipmi_parse.py`/`ipmi_mock.py` + 可选接收端 `syslog_test.py` + `samples\syslog\` + `tests\`；Syslog 解析/发送脚本已删除（见 `internal/syslog`） | 设计文档 §2 §3.1–3.2 |
| `tests\ipmi_mock_test.py` | IPMI Mock 端到端断言（60 tick、17 次告警、syslog 17/17、seed 复现、probe） | — |
| `examples\ping-batch\` | 示例插件成品（`plugin.yaml` + 三平台二进制：windows/amd64、linux/amd64、linux/arm64，由 `package.ps1` 重新构建） | — |

## 4. 新增一个内置工具（固定套路）

1. 在 `python\` 写纯标准库脚本（NDJSON 事件：`file_start` / `command_start` / `records`（分批 ≤500）/ `bad_line` / `file_error` / `command_error` / `done`，`emit` 写 stdout 要 `flush`，并 `try/except OSError: SystemExit(0)` 兼容宿主关管道）；需要 `--config-json` 深合并与 `--probe` 自检。
2. 在 `internal\builtin\<pkg>\` 实现 `Tool`：`Descriptor()` 声明 pages（form 带 buttons，actionID 对应 `Actions()`），`Actions()` 的 `Run(ctx, params, sink)` 里用 `proc.Start(ctx, proc.Options{Program: py, Dir: root}, onEvent)` 拉起脚本并翻译事件到 `sink`；长任务用 `tool.Sink` 推日志/表格，支持取消（`ctx.Done()` 时 `p.Stop()`）。脚本路径用 `filepath.Join(root, "python", "xxx.py")`（不要找 `appinit.ScriptPath`，那是 `*Core` 方法）。
3. 在 `cmd\toolbox\main.go` 的注册列表加入新工具；在 `internal\ui\ui_test.go` 的 `newTestApp` 同步注册。
4. 写 `xxx_test.go`（用 `tests\fake_service.py` 或 `tests\ipmitool_samples\` 这类离线桩，测试必须真跑 Python 子进程并断言事件/DB 结果）；需要 UI 覆盖就给 `ui_test.go` 加 `TestXxxThroughUI`。
5. 验证：`$env:GOPROXY="off"; go build ./...; go vet ./...; go test ./...`。

> Go 原生工具（如 Syslog）不走 Python 子进程：协议逻辑落在 `internal/<域>` 引擎包，`internal/builtin/<pkg>` 只做表单 / 配置档 / 落库 / 视图对接，动作里直接调用引擎方法并把回调事件翻译到 `sink`，取消用 `context.CancelFunc`。

## 5. MyGo 开发规约（R1–R13，违反即返工；出自 `deploy-toolkit-go\BUG_REVIEW_NOTES.md`）

- **R1 主线程独占**：`App` 与所有 state struct 字段只在 MyGo 主线程读写；后台 goroutine 只允许 `a.queue <- func(){...}` 投递，`view()` 每帧开头 `drain()`。
- **R2 异步过期守卫**：异步结果落地前比对 token（run/page 标识），不匹配丢弃。
- **R3 清理顺序**：停工具/关页面 = 先停子进程 → 停事件流 → 最后清 state。
- **R4 跨帧状态**：`ListState/ScrollState/...` 必须是 struct 字段；**换数据只换数据字段，禁止连 State 一起重建**。
- **R5 nil 语义**：`ui.List(c, nil, ...)` 表示不持久化滚动，依赖它的改动要跑对应 repro。
- **R6 循环捕获**：渲染闭包里 `x := x` 重新捕获。
- **R7 Key 稳定唯一**：`c.Key(...)` 不得冲突（index 与 id 拼接要区分）。
- **R8 Switch 下一帧写回**：局部副本，`if cur != a.field` 才持久化。
- **R9 帧重建=性能红线**：表格分页（SQLite LIMIT/OFFSET）、树懒展开、日志截断（2000 行 `maxLogLines`）。
- **R10 repro 测试先行**：UI bug 先写 `ui.NewTester` 用例再修。
- **R11 加列三处同步**：`CREATE TABLE`、迁移 `ALTER` 列表、所有 SELECT/INSERT/scan 列清单。
- **R12 不吞迁移错误**：建表/迁移错误记录并上抛。
- **R13 列名避关键字**：用 `group_name`、`tool_id` 这类命名。

## 6. 踩坑记录（写代码前扫一眼）

**MyGo / UI 测试**

- Tester 的 `Click(s)` 对 label 文本**精确匹配**并取树中**第一个**匹配节点：`Click("设置")` 会命中侧边栏；点击设置页某插件行的按钮前确认文案唯一（按钮「禁用」「卸载」每行只有一个时可用；多个插件存在时需通过 app 状态直接调用或先只装一个）。
- 设置页「已禁用」行的描述仍包含插件名（`description`），所以「禁用后导航消失」不能在设置页断言 `HasText(插件名)`；应先 `Click` 切到别的工具页再断言。
- 底部浮动 toast 已移除：`tool.Sink.Toast` 只用于让触发动作的按钮短暂高亮（`App.flashBtn` / `actFlash`，成功绿 / 失败红，约 1.8s），不再渲染任何浮层。测试里断言反馈请用页面内已有的就地文本（如状态条 / 日志行）或 `app.actFlash(toolID, actionID, rowID)`。
- 表单 bool 字段在 `args` 里是**真 bool**（`formState.params` 输出 bool），不是字符串；Go 测试填表单时 `fs.text[key]` 存文本、bool 存 `"true"`/`"false"` 但传给工具的是 bool，注意类型。
- `newTestApp` 用内存库 + 6 个内置工具 + 临时 `plugins` 目录；`app.toolStates[toolID].forms[formID]`、`.running[actionID]` 用来驱动/等待后台动作（配合 `tt.Frame()` 轮询）。
- 长任务运行期间 `ts.running[actionID] != nil`，`KindDone` 后清空；轮询结束条件用「running 为空 + 期望文本出现」。

**插件系统**

- Windows 下 `filepath.IsAbs("/usr/bin/x")` 为 **false**：禁止路径穿越/绝对路径要同时检查 `filepath.IsAbs`、`/` 前缀、`\` 前缀、`:`、`..`（`manifest.go` 已这样写）。
- 插件进程退出后 `call()` 必须**先** `select <-rt.closed` 返回「插件进程已退出」，`SendJSON` 失败后再查一次 closed；否则崩溃后调用会报 `write |1: file already closed`。
- 测试里「目录名≠清单名」必须真的给不同的目录名和 `plugin.yaml` 的 `name`，否则 `Enable` 会成功启动进程、exe 被占用导致 `TempDir` 清理 `Access is denied`；任何 Enable 成功的测试记得 `defer m.StopAll()`。
- `plugin_test.go` 的 fake 插件靠**工作目录**下的 `mode.txt` 控制行为（`proc.Start` 用 `Dir: 插件目录`），不要在 `proc.Start` 上加不存在的参数。
- `examples\ping-batch` 的二进制由 `package.ps1` 构建（windows/amd64、linux/amd64、linux/arm64 各一）；`TestPluginInstallRunDisableUninstallThroughUI` 在二进制缺失时会 `t.Skip`。

**Python / 子进程**

- 新脚本 `emit` 写 stdout 遇到管道关闭（`OSError`/`BrokenPipeError`）要安静退出 `SystemExit(0)`，否则宿主停止工具时脚本会刷 traceback。
- Syslog 解析 / 模板 / 发送均在 `internal/syslog` Go 引擎内完成，**不再拉起 Python 子进程**；自检 = `SelfProbe` 本地 UDP 自发自收一条并比对。
- Syslog PRI 合法范围 0–191，`<999>` 视为畸形行（引擎 `ParseLine` 返回 false，记 `bad_line`）。
- 引擎 SPI：新线格式实现 `Parser` 并 `RegisterParser`；新报文格式实现 `Encoder` 并 `RegisterEncoder`；新传输方式实现 `Transport` 并 `RegisterTransport`。
- `ipmi_parse.py` `bmc` 模式口令走环境变量 `IPMI_PASSWORD` + `ipmitool -E`，命令日志脱敏由 Go 侧 `maskArgs` 兜底；sensor 行兼容 `|` 与「≥2 空格」两种分隔。
- 服务型脚本用 python -u 或每行 lush=True，否则宿主收不到实时事件。
- 中文 Windows 的 ping 输出是 GBK/cp936（「时间<1ms」不是合法 UTF-8）：demo-ping 必须先 decodeOutput（x/text GBK 转码）再正则，否则真实桌面会把回包误判为「不可达」（英文/沙箱环境测不出来，cmd\\demo-ping\\main_test.go 有 GBK 回归用例）。
- 测试里找 Python 一律走 ppinit.ResolvePython（proc_test.findPython 已改为调用它）；只有 ITOPS_TEST_PYTHON 可强制覆盖。

## 7. 红线

1. `python\mib_parser.py`、`mib_service.py`、`snmp_mock.py`、`requirements.txt`、既有 5 表结构 **零改动**；需要改时停下汇报。
2. 新增 Python 脚本**纯标准库**，不改 `requirements.txt`。
3. IPMI Mock v1 不做 RMCP+ 协议仿真；插件不画 UI（宿主只给 form/table/log 原语）。
4. 表格分页、树懒展开、日志截断是硬要求（R9）。
5. 全部文案/注释/日志中文；Windows 优先。

## 8. 完成度与未验证项（截至最近一次交付）

- 已验证：`go build ./...`、`go vet ./...`、`go test ./...` 全绿（含 Syslog Go 引擎单测与内置工具端到端），并在「干净 PATH（仅 WindowsApps 占位 python）+ `package.bat`」场景复测通过；Python 端到端：`tests\ipmi_mock_test.py` ALL PASS、`ipmi_parse --fake-output` 30 条（sensor 8 / sel 4 / selinfo 5 / fru 13）。
- 未/待人工验证：真实桌面 GUI 启动 `go run ./cmd/toolbox`；真实 MIB 解析端到端（项目根 `.venv` 已含 pysnmp/pysmi，尚未在真机 UI 里完整跑一次解析）；真实 ipmitool 有硬件路径；真实 GUI 中安装 `examples\ping-batch` 的完整点击流（单测已覆盖同等流程）。
- 文档：本文件、`README.md`、`docs\plugin-development.md`、`docs\` 下三份设计文档。

## 9. 每次改完代码的验证清单

```powershell
$env:GOPROXY = "off"
go build ./... ; go vet ./... ; go test ./...
```

改了 Python 脚本时追加：`python tests\ipmi_mock_test.py`，以及对应脚本的 `--probe` / 样例文件冒烟。
改了 UI 时追加：`go test ./internal/ui/ -run 'TestNav|TestSwitch|TestSettings|TestSyslog|TestPlugin' -v`。