# IT 运维工具箱 · 总体架构设计（toolbox-architecture）

> 定位升级：从「MIB Parser」单一工具 → **IT 运维工具箱（IT Ops Toolkit）**。
> 客户端形态沿用 `refactor-plan.md` 的结论：**Go + MyGo 原生自绘 UI，无 WebView**（参考 Mayoi-itao / deploy-toolkit-go）。
> 本文档定义菜单与信息架构、插件化整体设计；`refactor-plan.md` 的 P0–P7 实施计划在 §八中被修订取代。

## 一、产品定位与信息架构（菜单设计）

### 1.1 顶层信息架构

左侧导航 = **工具箱侧栏**。每个「工具」是一个注册项（内置或插件），统一由 `ToolRegistry` 管理，菜单根据注册表动态生成：

```
┌──────────────────────────────────────────────────────────┐
│ IT Ops Toolkit                                    v2.0.0  │
├──────────┬───────────────────────────────────────────────┤
│ ▸ 解析类 │  ┌──────────── 工具内容区（由工具自描述）────┐   │
│ ▸ 模拟类 │  │  工具首页 / 子页签 / 表格 / 树 / 日志流  │   │
│ ▸ 插件类 │  └──────────────────────────────────────────┘   │
│ ⚙ 设置   │  底部：toast 提示条 / 全局任务抽屉（运行中工具）│
└──────────┴───────────────────────────────────────────────┘
```

### 1.2 默认菜单（内置工具 + 分组）

| 分组 | 工具 | 来源 | 子能力 |
|---|---|---|---|
| 📦 数据解析 | MIB 解析 | 内置 | 批量解析、任务管理、结果表格/树、导出 CSV/JSON |
| | Syslog 解析 | 内置（新） | 解析 RFC3164/5424 日志文件 → 结构化事件、筛选、统计、导出 |
| | IPMI 数据解析 | 内置（新） | 调用 ipmitool（本地/SOLAN/远程 BMC）解析 sensor / SEL / FRU / dcmi 输出入库 |
| 📡 模拟服务 | SNMP Mock | 内置 | 配置档、MIB 树选 OID、启停、请求测试、实时请求日志 |
| | Syslog 发送器 | 内置（新） | mock syslog 客户端：模板化日志/注入故障语法/按速率发送到任意 collector |
| | IPMI Mock | 内置（新） | 模拟 BMC：sensor 数值动态变化、SEL 事件注入，供监控平台/NMS 拉取测试 |
| 🔌 插件工具 | （动态注册） | 插件市场/本地安装 | 插件自描述页面（见 §五） |
| ⚙ 设置 | — | 内置 | Python 路径、工具链（ipmitool 路径）、插件管理、数据目录、关于 |

导航交互细节（对齐 deploy-toolkit-go 顶部页签 + Mayoi 左侧栏的折衷）：
- 分组可折叠；插件工具不设数量上限，按注册名排序，带插件徽标。
- 顶部全局「任务抽屉」：任一工具的运行态（解析进度 / mock 服务 / 发送任务）集中可见、可停止——复用 toolkit 的 taskDrawer 模式。
- 全局快捷键：⌘K/Ctrl+K 工具快速切换（Mayoi 的 quick open 模式）。

### 1.3 命名与目录

- 工程目录 `client-go/` 不变；模块名 `it-ops-tookits`；应用名 **IT Ops Toolkit**（mygo.json `name`）。
- 数据目录沿用 `%APPDATA%\com.whst-t.mib-parser`（保证旧库直开），后续可在设置里迁移；DB 文件名不变 `mib_parser.db`（历史兼容），文档注明。

## 二、总体架构

```
client-go/
├── cmd/toolbox/main.go            # 入口：appinit.Init → ui.NewApp → Run
├── internal/
│   ├── appinit/                   # 数据目录 / 日志 / DB / 单实例
│   ├── store/                     # SQLite：既有 5 表 + 新域表（§六）
│   ├── model/                     # 跨工具通用模型（任务、事件、条目）
│   ├── events/                    # UiEvent 总线（进度 / 日志行 / 表格数据 / toast）
│   ├── proc/                      # 通用子进程引擎：spawn / NDJSON / GBK 解码 / 取消
│   ├── tool/                       # ★ 核心：ToolRegistry + Tool SPI（§三）
│   ├── plugin/                    # ★ 插件系统（§五）：manifest / runtime / market / lock
│   ├── builtin/                   # ★ 内置工具（均实现 Tool 接口，进程内直连）
│   │   ├── mibparse/              # = 原 mipsvc + 解析任务页逻辑
│   │   ├── snmpmock/              # = 原 mockagent
│   │   ├── syslog/                # 解析工具 + 发送器工具（§七）
│   │   └── ipmi/                  # 解析工具 + mock 工具（§七）
│   └── ui/
│       ├── app.go                 # App 外壳：导航 / 任务抽屉 / toast / 页面路由
│       ├── toolhost.go            # ★ 通用工具容器：按工具描述渲染子页签与视图
│       ├── views/                # 通用视图库：FormView（schema 表单）/ TableView
│       │                          # / LogStreamView / TreeView / ProbeView
│       ├── nav.go / settings.go / plugins_page.go / theme.go
```

**分层原则**
1. `ui` 只认 `Tool` 接口与通用视图原语，**不 import 任何具体工具**——新工具零 UI 代码即可获得完整页面。
2. 内置工具与外部插件在 Tool 接口之下同权；内置=进程内直连（性能好），插件=stdio 协议（动态扩展）。
3. Python 仍是所有协议解析/mock 的执行引擎（现有 mib_parser/snmp_mock 复用，新域按同惯例新增 Python 脚本，Go 不重写解析逻辑）。

## 三、Tool SPI（工具接口，内置与插件的统一契约）

```go
// tool.Tool 是工具箱的核心扩展点。内置实现直接返回；
type Tool interface {
    Descriptor() Descriptor          // 静态描述：分组、图标、页面结构
    Actions() []Action                // 行为清单：解析/启动/停止/探测/导出…
}

type Descriptor struct {
    ID, Group, Name, Icon string      // 如 "mib-parse", "parse", "MIB 解析", 📦
    Pages []Page                       // 子页签（如 SNMP Mock 的「配置 / 测试 / 日志」）
    Kind string                        // "builtin" | "plugin"
}

type Page struct {
    ID, Title string
    ViewKinds []string                 // 用到的通用视图：form/table/log/tree/probe
    Datasource string                  // 事件通道标识，路由到 views
}

type Action struct {
    ID, Label string
    ParamsSchema *InputSchema          // 复用插件 schema：渲染动态表单
    Invoke func(ctx context.Context, params map[string]any, out EventSink) error
}

// EventSink 工具运行期的事件出口（实现方只许发事件，不许碰 UI）：
//   ProgressEvent{cur,total}   进度（任务抽屉/页内进度条）
//   LogEvent{level,line}      日志流（LogStreamView）
//   TableEvent{columns,rows}   表格数据（TableView，支持分页回调）
//   TreeEvent{nodes}           树数据（TreeView，支持懒加载请求）
//   ToastEvent / DoneEvent{ok,err}
```

- **表格分页/树懒加载**由 toolhost 以回调方式向 Action 请求（`TableQuery{page,size,filter}`），Action 内部查 SQLite——避免把万级 OID 一次性塞进 UI。
- 长时运行服务（SNMP/IPMI mock）另持有 `Lifecycle`：`Start/Stop/Status`，注册进全局任务抽屉。

## 四、数据库扩展（store）

新表（全部幂等 CREATE IF NOT EXISTS，与旧 5 表共存）：

```sql
-- 通用化：为 syslog / ipmi 等新解析域提供同构的任务表（parse_tasks 保留专供 MIB，不动旧结构）
CREATE TABLE IF NOT EXISTS tool_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    tool_id TEXT NOT NULL,            -- "syslog-parse" / "ipmi-parse" …
    source_path TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'running',
    total INTEGER NOT NULL DEFAULT 0, success INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL, finished_at TEXT
);

CREATE TABLE IF NOT EXISTS syslog_events (       -- syslog 解析结果
    id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL,
    ts TEXT, host TEXT, facility INTEGER, severity INTEGER,
    tag TEXT, content TEXT, raw TEXT
);
CREATE INDEX IF NOT EXISTS idx_syslog_run ON syslog_events(run_id);

CREATE TABLE IF NOT EXISTS ipmi_records (        -- sensor / SEL / FRU 统一条目表
    id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL,
    record_kind TEXT NOT NULL,     -- sensor | sel | fru
    name TEXT, value TEXT, units TEXT,
    status TEXT, entity TEXT, raw TEXT
);
CREATE INDEX IF NOT EXISTS idx_ipmi_run ON ipmi_records(run_id);

-- 模拟类工具的配置档沿 mock_profiles 惯例：单表 + JSON blob
CREATE TABLE IF NOT EXISTS tool_profiles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    tool_id TEXT NOT NULL, name TEXT NOT NULL UNIQUE(tool_id, name),
    config_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
-- 设置表 settings 沿用（新增 ipmitool_path 等键）。
```

## 五、插件系统（对齐 deploy-toolkit-go / internal/plugin）

### 5.1 清单 plugin.yaml（裁剪自 toolkit 的 dtk.plugin/v1）

```yaml
apiVersion: itops.plugin/v1
kind: tool                        # 工具型插件（后续可扩 probe/notifier）
name: mqtt-mock                   # ^[a-z][a-z0-9-]{1,38}$，不与内置 ID 冲突
version: 0.1.0
description: MQTT 流量模拟工具（≤120 字）
entrypoint:
  windows-amd64: bin/mqtt-mock.exe # 按平台键取入口，可带脚本解释器
runtime: stdio-jsonrpc             # 目前唯一运行时
protocolVersion: 1
permissions: [exec, network]       # exec / network / fs-read / fs-write
inputs:                            # 参数 JSON Schema 子集 → 动态表单
  properties:
    brokers: {type: string, description: "broker 列表，逗号分隔"}
    rate: {type: integer, default: 50}
  required: [brokers]
```

### 5.2 运行时协议（stdio · NDJSON · JSON-RPC）

宿主 spawn 插件进程，双向 NDJSON 行；借鉴 toolkit runtime.go：
- 宿主 → 插件：`initialize`（宿主版本/能力）、`invoke`（actionID + params，流式回执）、`stop`（优雅取消）、`shutdown`。
- 插件 → 宿主：`descriptor`（页面/动作清单，等价 Tool SPI 的序列化形式）、事件流（progress/log/table/tree/toast/done）。
- 心跳与孤儿回收：进程死亡 → 标记动作失败并 toast；重启不自动恢复（工具箱非服务场景）。

**UI 渲染规则**：插件页面完全由 toolhost 的通用视图渲染（schema 表单 + 表格 + 日志 + 树），插件不画 UI——这是「动态扩展但 UI 保持一致」的关键约束；需要富交互的插件能力（如自定义画布）不在 v1 协议内。

### 5.3 分发与安全（照搬 toolkit）

- 本地目录安装 / 官方市场索引（`index.json`：版本列表 + sha256 + minHost + 平台）。
- 安装包解包限制（≤500 文件、≤200MB）、路径穿越检查、清单校验。
- `plugins.lock.yaml` 记录已装版本与哈希；禁用/卸载/升级；内置保留名（工具 ID 冲突拦截）。
- v1 **不做签名验证**（无公网发布渠道），留 `signature` 字段位；公司内部分发走内网索引即可。

## 六、新增工具模块设计

### 6.1 Syslog 工具（builtin/syslog/ + internal/syslog/）

**Go 原生引擎（`internal/syslog`，无 Python 依赖）**
- 解析器 SPI `Parser`：内置 RFC3164（BSD 传统）/ RFC5424；逐行解析 PRI（0–191）、时间戳、host、tag、msg，失败行保留 raw 并计数；新线格式实现 `Parser` 并 `RegisterParser` 插入注册表。
- 模板 SPI：模板 DSL（`{name:type}`、可选片段 `[@...@]`）→ 正则编译；样例自动 `Probe` 推断初步模板，`Test` 回解析逐行验证字段映射。
- 编码器 SPI `Encoder`：内置 rfc3164 / rfc5424；新报文格式（CEF/LEEF 等）实现 `Encoder` 并 `RegisterEncoder`。
- 传输 SPI `Transport`：内置 UDP / TCP / TLS；发送器按配置加权随机选模板、令牌桶对齐限速、故障注入（截断/畸形 PRI/非标准行），`SelfProbe` 本地 UDP 自发自收验证；新传输实现 `Transport` 并 `RegisterTransport`。

**Go 内置工具（`builtin/syslog`，只做表单 / 配置档 / 落库 / 视图对接）**
- 解析工具：3 视图——表单（选文件）+ 表格（事件浏览：severity/facility 着色、筛选）+ 日志（解析进度）。
- 模板工具：样例预解析 → 手改模板 → 逐行验证表格。
- 发送器工具：表单（模板编辑、目标、速率）+ 日志（已发送行与确认）+ Lifecycle（启停、计数）。

### 6.2 IPMI 工具（builtin/ipmi/）

**Python 后端（新增）**
- `ipmi_parse.py`：组装 `ipmitool` 命令（本地 / `-H BMC -U/-P` 远程 / in-band），解析 `sensor list`（表格文本）、`sel list`、`sel info`、`fru print`、`dcmi` 输出 → NDJSON 条目事件入库；工具链路径来自 settings `ipmitool_path`（解析顺序：设置 → PATH；版本探测；缺失时报可读错误）。
- `ipmi_mock.py`：模拟 BMC 服务。方案：**内嵌 RMCP+ 协议最小实现**风险高，v1 采用「**mock = 受控的 ipmitool 数据源**」：`ipmitool sdr elist` 读取本地仿真 SDR/传感器文件——即内置 `ipmi-sim`/`ipmitool` 的 `ipmi-sim` 兼容文件目录 + `ipmi` over lan 本地回环（`ipmi-locate` + freeipmi `bmc-sim` 不可用 Windows 时降级为**协议级仿真不做**）。最终 v1 落点：
  - `--ndjson` 模式：Go 侧把工具的「BMC 状态」暴露为文本文件 + 定时刷新（sensor 值由 increment/random 策略驱动），供 `ipmitool -D FILE`/sdr 读入测试；
  - `--probe` 模式：对目标 BMC 发一次 `sensor list` 验证连通。
  > 若 v1 验证发现 Windows 无可用回环通道，则 Mock 范围收敛为「生成可被外部 NMS 导入的 sensor/SEL 数据集 + 定时推送 Syslog 事件」（与 Syslog 发送器联动），RMCP+ 全协议仿真列为 v2 插件。

**Go 内置工具**
- 解析工具：表单（目标：local/BMC 地址、命令选择）+ 表格（sensor/SEL/FRU 三页签，状态列着色 ns/cr/warn）+ 日志（原始输出留痕）。
- Mock 工具：表单（传感器清单编辑：name/type/units/值策略）+ Lifecycle + 日志（当前值快照刷新）。

## 七、菜单与注册表示例（运行时效果）

```go
registry.Register(builtin.MibParseTool{})     // 📦 MIB 解析
registry.Register(builtin.SyslogParseTool{})  // 📦 Syslog 解析
registry.Register(builtin.IpmiParseTool{})    // 📦 IPMI 数据解析
registry.Register(builtin.SnmpMockTool{})      // 📡 SNMP Mock
registry.Register(builtin.SyslogSendTool{})   // 📡 Syslog 发送器
registry.Register(builtin.IpmiMockTool{})      // 📡 IPMI Mock
// appinit 启动时加载 plugins/ 下已启用的插件 → registry.RegisterPlugin(p)
```

## 八、修订后的实施计划（取代 refactor-plan.md 的 P0–P7）

| 阶段 | 内容 | 量级 | 验收 |
|---|---|---|---|
| P0 | 基线冻结（同原 P0：冒烟清单 + 库快照） | 0.5d | 清单成文 |
| P1 | **外壳重构**：Go+MyGo 外壳 + ToolRegistry/toolhost + 通用视图库（form/table/log/tree）+ store 旧 5 表移植；MIB 解析与 SNMP Mock 以「首批内置工具」接入（即原 P1–P5 的功能，但经 SPI 通道实现） | 5d | 原 8 条冒烟清单全过（内容=refactor-plan §六） |
| P2 | **插件系统**：plugin 包（manifest/runtime/lock/本地安装/市场索引）+ 插件页 + 设置插件管理；做一个 demo 插件（如 ping-batch 批量 ping）验证协议 | 2.5d | demo 插件安装→渲染表单→运行→出表格→卸载全程可用 |
| P3 | **Syslog 双工具**：两个 Python 脚本 + 两个内置工具 + tool_runs/syslog_events/tool_profiles 表 | 2.5d | 解析已知样本行数一致；发送器→本地 collector 收包一致；畸形行计数正确 |
| P4 | **IPMI 双工具**：ipmi_parse.py + ipmi_mock.py + ipmi_records 表；ipmitool 工具链探测 | 2.5d | `sensor list`/`sel list` 解析入库正确；mock 数据可被 ipmitool 文件通道读取；BMC 连通验证可用 |
| P5 | 打包、README/文档更新、旧 `app/` 归档 | 1d | 产物双击可用 |

> 原则不变：Python 存量文件零改动；旧库直开；每阶段先功能对齐（P1 以原冒烟清单为准）再做新能力。

## 九、风险与对策

| 风险 | 对策 |
|---|---|
| IPMI Mock 在 Windows 无 RMCP+ 回环通道 | v1 已收敛为文件通道+Syslog 联动（§6.2）；全协议仿真列为 v2 插件，架构不受影响 |
| 插件 UI 表达力不足（树/表格协议复杂化） | 视图协议 v1 只含 5 种原语；复杂交互（自定义画布）明确不支持，需要时升级 protocolVersion |
| 工具增多后 DB 膨胀 | tool_runs/results 分工具清理；设置页加「按工具清数据」 |
| MIB 功能回归 | P1 验收即原 8 条冒烟清单，SPI 化改造不降级任何交互 |
| 插件安全（执行任意进程） | permissions 白名单 + 安装来源确认弹窗；v1 内网索引 + sha256；签名位预留 |
