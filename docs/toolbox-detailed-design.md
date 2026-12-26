# IT Ops Toolkit 详细设计与任务计划 v2（面向 AI Agent 执行）

> 本文档是可独立执行的施工图。目标读者：
>
> **接手任一任务卡的 AI Agent / 工程师**
>
> 。
> 阅读顺序：§〇（现有代码契约）→ § 一（MyGo 框架规约，
>
> **违反即返工**
>
> ）→ § 二 /§ 三（新工具设计）→ § 四（接口契约）→ § 五（任务卡）。
> 上层架构（菜单 / 分层 / SPI 概念）见 
>
> `toolbox-architecture.md`
>
> ；本文不重复。
> 凡标注「必须」「零改动」「验收」的条目不允许裁剪或变通。



***

## 〇、执行前必读：现有代码契约（全部已核实，附出处）

### 0.1 目录与角色



```
mib-parser\           ← 主项目目录
├── main.py / mib_parser.py          # MIB 解析 CLI 与核心【零改动】
├── mib_service.py                   # 解析子进程服务：NDJSON 事件流【零改动】
├── snmp_mock.py                     # SNMP mock agent【零改动】
├── snmp_mock_test.py / smoke_agent.py / mock_config.example.toml  # 验证脚本【零改动】
├── requirements.txt                 # pysmi-lextudio + pysnmp【零改动】
├── .venv\                           # Python 虚拟环境（python.exe 在 .venv\Scripts\）
├── app\                             # 旧 Tauri 客户端【验收前不删不改】
├── tmp\                             # 各厂商 MIB 文件库（测试数据）
└── refactor-plan.md / toolbox-architecture.md / toolbox-detailed-design.md  # 前序文档
```

参考项目（只读，作为蓝本抄实现，不复制代码本身）：



```
deploy-toolkit-go\    ← 架构蓝本 + 框架规约来源
Mayoi-itao\            ← 树/搜索/快捷键 UI 细节参考
```

### 0.2 子进程托管契约（新 Python 脚本必须逐条遵守）



| #  | 契约                                                                                                               | 出处（先例）                                        |
| -- | ---------------------------------------------------------------------------------------------------------------- | --------------------------------------------- |
| C1 | 宿主 spawn `python <脚本> --config-json <临时文件> --ndjson`；探测用 `--probe`（stdout 输出单行 JSON 后退出）                         | snmp\_mock.py L29-32、mock\_runner.rs L121-277 |
| C2 | 脚本入口必须 `sys.stdout.reconfigure(encoding="utf-8")` + `sys.stderr.reconfigure(...)`（Windows 管道默认 GBK）              | snmp\_mock.py L66-67                          |
| C3 | `emit(payload)` = `json.dumps(ensure_ascii=False) + "\n"` + **立即 flush**                                         | mib\_service.py L42-44                        |
| C4 | 库或循环内部的 print 必须 `contextlib.redirect_stdout(sys.stderr)` 包住，禁止污染 stdout NDJSON 流                                | mib\_service.py L92                           |
| C5 | CLI 参数命名 = TOML 同名项的 kebab-case（`--max-rate` ↔ `max_rate`）；`--config` 读 TOML、`--config-json` 读完整 JSON，命令行参数优先于两者 | snmp\_mock.py L695-727                        |
| C6 | 宿主停止 = Windows `taskkill /T /F /PID <pid>` 杀进程树；`stopped` 事件只在正常结束时发，被杀不发                                        | mock\_runner.rs L54                           |
| C7 | 事件命名沿用现有风格：`file_start / records / file_error / done / started / stopped / request / snapshot / alert`           | mib\_service.py + snmp\_mock.py               |
| C8 | 单条数据失败不中断批次（file\_error /command\_error 后继续下一项）                                                                  | mib\_service.py L82-109                       |

### 0.3 数据库事实



* 位置：`%APPDATA%\com.whst-t.mib-parser\mib_parser.db`（代码内 `Path.home()/"AppData"/"Roaming"/"com.whst-t.mib-parser"/"mib_parser.db"`，snmp\_mock.py L72-73）。

* 既有 5 表：`parse_tasks / parse_files / oid_entries / settings / mock_profiles`，**建表 DDL 以&#x20;**`app/src-tauri/src/db.rs`**&#x20;为准一字不改移植到 Go store**。

* Go 侧选 `modernc.org/sqlite`（纯 Go 无 CGO，deploy-toolkit-go 同款）。

### 0.4 Python 解释器解析顺序（Go 宿主实现）

`设置页 python_path → 项目根 .venv\Scripts\python.exe → PATH 的 python/python3`；每次 spawn 前探测 `python --version`，失败报「未找到 Python 解释器，请到设置页配置」。参考 deploy-toolkit-go `internal/build/python.go` 的 `venvPython()`（Windows 下先 `Scripts\python.exe` 后 `Scripts\python`）。



***

## 一、MyGo 框架开发规约（提炼自 deploy-toolkit-go BUG\_REVIEW\_NOTES.md，违反即返工）

> 来源文档：
>
> `deploy-toolkit-go\BUG_REVIEW_NOTES.md`
>
> 。以下 R1–R13 是该项目踩坑后的成文规约；每张任务卡会引用适用的 R 编号。

### 1.1 线程与状态模型



* **R1（主线程独占）**：`App` 及所有 `xxxState` 结构的字段仅 MyGo 主线程读写。后台 goroutine 一律 `a.queue <- func(){...}`（或入队函数）投递到主线程执行；`view()` 每帧开头 `drain()` 清空队列。参考蓝本 `internal/ui/app.go` L66-78 的 `mu / services / queue` 三件套与 `pump()` 注释。

* **R2（异步过期守卫）**：任何异步结果（子进程事件、DB 查询回调）落地前必须比对请求时记录的 token（如 `taskID+序号`、`页面签名`），不匹配直接丢弃。反例：远程目录浏览结果写回已切换 / 已关闭的页面（BUG\_REVIEW\_NOTES § 一.3、B7）。

* **R3（清理顺序）**：关闭页面 / 停止工具时：先停子进程 → 停事件流读取 → 最后才把 state struct 清零。顺序颠倒会让后台结果写回已销毁状态（BUG\_REVIEW\_NOTES § 一.3）。

* **R4（跨帧状态）**：`ScrollState / ListState / GridState` 等必须是 `App` 或 state struct 的**字段**，绝不能是 view 渲染函数的局部变量（每帧重建 = 滚动丢失 / 渲染失败）。**换数据时只替换数据字段，禁止连 State 字段一起重建**—— 这就是 toolkit 510c09f 修复的「目录切换后列表不渲染」bug 的根因。

* **R5（nil 语义）**：`ui.List(c, nil, ...)` 传 nil 表示该列表不持久化滚动状态，框架容忍 nil。依赖此语义的代码改动必须跑对应 repro 测试（蓝本 B8 提醒）。

### 1.2 MyGo 控件惯例



* **R6（循环捕获）**：渲染闭包里的循环变量必须重新捕获（`x := x` 写法），新建循环渲染一律沿用。

* **R7（Key 稳定唯一）**：`c.Key(...)` 必须稳定且全局唯一；用 index 拼接的 key 注意与 id 拼接的冲突。

* **R8（Switch 下一帧写回）**：开关类控件用「局部副本 + `if cur != a.field` 才持久化」的模式，不在闭包里直接改 App 字段（蓝本 `schedulerPauseCard` 范式）。

* **R9（帧重建 = 性能红线）**：MyGo 每帧重建控件树。**任何视图严禁一次渲染万级行**：表格必须分页（SQLite LIMIT/OFFSET）、树必须懒展开（子树按需构建）、日志流保留上限（参照蓝本 2000 行截断）。这不是优化项，是硬性要求。

* **R10（repro 测试先行）**：修 UI bug 先写 repro 测试再修。测试范式：`ui.NewTester(app.view, w, h)` + `tt.Frame()` 驱动渲染断言（`HasText` 等），见蓝本 `screens_test.go` / `remote_browser_repro_test.go`。

### 1.3 存储与数据



* **R11（三处同步）**：给现有表加列时必须同步改三处：`CREATE TABLE` 建表、迁移 `ALTER TABLE` 列表、**所有** SELECT/INSERT/scan 的列清单（漏一处 = 运行期 scan 报错）。本计划的新域一律建新表，但此规约适用于后续任何加列。

* **R12（不吞迁移错误）**：建表 / 迁移的错误**必须**记录日志并上抛，禁止照抄蓝本 store.go「ALTER 错误一律静默吞掉」的做法（蓝本 B9 的教训：真实迁移失败无感知）。

* **R13（列名规避关键字）**：新表列名避开 SQL 关键字邻近词（蓝本 `group` → `group_name` 的先例；本计划已用 `tool_id` 等）。

### 1.4 已踩坑速查（开发时自查）



| 症状                   | 根因                            | 对应规约  |
| -------------------- | ----------------------------- | ----- |
| 列表 / 表格切换数据后不渲染或滚动错乱 | 连 ListState/ScrollState 一起重建了 | R4    |
| 后台结果写回「幽灵页面」，界面卡在加载中 | 异步结果无过期守卫 / 清理顺序错误            | R2 R3 |
| 偶发 panic 或数据错行       | 闭包捕获了循环变量                     | R6    |
| 部分列表渲染了另一列表的缓存内容     | Key 拼接冲突                      | R7    |
| 万级 OID 表格掉帧          | 未分页 / 未懒加载                    | R9    |
| UI bug 修完又复现         | 没写 repro 测试                   | R10   |



***

## 二、Syslog 工具详细设计

> **实现状态（更新）**：Syslog 解析 / 模板 / 发送 Mock 为 **Go 原生引擎** `internal/syslog`（Parser / Encoder / Transport 三组可插拔注册表），内置工具 `builtin/syslog` 直接调用引擎，不拉起 Python 子进程；原 `syslog_parse.py` / `syslog_mock.py` / `syslog_mock_config.example.toml` 已从仓库删除。`syslog_test.py` 保留为可选独立接收端。

### 2.1 解析器（Go 引擎 `internal/syslog`）

**入口**：`syslog.ParseLine(line, year)` 按注册顺序尝试各 `Parser`；工具层经 `CollectFiles` / `ReadLines` 收集 `*.log` / `*.txt` / 无扩展名文件后逐行解析。

**解析规则**：



1. 行首 `<PRI>`：`facility = pri // 8`，`severity = pri % 8`。

2. RFC3164（经典 BSD）正则：

   `^<(?P<pri>\d{1,3})>(?P<ts>\w{3}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+(?P<host>\S+)\s+(?P<tag>[^:\[\s]+)(?:\[(?P<pid>\d+)\])?:?\s*(?P<msg>.*)$`

   无年份补当前年；时间解析失败保留原文进 `raw`。

3. RFC5424 正则：

   `^<(?P<pri>\d{1,3})>(?P<ver>\d)\s+(?P<ts>\S+)\s+(?P<host>\S+)\s+(?P<app>\S+)\s+(?P<procid>\S+)\s+(?P<msgid>\S+)\s+(?P<sd>\[.*?\]|-)\s*(?P<msg>.*)$`

4. 识别顺序：先试 RFC5424 → 再试 RFC3164 → 都失败计入 `failed` 并发 `bad_line`（保留 raw）。

**NDJSON 事件**（records 每 500 条一批）：



```
{"event":"file_start","file":"router.log"}
{"event":"records","file":"router.log","events":[{"ts":"2026-12-22T10:00:01","host":"rt-01","facility":23,"severity":6,"tag":"BGP","content":"...","raw":"<190>Dec 22 ..."}]}
{"event":"bad_line","file":"router.log","raw":"garbage..."}
{"event":"file_error","file":"router.log","error":"..."}
{"event":"done","total":12834,"failed":12,"files":3}
```

### 2.2 发送器（Go 引擎 `internal/syslog`）

**配置**（`syslog.Config`，与配置档 JSON 同构，无 TOML）：

```json
{
  "server":   {"host": "127.0.0.1", "port": 514, "transport": "udp", "max_rate": 100, "duration": 0},
  "message":  {"format": "rfc3164", "hostname": "mock-router-01", "facility": 23, "severity": 6, "tag": "mockd", "procid": "-"},
  "templates": [
    {"pattern": "interface {ifname} link down, port {port}", "severity": 3, "weight": 1},
    {"pattern": "BGP neighbor {ip} went to {bgpstate}", "weight": 3}
  ],
  "chaos": {"truncate": 0.05, "bad_pri": 0.02, "non_standard": 0.03}
}
```

**实现流程**：选模板（加权随机）→ 变量替换（基础：`{seq}` 自增、`{ts}` 当前时间、`{ifname}`、`{port}`、`{ip}`、`{bgpstate}`、`{hostname}`；防火墙会话/DNS 风格：`{ip_src}` 内网 IP、`{ip_dst}` 公网 IP、`{port_src}` 随机高端口、`{session_id}`、`{serial}`、`{domain}`、`{dns_host}`、`{dns_type}`、`{dns_rcode}`、`{dns_trans_id}`、`{dns_ttl}`、`{dns_len}`、`{unixtime}`、`{unixtime_ms}`、`{session_time}`、`{sess_nth}`、`{duration}`、`{action}`、`{zone_src}`、`{zone_dst}`、`{locale_dst}`、`{app_risk}`；未识别变量原样保留）→ 组装 `PRI + 时间戳 + host + app-name + procid + msg`（RFC5424 时间戳为本地时区微秒格式，PROCID 可取配置值）→ 按 chaos 比例注入故障 → 令牌桶限速发送。tcp/tls 为长连接（断线重连并发 `error` 事件）；udp 无连接逐包发。

**NDJSON 事件**：



```
{"event":"started","host":"127.0.0.1","port":514,"transport":"udp","templates":3,"max_rate":100}
{"event":"sent","seq":123,"severity":3,"size":88}
{"event":"error","error":"connection refused"}
{"event":"stopped","reason":"normal","sent_total":1234,"duration_s":12.3}
```

**自检**：`syslog.SelfProbe` 起一次性 UDP 监听（随机端口）→ 发 1 条 → 收包比对 → 返回 `{"ok":true,"sent":"<190>...","received":"<190>...","latency_ms":1}`（用途：发送工具自检按钮）。

### 2.3 `syslog_test.py`（接收端验证脚本，纯标准库）



```
python syslog_test.py --port 1514 --udp --count 100 --json
```

监听并收 N 条（或 Ctrl+C 停止），输出统计 JSON：总条数、可解析条数、facility/severity 分布、首尾样例。**角色等同 snmp\_mock\_test.py，是 syslog\_mock 的验收工具。**

### 2.4 Go 侧（`internal/builtin/syslog/`，两个 Tool）



* `SyslogParseTool`：Page = 表单（目录 / 文件选择）+ 表格（syslog\_events 分页，severity 0-7 着色、facility/severity/content 筛选）+ 日志（解析进度流）。Action：`parse`。

* `SyslogSendTool`：Page = 表单（目标 / 速率 / 模板列表编辑）+ 日志（sent 流）。Lifecycle `start/stop` 注册全局任务抽屉；Action `probe`。

### 2.5 数据表（幂等）



```
CREATE TABLE IF NOT EXISTS syslog_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL,
    ts TEXT NOT NULL DEFAULT '', host TEXT NOT NULL DEFAULT '',
    facility INTEGER NOT NULL DEFAULT 0, severity INTEGER NOT NULL DEFAULT 0,
    tag TEXT NOT NULL DEFAULT '', content TEXT NOT NULL DEFAULT '', raw TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_syslog_run ON syslog_events(run_id);
CREATE INDEX IF NOT EXISTS idx_syslog_sev ON syslog_events(severity);
```



***

## 三、IPMI 工具详细设计

### 3.1 `ipmi_parse.py`（解析器，纯标准库，调用外部 ipmitool）

**工具链解析**：`设置 ipmitool_path → PATH`；启动时探测 `ipmitool -V`，缺失报可读错误（含下载指引 [https://github.com/ipmitool/ipmitool/releases](https://github.com/ipmitool/ipmitool/releases)）。

**CLI**：



```
python ipmi_parse.py parse --mode local                          # 本机 KCS 通道
python ipmi_parse.py parse --mode bmc --host 10.0.0.5 --user admin --password calvin
python ipmi_parse.py probe --mode bmc --host ... --user ... --password ...   # 连通性（单行 JSON）
python ipmi_parse.py probe --mode local                          # 本机通道可用性
```

**子命令与解析规则**（每条命令输出 `command_start` → `records` → 完成事件；`-I lanplus` 用于 bmc 模式）：



| ipmitool 命令   | 输出解析要点                                               | record\_kind |
| ------------- | ---------------------------------------------------- | ------------ |
| `sensor list` | 空格≥2 分列；列：ID / 类型 / 读取值 / 状态 / 单位 + 阈值组；`ns`（无读数）行保序 | sensor       |
| `sel list`    | `\|` 分隔：序号 / 日期 / 时间 / 传感器名 / 事件描述 / 方向              | sel          |
| `sel info`    | `键: 值` 逐行成一条 summary record                          | selinfo      |
| `fru print`   | `field : value` 或缩进块，按产品名分段                          | fru          |



* 子进程 stdout 逐行管道读（ipmitool 输出为 ASCII，仍统一 reconfigure utf-8 防御）。

* 某命令非零退出 → `command_error`（带 stderr 尾部 200 字），**不中断其余命令**（契约 C8）。

**NDJSON 事件**：



```
{"event":"command_start","kind":"sensor","cmd":"ipmitool sensor list"}
{"event":"records","kind":"sensor","records":[{"name":"CPU0 Temp","value":"45","units":"degrees C","status":"ok","entity":"","raw":"..."}]}
{"event":"command_error","kind":"sel","error":"Unable to open ..."}
{"event":"done","records":120,"failed":0,"commands":4}
```

### 3.2 `ipmi_mock.py`（传感器 / SEL 模拟器，纯标准库）

**范围决策（执行者必须遵守）**：v1 **不做 RMCP+/IPMI-over-LAN 协议级 BMC 仿真**（Windows 无回环通道 + RAKP 认证工作量不成比例；测试诉求由数据导出 + syslog 告警联动覆盖）。协议级仿真 = v2 插件，**不得在 v1 引入任何第三方协议栈依赖**。

**TOML 配置**（交付 `ipmi_mock_config.example.toml`）：



```
[sim]
tick = 1.0                    # 刷新周期秒
seed = 42                     # random 种子（可复现）
export_dir = "exports/ipmi-mock"   # 相对项目根
export_csv = true             # sdr.csv（列序与 ipmitool sensor list 一致）
export_json = true            # sensors.json（结构化快照）

[syslog]
enabled = true                # 越限/恢复事件转发 syslog
host = "127.0.0.1"
port = 514
transport = "udp"
facility = 23
severity = 3                  # alert 默认严重级

[[sensors]]
name = "CPU0 Temp"
type = "temperature"
units = "degrees C"
value = 45
strategy = "sine"              # fixed | increment | random | sine | alert-toggle
step = 1                       # increment 步长 / alert-toggle 切换周期(tick)
range = [38, 62]               # random/sine 值域
thresholds = { warn = 60, crit = 65 }
alert_hysteresis = 2           # 恢复迟滞：回到 warn-2 以下才算恢复

[[sensors]]
name = "Fan 1"
type = "fan"
units = "RPM"
value = 5200
strategy = "sine"
range = [4800, 6100]
```

**值策略（每 tick）**：`fixed` 不变；`increment` `value += step`（越界回卷 range \[0]）；`random` range 均匀取值；`sine` `range[0] + (range[1]-range[0]) * (0.5+0.5*sin(2π*tick/60))`；`alert-toggle` 每 `step` 个 tick 在正常值 / 越限值间跳变（专测告警路径）。

**阈值状态机**：ok →（>warn）warn →（>crit）crit；恢复需低于 `warn - hysteresis`。**仅状态迁移时发事件**（避免每 tick 刷屏）。告警消息模板：`ipmi_alert(host=<hostname>, sensor="CPU0 Temp", reading="66", status="Upper Critical going high")`—— 放模块级函数，两个 mock 脚本各自内联实现，不跨文件 import（保持单文件惯例）。

**三输出通道**（每 tick）：



1. 写 `export_dir/sensors.json`（整体覆盖）+ `sdr.csv`（首行表头，列序同 `ipmitool sensor list`）；写失败 → `error` 事件，不退出。

2. syslog 联动：状态迁移时 socket 直发（复用 \[syslog] 配置）。

3. NDJSON 快照流：



```
{"event":"started","sensors":2,"tick":1.0,"export_dir":"exports/ipmi-mock"}
{"event":"snapshot","t":"...","sensors":[{"name":"CPU0 Temp","value":"46.2","status":"ok","units":"degrees C"}]}
{"event":"alert","sensor":"CPU0 Temp","from":"ok","to":"crit","value":"66.1"}
{"event":"stopped","reason":"normal"}
```

**probe 模式**：`--probe` 跑 1 个 tick → 校验 export\_dir 文件生成且可解析 → 单行 `{"ok":true,"files":["sdr.csv","sensors.json"],"sensors":2}`。

**Go UI**：`IpmiMockTool` 表单 = 传感器清单编辑（列表控件增删改行：name/type/units/value/strategy/range/thresholds）→ 序列化为 JSON 进 `--config-json`；「实时值」视图 = LogStreamView 消费 snapshot + alert 行高亮。

### 3.3 数据表（幂等）



```
CREATE TABLE IF NOT EXISTS ipmi_records (
    id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL,
    record_kind TEXT NOT NULL,   -- sensor | sel | selinfo | fru
    name TEXT NOT NULL DEFAULT '',
    value TEXT NOT NULL DEFAULT '', units TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '', entity TEXT NOT NULL DEFAULT '',
    raw TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ipmi_run ON ipmi_records(run_id);
CREATE INDEX IF NOT EXISTS idx_ipmi_kind ON ipmi_records(record_kind);
```

通用表 `tool_runs`（run 记录）/ `tool_profiles`（模拟类配置档）按 `toolbox-architecture.md` § 四 DDL 原样实现。



***

## 四、Go 宿主接口契约（实现者照抄）



```
// internal/tool/tool.go —— 内置与插件的统一 SPI
type Descriptor struct {
    ID    string   // kebab-case，如 "syslog-send"
    Group string   // "parse" | "mock" | "plugins"
    Name  string   // 中文显示名
    Icon  string   // lucide 图标名
    Kind  string   // "builtin" | "plugin"
    Pages []Page
}
type Page struct {
    ID    string   // 页内唯一
    Title string
    Views []ViewSpec
}
type ViewSpec struct {
    Kind  string     // "form" | "table" | "log" | "tree" | "probe"
    Form  *FormSpec  // Kind=form 时非 nil
    Table *TableSpec // Kind=table（分页+筛选定义）
    Log   *LogSpec   // Kind=log（着色：error红/warn黄/alert高亮）
}
type Action struct {
    ID          string
    Label       string
    PageID      string         // 表单提交按钮挂载页
    Schema      *InputSchema   // 与 plugin.yaml inputs 同构 → 动态表单
    LongRunning bool           // true → 全局任务抽屉显示，必须可停
    Run         func(ctx context.Context, params map[string]any, sink Sink) error
}
type Sink interface {
    Progress(cur, total int)
    Log(level, line string)   // info | warn | error
    Table(cols []string, rows [][]string)
    Toast(msg string, ok bool)
}
// 长时服务型工具（SNMP/Syslog/IPMI mock）另实现：
type Lifecycle interface {
    Start(ctx context.Context, params map[string]any, sink Sink) error
    Stop() error
    Status() string  // "running:<pid>" | "stopped" | "starting"
}
```

**插件运行时协议 v1**（stdio NDJSON JSON-RPC，借鉴 deploy-toolkit-go `internal/plugin/runtime.go`）：



```
宿主→插件: {"jsonrpc":"2.0","id":1,"method":"descriptor"}
         {"jsonrpc":"2.0","id":2,"method":"invoke","params":{"action":"run","args":{...}}}
         {"jsonrpc":"2.0","method":"stop","params":{...}}     // notification 无响应
插件→宿主: {"jsonrpc":"2.0","result":{"descriptor":{...}},"id":1}
         {"jsonrpc":"2.0","method":"log","params":{"level":"info","line":"..."}}
         {"jsonrpc":"2.0","method":"table","params":{"cols":[...],"rows":[...]}}
         {"jsonrpc":"2.0","method":"done","params":{"ok":true}}
```

宿主把 `log/table/...` 通知直译为 Sink 调用 → **插件页面零 UI 代码**。插件进程意外退出 → 该插件所有进行中 Action 标记失败 + toast（不自动重启）。



***

## 五、任务计划（15 张卡，按依赖排序执行）

**执行规则**：



1. 每张卡自包含：按「前置阅读 → 新建文件 → 实现步骤 → 验收」顺序做；验收命令必须实际执行且输出符合预期才算过卡。

2. 卡引用的规约（R\*/C\*）是验收的一部分，代码评审时逐条对照。

3. Python 线（T09-T13）与 Go 线（T02-T08）可并行；任一线先动工即可。

4. 所有命令默认在项目根 `mib-parser` 执行；Python 用 `.venv\Scripts\python.exe`；Go 命令在 `client-go\` 子目录执行。

### 总览与依赖



```
T01 基线冻结
 └→ T02 Go骨架+store ─→ T03 proc引擎 ─→ T04 SPI+toolhost ─→ T05 MIB任务页 ─→ T06 结果浏览页 ─→ T07 SNMP Mock ─→ T08 插件系统
T09 syslog 解析（Go 引擎）─→ T11 Go Syslog工具     T12 ipmi_parse ─→ T14 Go IPMI解析
T10 syslog 发送+接收端 ─→ T11（复用）               T13 ipmi_mock ─→ T15 Go IPMI Mock
全部绿 ─→ T16 打包/文档/归档
```



| 线      | 卡       | 估时                |
| ------ | ------- | ----------------- |
| 基线     | T01     | 0.5d              |
| Go 外壳  | T02-T08 | 8d                |
| Syslog | T09-T11 | 2.5d              |
| IPMI   | T12-T15 | 3d                |
| 收尾     | T16     | 1d                |
| **合计** |         | **15d（双线并行～11d）** |



***

### T01 基线冻结（0.5d）



* **目标**：固定验收基准，供 T05-T07 回归对照。

* **步骤**：

1. 用旧客户端（`app\`，`npm run tauri dev` 或已装版）逐条执行 8 条冒烟清单（refactor-plan.md § 六），每条截图或文字记录。

2. 拷贝 `%APPDATA%\com.whst-t.mib-parser\mib_parser.db` → `tests\baseline.db`（回归测试库）。

3. 确认 `.venv` 可用：`.venv\Scripts\python.exe -c "import pysnmp, pysmi; print('ok')"`。

* **产出**：`docs\baseline-smoke.md`（8 条清单的结果记录）。

* **验收**：清单文档存在且 8 条全部记录（含失败项的原因 —— 失败也要记，作为已知问题基线）。



***

### T02 Go 工程骨架 + store 层（1d）



* **前置阅读**：deploy-toolkit-go `cmd\toolkit\main.go`（入口范式）、`internal\appinit\appinit.go`、`internal\store\store.go`；本项目 `app\src-tauri\src\db.rs`（DDL 唯一来源）。

* **新建文件**：



```
client-go\go.mod                # module it-ops-tookits；require mygo v0.7.1、modernc.org/sqlite
client-go\mygo.json             # name="IT Ops Toolkit"，main=./cmd/toolbox，out=build
client-go\cmd\toolbox\main.go   # 入口：appinit.Init → ui.NewApp(core) → app.Run()
client-go\internal\appinit\appinit.go  # 数据目录（沿用 %APPDATA%\com.whst-t.mib-parser）、日志、单实例、DB 打开
client-go\internal\store\store.go      # 连接池 + 旧 5 表 DDL（db.rs 一字不改）+ 新 4 表 DDL（§2.5/§3.3/tool_runs/tool_profiles）
client-go\internal\store\queries.go    # settings/tasks/mock_profiles CRUD（先建这三个域的）
client-go\internal\model\model.go       # ParseTask/OidEntry/MockProfile/ToolRun 结构体
```



* **实现步骤**：

1. `go mod init it-ops-tookits` → `go get github.com/egoist/mygo@v0.7.1`、`go get modernc.org/sqlite`。

2. store：连接串 `file:<path>?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)`，`db.SetMaxOpenConns(1)`（SQLite 单写者，对齐 db.rs L24 注释）；建表 / 建索引幂等执行；**错误必须上抛（R12）**。

3. main.go：单实例锁（蓝本 `ui.ClaimSingleInstance` 思路，可先用 `CreateMutex` 简版）→ appinit → 起一个空白 MyGo 窗口。

* **验收**：



```
cd client-go
go vet ./...                          # 无告警
go test ./internal/store/ -v          # 用例：①内存库(:memory:)建表幂等（init 两次不报错）
                                      # ②settings upsert 读回 ③插 parse_tasks 后分页查询
                                      # ④mock_profiles 唯一约束生效（重名报错）
go run ./cmd/toolbox                  # 空窗口出现、%APPDATA% 下库文件生成、再次启动被单实例拦
```

另用真实库回归：`go run ./cmd/toolbox` 前 make 一份 `tests\baseline.db` 副本放数据目录路径 → 启动无报错、旧表数据可查（后续卡做 UI 才可见）。



* **规约对照**：R11 R12 R13。



***

### T03 子进程引擎 internal/proc（1d）



* **前置阅读**：本项目 `app\src-tauri\src\runner.rs` 与 `mock_runner.rs`（spawn/kill/ 读行逻辑 = Go 版规格）；deploy-toolkit-go `internal\build\exec.go`、`exec_windows.go`、`exec_decode.go`。

* **新建文件**：`internal\proc\proc.go`（spawn / 行读 / 取消）、`internal\proc\ndjson.go`（逐行 JSON 解码）、`internal\proc\decode_windows.go` + `decode_other.go`（GBK→UTF-8：[golang.org/x/text/encoding/simplifiedchinese](https://golang.org/x/text/encoding/simplifiedchinese)，仅 Windows 编译）、`tests\fake_service.py`（假 Python 脚本：输出固定事件序列、可注入 GBK 行、可 sleep 供取消测试）。

* **实现步骤**：

1. `type Proc struct`：`Start(ctx, program, args, cwd)`；stdout 逐行读（`bufio.Scanner` 提高缓冲到 1MB）；stderr 单独 goroutine 收集尾部 200 行。

2. 取消：`ctx.Done()` → Windows `taskkill /T /F /PID`（C6）；等待进程退出、回收 goroutine（R3：先停读、再清状态）。

3. NDJSON：每行 `json.Unmarshal` 失败 → 转成 `{"event":"bad_line","raw":...}` 上抛（不中断）。

4. 回调：`OnEvent(map[string]any)`，事件经 queue 投递主线程（R1）。

* **验收**：



```
go test ./internal/proc/ -v     # fake_service.py 驱动：
                                # ①事件顺序严格有序 ②sleep 期间 cancel → 1s 内进程树消失（Get-Process 查无残留 python）
                                # ③GBK 行解码成功 ④stderr 非零退出码与 stderr 尾部可见 ⑤非 JSON 行变 bad_line 不中断
```



* **规约对照**：C2 C3 C6 C8、R1 R3。



***

### T04 Tool SPI + toolhost + 通用视图（1.5d）



* **前置阅读**：deploy-toolkit-go `internal\ui\app.go`（App/queue/pump/drain 范式，L66-120 注释必读）、`internal\ui\theme.go`；本文 § 四接口契约。

* **新建文件**：`internal\tool\tool.go`（§ 四全部接口）、`internal\ui\app.go`（外壳：导航 / 页签 / 任务抽屉 /toast）、`internal\ui\toolhost.go`（按 Descriptor 渲染页面）、`internal\ui\views\form.go|table.go|log.go`（三种通用视图）、`internal\ui\nav.go`、`internal\tool\registry.go`（ToolRegistry）。

* **实现步骤**：

1. App：照抄蓝本线程模型 ——`mu sync.Mutex` + `queue []func()` + 每帧 `drain()`；事件泵 goroutine 收 UiEvent → 入队（R1）。

2. 导航按 `registry.Descriptors()` 分组渲染（parse/mock/plugins 三组可折叠）。

3. toolhost：Descriptor.Pages → 页签；ViewSpec.Kind → 实例化对应视图；表单视图由 Schema 动态生成控件（string/int/bool/enum/list 五种类型先行）+ 提交按钮触发 Action.Run。

4. 视图状态规约：`TableViewState{ScrollState, GridState}`、`LogViewState{ScrollState, lines []logLine}` **全部挂在 toolhost 的 per-tool state struct 字段**（R4）；日志上限 2000 行环形截断（R9）。

5. 表格分页：ViewSpec.Table 定义 page size；翻页 → Action 层回调查 store（LIMIT/OFFSET）→ `sink.Table`。

6. **写一个假内置工具** `internal/builtin/demo/demo.go`（Descriptor + 一个 Action：sink.Log 3 行 + sink.Table 10 行）用于本卡验收与 T04 回归。

* **验收**：



```
go test ./internal/ui/ -v    # ①ui.NewTester 驱动：导航分组渲染含 demo 工具
                            # ②表单提交后日志视图出现 3 行 ③表格翻页第 2 页内容正确
                            # ④同一工具页签来回切换，滚动位置保留（R4 的行为断言）
```



* **规约对照**：R1 R4 R6 R7 R8 R9 R10。



***

### T05 MIB 解析工具（1.5d）



* **前置阅读**：`app\src-tauri\src\commands.rs`（start\_parse/cancel\_parse/list\_tasks/delete\_task/get\_task\_files 的行为规格）、`app\src\views\TasksView.vue`（交互对照）；本项目 `mib_service.py`（事件 schema）。

* **新建文件**：`internal\builtin\mibparse\tool.go`（Descriptor：parse 组 1 页 3 视图）、`internal\builtin\mibparse\actions.go`、`internal\builtin\mibparse\store.go`（parse\_tasks/parse\_files 写入）。

* **实现步骤**：

1. Action `parse`：spawn `mib_service.py parse --dir <dir> [--no-http]`；事件映射：`file_start→日志行`、`file_result→批量写 oid_entries`（主线程外批量事务插入，500 条 / 批）、`file_error→日志行+计数`、`done→收尾更新 parse_tasks`。

2. Action `cancel`：ctx 取消 → taskkill（T03 引擎）。

3. 表格视图：任务列表（分页 + 搜索 + 删除 + 展开文件明细）；进度行实时更新（queue 投递）。

4. 历史任务从旧库直读（`tests\baseline.db` 回归）。

* **验收**（对照 `docs\baseline-smoke.md` 逐条）：



```
.venv\Scripts\python.exe main.py --all tmp\all_mibs --output-dir tmp\out   # 先确认 Python 侧仍正常（零改动回归）
go run ./cmd/toolbox   # UI：选 tmp\all_mibs 解析 → 进度实时、成功/失败计数与 Python CLI 结果一致、可中途取消
                      # 任务列表分页/搜索/删除可用；T01 基线第 1、2、7 条通过
```



* **规约对照**：C1-C8 全部、R1 R2（任务切换时旧事件丢弃）、R3 R4。



***

### T06 结果浏览工具（1.5d）



* **前置阅读**：`app\src\views\ResultsView.vue`、`app\src\components\MibTreeNode.vue`、`app\src\lib\mibTree.ts`（树构建逻辑，Go 版照抄算法）；`app\src-tauri\src\commands.rs`（query\_oids/query\_all\_oids 规格）。

* **新建文件**：`internal\builtin\mibparse\results.go`（结果页 Descriptor：表格视图 + 树视图 + 导出 Action）、`internal\builtin\mibparse\tree.go`（OID 前缀树构建 + 懒展开）。

* **实现步骤**：

1. 表格：name/oid/module/type/description 列，搜索（LIKE name/oid）+ 分页；行展开枚举映射与索引字段（value\_mapping\_json/index\_fields\_json 解析）。

2. 树：由 `oid_entries` 构前缀树；**懒展开**—— 子节点仅在父展开时构建（R9）；节点显示 name+oid。

3. 导出 Action：`export_csv`（写 BOM `\xEF\xBB\xBF` + 头行）/ `export_json`；路径选择 → 写 `exports\`。

* **验收**（基线第 3、4 条）：



```
go run ./cmd/toolbox   # 同一任务搜索 "ifType" 行数与旧客户端一致；树视图可展开/折叠；
                      # 导出 CSV Excel 打开不乱码、JSON 行数与库一致
go test ./internal/builtin/mibparse/ -v   # 树构建纯函数单测：给定 OID 集合断言树形结构
```



* **规约对照**：R9（懒展开是本卡核心风险点）、R4 R7。



***

### T07 SNMP Mock 工具（1d）



* **前置阅读**：`app\src-tauri\src\mock_runner.rs`（config-json 生成 /probe 参数拼装 = Go 版规格）、`app\src\views\MockView.vue`（交互）、`snmp_mock.py`（事件 schema：started/request/stopped）。

* **新建文件**：`internal\builtin\snmpmock\tool.go`、`internal\builtin\snmpmock\lifecycle.go`（Lifecycle 实现）、`internal\builtin\snmpmock\profiles.go`（配置档 CRUD → mock\_profiles 表）。

* **实现步骤**：

1. 配置档管理：列表 / 新建 / 复制 / 删除 / 切换（mock\_profiles 唯一约束沿用）。

2. OID 选择：复用 T06 的树视图做「从解析任务勾选 OID → include\_oids\_json」。

3. `Lifecycle.Start`：写临时 JSON 配置文件 → spawn `snmp_mock.py --config-json <tmp> --ndjson`；`request` 事件 → 日志流（着色）；`Stop` → taskkill。

4. Action `probe`：spawn `--probe get --host --port --community --probe-oid <oid> [--max-repetitions N]` → stdout 单行 JSON 解析进结果视图。

* **验收**（基线第 5、6 条）：



```
# 终端1：UI 内启动 mock（导入任务 OID + 手动对象）
# 终端2：
.venv\Scripts\python.exe snmp_mock_test.py 127.0.0.1 1161 public   # 断言全 PASS（GET/GETNEXT/GETBULK/SET）
# UI：请求日志实时滚动；stop 后端口释放（Get-NetTCPConnection -LocalPort 1161 无监听）
```



* **规约对照**：C1 C5 C6、R1 R2（配置档切换时旧 request 事件丢弃）、R3。



***

### T08 插件系统 + demo 插件（2.5d）



* **前置阅读**：deploy-toolkit-go `internal\plugin\manifest.go`（清单结构 / 校验规则 L1-118）、`runtime.go`（stdio 协议）、`manager.go`（安装 / 启停）、`lock.go`；本文 § 四协议 v1。

* **新建文件**：`internal\plugin\manifest.go`（itops.plugin/v1，裁剪 kind=tool）、`internal\plugin\runtime.go`（JSON-RPC 宿主端）、`internal\plugin\manager.go`（本地目录安装 / 禁用 / 卸载）、`internal\plugin\lock.go`（plugins.lock.yaml）、`internal\ui\plugins_page.go`、`internal\ui\settings.go`（含插件管理子页）。

* **实现步骤**：

1. manifest 校验规则照抄蓝本：name 正则 `^[a-z][a-z0-9-]{1,38}$`、保留名 = 内置工具 ID 清单、semver、entrypoint 平台键 `windows-amd64`、permissions 白名单（exec/network/fs-read/fs-write）。

2. 安装包限制（≤500 文件 /≤200MB）与路径穿越检查照抄。

3. runtime：spawn 入口进程 → `descriptor` 握手 → descriptor 反序列化为 § 四 Descriptor → 注册进 ToolRegistry（Kind="plugin"，分组 plugins）。

4. 通知（log/table/done）→ Sink；进程意外退出 → Action 失败 + toast。

5. **demo 插件** `plugins\ping-batch\`（Go 写的独立小 exe + plugin.yaml；action `run`：对 params.hosts 批量 ping，log 输出进度、table 输出结果）。

* **验收**：



```
go test ./internal/plugin/ -v   # ①非法 name/kind/缺 entrypoint/坏 semver 的 manifest 全部拒收
                                 # ②协议：descriptor 握手、invoke、stop、进程死后标记失败
# 手工全流程：安装 demo → 导航出现「🔌 ping-batch」→ 表单输 hosts → 运行 → 表格出现 RTT → 禁用消失 → 卸载目录清空
```



* **规约对照**：R1 R2 R3；插件页面只经通用视图渲染（架构红线 3）。



***

### T09 解析器（已由 T11 Go 引擎取代）

> 原计划的 `syslog_parse.py` 已删除；解析逻辑落在 `internal/syslog` 引擎。样例保留在 `python\samples\syslog\`（normal3164.log/normal5424.log/mixed.log 含畸形 + 空行）。

* **验收**：`go test ./internal/syslog/ ./internal/builtin/syslog/ -v`，mixed.log 7 有效 / 3 畸形行计数一致。

### T10 发送器 + 接收端（发送器已由 T11 Go 引擎取代）

> 原计划的 `syslog_mock.py` 与 `syslog_mock_config.example.toml` 已删除；发送器落在 `internal/syslog` 引擎。`syslog_test.py` 保留为可选独立接收端。

* **验收**：Go 引擎单测覆盖 UDP/TCP/TLS 配置归一化、加权模板、故障注入、`SelfProbe` 自发自收；真机可用 `syslog_test.py --port 514 --udp --count 200 --json` 比对接收计数。

### T11 Go Syslog 工具（解析 / 模板 / 发送）

* **前置阅读**：T04 通用视图。

* **新建文件**：`internal\syslog\`（引擎：parser/template/encoder/transport/sender）、`internal\builtin\syslog\`（parse_tool.go、template_tool.go、send_tool.go）。

* **验收**：

```
go run ./cmd/toolbox   # 解析 samples\syslog\ → 入库行数与样本一致；严重度/关键字筛选可用
                      # 模板：预解析 → 手改 → 逐行验证；发送器：UI 启动 → 接收端计数一致；停止 → 状态归位
go test ./internal/builtin/syslog/ ./internal/syslog/ -v   # 引擎 + 事件→DB 映射单测
```



***

### T12 `ipmi_parse.py`（1d）



* **前置阅读**：本文 §3.1；`mib_service.py`（容错范式）。

* **新建文件**：`ipmi_parse.py`、`tests\ipmitool_samples\`（预录 4 类命令输出样例 txt，供无硬件环境解析单测 / 子进程 mock）。

* **实现要点**：`subprocess.run(ipmitool + args, capture_output=True, text=False)` 后按 utf-8 errors=replace 解码；每命令独立超时（默认 30s，bmc 模式 60s）。

* **验收**：



```
# 无硬件路径（必须全绿）：
.venv\Scripts\python.exe ipmi_parse.py parse --mode local --fake-output tests\ipmitool_samples\
#   --fake-output 为测试钩子：命令映射到样例文件而非真实执行；事件序 command_start/records/done 正确
# 有硬件路径（可选）：真实 BMC probe 返回 ok 且 4 类 records 齐全
```

### T13 `ipmi_mock.py`（1d）



* **前置阅读**：本文 §3.2；`snmp_mock.py`（动态值思想：读取时现算 vs 本处 tick 现算）。

* **新建文件**：`ipmi_mock.py`、`ipmi_mock_config.example.toml`、`tests\ipmi_mock_test.py`（驱动 60 tick 校验导出文件与状态机推演一致）。

* **验收**：



```
.venv\Scripts\python.exe ipmi_mock.py --config ipmi_mock_config.example.toml --probe   # {"ok":true,...}
.venv\Scripts\python.exe tests\ipmi_mock_test.py     # ①60 tick 后 sdr.csv/sensors.json 与状态机推演一致
                                                      # ②thresholds 越限触发 alert 事件且 syslog_test.py 收到联动消息
                                                      # ③seed 固定 → 两次运行文件内容一致（可复现）
```

### T14 Go IPMI 解析工具（0.5d）



* **前置阅读**：T12 事件 schema、T04 通用视图。

* **新建文件**：`internal\builtin\ipmi\parse_tool.go`、`store.go`（ipmi\_records 写入）、`internal\ui\views\form.go` 扩展（mode=bmc 时 host/user/password 联动显示）。

* **验收**：`go run ./cmd/toolbox` fake-output 样本入库正确；sensor/sel/fru 三页签、状态列着色（ns/cr 红 /warn 黄）；probe 结果显示。

### T15 Go IPMI Mock 工具（1d）



* **前置阅读**：T13 事件 schema；T07 lifecycle 范式。

* **新建文件**：`internal\builtin\ipmi\mock_tool.go`、`sensor_editor.go`（清单编辑控件：增删改行）。

* **验收**：`go run ./cmd/toolbox` 表单改 strategy 立即生效（snapshot 值行为变化）；alert 行高亮；启停归位；probe 自检按钮可用。



***

### T16 打包 / 文档 / 归档（1d）



* **步骤**：

1. 打包：对齐 deploy-toolkit-go `package.ps1`/`mygo.json` 方式产出 `build\it-ops-tookits.exe`；图标沿用 `app\src-tauri\icons\icon.ico`（rsrc 嵌入，蓝本 `cmd\toolkit\rsrc_windows_amd64.syso` 先例）。

2. README 重写：安装 / 使用 / 插件开发指引（plugin.yaml + 协议样例直接引用本文 § 四）。

3. CLAUDE.md 更新：项目结构 + 本三份设计文档索引 + 规约引用。

4. 归档：git 打 tag `v1.0-tauri-final` → `app\` 移入 `legacy\app-tauri\`。

* **验收**：产物双击可跑；全量回归（8 条基线 + T09/T10/T13 验收命令）；`git status` 干净。



***

## 六、红线（执行者不得越过）



1. **零改动**：`mib_parser.py`、`mib_service.py`、`snmp_mock.py`、`requirements.txt`、既有 5 表结构。需要改动时停下报告。

2. **IPMI Mock 不引入协议栈依赖**（§3.2 范围决策）；RMCP+ 仿真是 v2 插件议题。

3. **插件不画 UI**：协议只有 form/table/log/tree/probe 五种视图原语；自定义画布需求 = 拒绝并上报。

4. **R9 性能红线**：表格必须分页、树必须懒展开、日志必须截断 —— 不是优化项。

5. Windows 优先：macOS/Linux 路径允许存在但不验收。

6. 新 Python 脚本一律纯标准库（不进 requirements.txt—— 那是零改动红线的一部分）。