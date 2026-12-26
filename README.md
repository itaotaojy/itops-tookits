# IT Ops Toolkit（IT 运维工具箱）

Go + [MyGo](https://github.com/egoist/mygo) 原生自绘 UI 的 IT 运维桌面工具箱，由旧版 Tauri 2 + Vue 3 的 MIB Parser 重构而来：

- **业务界面全量重写**：统一外壳（左侧导航三分组：数据解析 / 模拟服务 / 插件工具）+ 通用视图原语（表单 / 表格 / 日志 / 树）。
- **复用原有 Python 解析后端**：`python\mib_parser.py`、`mib_service.py`、`snmp_mock.py` 原样保留、**零改动**，由宿主以子进程方式驱动（NDJSON 事件流）。
- **新增四个运维工具**：Syslog 解析、Syslog 发送 Mock、IPMI 解析（ipmitool）、IPMI Mock（传感器状态机模拟）。
- **插件化动态扩展**：第三方工具以独立可执行程序 + `plugin.yaml` 清单形式安装到 `plugins\`，通过 stdio JSON-RPC 接入，不改宿主代码即可出现在导航「插件工具」中。

> 旧数据库 `%APPDATA%\com.whst-t.mib-parser\mib_parser.db` 可直接沿用：既有 5 张表零改动，新增 4 张表（`tool_runs` / `syslog_events` / `ipmi_records` / `tool_profiles`）由宿主幂等创建。

---

## 一、功能一览

| 分组（导航） | 工具 | 工具 ID | 一句话说明 |
| --- | --- | --- | --- |
| 数据解析 | MIB 解析 | `mib-parse` | 解析 MIB 文件/目录 → OID 入库，任务列表、结果检索、OID 前缀树、导出 CSV/JSON（后台复用 `mib_service.py`） |
| 数据解析 | Syslog 解析 | `syslog-parse` | 解析 RFC3164 / RFC5424 日志文件或目录，按批次 / 严重度 / 关键字检索，导出 CSV(BOM)/JSON |
| 数据解析 | IPMI 解析 | `ipmi-parse` | 调用 `ipmitool`（或读取预录样例）采集 sensor / sel / selinfo / fru 四类数据，入库检索导出；口令脱敏 |
| 模拟服务 | SNMP Mock | `snmp-mock` | 启停 `snmp_mock.py`（SNMP v2c），按解析任务 OID 或手动对象生成模拟 Agent；GET/GETNEXT/GETBULK 自测；配置档入库 |
| 数据解析 | Syslog 模板 | `syslog-template` | 粘贴单条日志字符串自动预解析出初步模板（RFC3164/5424），手动修改后回解析验证字段映射，不读取文件 |
| 模拟服务 | Syslog 发送 | `syslog-send` | Go 原生引擎：UDP/TCP/TLS 发送，加权模板池、令牌桶限速、故障注入（截断/非法 PRI/非标准行），本地 UDP 自检，配置档入库 |
| 模拟服务 | Syslog 接收 | `syslog-recv` | 本机监听 UDP/TCP/TLS 端口实时收报文并解析，统计 facility/severity 分布，报文表格展示、清空与 CSV/JSON 导出；用于在 Linux 服务器上验证发送端是否真的送达 |
| 模拟服务 | IPMI Mock | `ipmi-mock` | `ipmi_mock.py`：传感器状态机（fixed/increment/random/sine/alert-toggle）+ 阈值告警迟滞，导出 `sdr.csv`/`sensors.json`，告警可转发 syslog |
| 插件工具 | 示例：批量 Ping | `ping-batch` | 示例插件（`examples\ping-batch`）：批量 ping 主机，表格输出状态与 RTT，演示插件完整生命周期 |
| 插件工具 | 任意第三方 | 清单 `name` | 见 [docs/plugin-development.md](docs/plugin-development.md) |

另有「设置」页：Python 解释器路径、ipmitool 路径、插件管理（安装/启用/禁用/卸载/刷新）、浅色/深色主题、数据目录与版本信息。

---

## 二、安装与运行

### 2.1 发布包（推荐给最终用户）

```powershell
# 解压 dist\it-ops-tookits-v1.0.0-windows-x64.zip 后
dist\it-ops-tookits\it-ops-tookits.exe
```

发布包内容：

```
it-ops-tookits\
├── it-ops-tookits.exe        # 主程序（Windows GUI 子系统，双击启动不弹控制台）
├── python\                   # 全部后台脚本（旧 8 文件 + 新增 6 脚本 + samples\syslog；不含 tests）
├── plugins\README.txt        # 运行时插件目录（安装插件后出现子目录与 plugins.lock.yaml）
├── examples\ping-batch\      # 示例插件源目录（plugin.yaml + bin\ 下各平台 ping-batch 二进制）
├── docs\                     # 设计文档与插件开发指引
├── assets\icon.ico / icon.png / brand_source.png
└── README.md
```

运行要求：

- Windows 10/11 x64；需要桌面会话（原生窗口）。
- **Python 3.11+**（Syslog / IPMI 新增脚本只用标准库，任意 3.11+ 解释器即可；MIB 解析/SNMP Mock 的旧脚本需要 `pysnmp`、`pysmi` 等，见 2.3）。
- 「项目根」= `it-ops-tookits.exe` 所在目录（自动向上查找含 `python\mib_service.py` 的目录）；请保持 `python\`、`plugins\` 与 exe 同目录。
- ipmitool 仅 IPMI 解析的 `local` / 真实 `bmc` 采集需要；无硬件时可在表单填「预录样例目录」离线演练。

### 2.2 从源码运行（开发）

```powershell
cd it-ops-tookits
$env:GOPROXY = "off"          # 依赖已在本地模块缓存；需联网拉依赖时去掉或设为 goproxy.cn
go run ./cmd/toolbox
```

### 2.3 Python 环境

宿主解析 Python 解释器的顺序（**每个候选都会实际执行一次版本检查，要求 Python 3.11+**；Windows 上 `PATH` 里的 `WindowsApps\python.exe` 是应用商店占位别名，执行返回 9009，会被自动跳过）：

1. 设置页「Python 解释器路径」（设置项 `python_path`，填了会校验是否真的可执行，不可用时直接提示）；
2. 环境变量 `ITOPS_PYTHON`；
3. `<项目根>\.venv\Scripts\python.exe`（Linux：`.venv/bin/python3`）；
4. `PATH` 中的 `python` / `python3`；
5. Windows 的 `py -3` 启动器（`py -3 -c "import sys;print(sys.executable)"` 解析出真实解释器路径）。

本项目源码根目录的 `.venv` 已就绪（Python 3.14.3，已安装 `python\requirements.txt`：pysnmp 7.1.32 / pysmi），开发与运行测试默认直接使用它，无需额外配置。发布包（`dist\`）**不携带 `.venv`**，发布包用户需要：

- 本机安装 Python 3.11+（新增脚本只依赖标准库）；或
- 在设置页把 `python_path` 指向其他虚拟环境 / 解释器（如旧项目 `mib-parser\.venv\Scripts\python.exe`）；或
- 在项目根新建 `.venv` 后执行 `pip install -r python\requirements.txt`（MIB 解析 / SNMP Mock 的旧脚本需要 pysnmp / pysmi）。

Syslog 解析 / 模板 / 发送 Mock 已为 **Go 原生引擎**（`internal/syslog`，Parser/Encoder/Transport 可插拔注册），不依赖 Python；`syslog_test.py` 仅作为可选的独立接收端验证脚本。`ipmi_parse.py`、`ipmi_mock.py` **纯标准库**，无需安装任何包。

### 2.4 环境变量（可选）

| 变量 | 作用 |
| --- | --- |
| `ITOPS_DATA_DIR` | 覆盖数据目录（默认 `%APPDATA%\com.whst-t.mib-parser`，沿用旧库；Linux 默认 `~/.it-ops-tookits`） |
| `ITOPS_ROOT` | 覆盖项目根（含 `python\`、`plugins\`）；默认自动探测 |
| `ITOPS_PYTHON` | 指定 Python 解释器路径（优先级低于设置页 `python_path`，高于项目 `.venv` 与 `PATH`） |
| `IPMI_PASSWORD` | `ipmi-parse` 以 `bmc` 模式执行 `ipmitool -I lanplus ... -E` 时读取的口令（不进命令行、日志脱敏） |
| `IPMITOOL_PATH` | `ipmi-parse` 查找 ipmitool 的备用路径（优先级：表单「ipmitool 路径」→ `IPMITOOL_PATH` → PATH） |

---

## 三、工具使用说明

> 所有工具都在左侧导航进入；每个工具由一组「页面/视图」组成：**表单**（录入/按钮）→ **表格**（结果，自动分页）→ **日志**（运行日志，保留最近 2000 行）。长任务运行期间按钮变「运行中」，可随时点「取消/停止」。

### 3.1 MIB 解析（`mib-parse`，分组：数据解析）

页面：**解析任务** / **结果浏览** / **OID 树**。

- 解析任务
  - 表单「发起解析」：`目录 / 文件路径`（递归解析目录下 MIB 文件，或单个文件）；`禁止网络下载依赖（--no-http）`（默认开）。按钮：**开始解析** / **取消当前解析**。
  - 表格「历史任务」：ID、状态、源路径、成功/失败、OID 数、创建时间（分页）；直接读取旧库中的历史任务。
  - 日志「解析日志」：实时输出 Python 侧事件；结束 toast 汇总成功/失败文件数。
- 结果浏览
  - 表单「查询条件」：`解析任务`（下拉选任务）、`搜索（名称 / OID / 模块）`（如 `ifType`）。按钮：**查询** / **导出 CSV** / **导出 JSON**。
  - 表格「OID 条目」：对象名称、OID、数据类型、模块、描述（分页）。
  - 导出路径：`<项目根>\exports\oid_task{任务ID}_{时间戳}.csv`（UTF-8 BOM，Excel 直开不乱码）/ `.json`。
- OID 树
  - 表单「选择任务」→ **加载树**；下方的「OID 前缀树」按需懒展开（点击展开才构建子节点），节点显示 name + OID。

### 3.2 Syslog 解析（`syslog-parse`，分组：数据解析）

单页面：解析配置 / 解析结果 / 运行日志。

| 字段 | 说明 |
| --- | --- |
| 日志文件 / 目录 | 单个日志文件，或目录（扫描 `*.log` / `*.txt` / 无扩展名文件），同时识别 RFC3164 与 RFC5424 行 |
| 查看批次（运行记录） | 下拉选择历史批次；解析完成后自动切到本次批次 |
| 严重度过滤 | 全部 / 0 emerg … 7 debug |
| 关键字 | 在主机 / 标签 / 内容中模糊搜索 |

按钮：**开始解析**（长任务，可「取消」）/ **查询** / **导出 CSV** / **导出 JSON**。

- 结果表「解析结果（syslog_events）」：时间、主机、Facility、Severity、标签、内容（按批次分页）。
- 运行日志：`file_start`、`bad_line`（畸形行，如 PRI>191 或格式不符）、`file_error`、`done` 汇总等事件。
- 导出：`<项目根>\exports\syslog_run{批次ID}_{时间戳}.csv`（UTF-8 BOM）/ `.json`，按当前批次+严重度+关键字过滤后的全部记录。
- 样本文件：`python\samples\syslog\{normal3164.log,normal5424.log,mixed.log}`。

### 3.2b Syslog 模板（`syslog-template`，分组：数据解析）

粘贴一条待解析的 syslog 报文，先按标准格式**自动预解析**出初步模板，手动修改后再**回解析验证**；不读取日志文件。

| 环节 | 说明 |
| --- | --- |
| 日志字符串 | 直接粘贴一条 syslog 报文（不读取文件）；多行粘贴时每行作为一条样例 |
| 预解析模板 | 识别字符串命中 RFC3164 / RFC5424，回填标准模板到编辑框；无法识别时给出 DSL 提示 |
| 模板编辑 | 占位符 `{name:type}`，type：`word`/`num`/`ip`/`host`/`date`/`time`/`ts`/`rest`/`sd`；可选片段 `[@...@]`；字面花括号写成 `{{ }}` |
| 解析验证 | 用当前模板回解析这条字符串，表格列出匹配状态、字段映射、原始报文 |
| 模板配置档 | 模板名 / 日志字符串 / 字段清单存入 `tool_profiles`，可复用、回填、删除 |

### 3.3 Syslog 发送 Mock（`syslog-send`，分组：模拟服务）

单页面：发送配置 / 已保存配置档 / 运行日志。

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| 配置档名称 | `default` | 「保存配置档 / 删除配置档」按名称读写 `tool_profiles` 表 |
| 目标地址 / 目标端口 | `127.0.0.1` / `1514` | 514 为特权端口，普通用户建议 1514 及以上 |
| 传输协议 | `udp` | `udp` / `tcp` / `tls` |
| 报文格式 | `rfc3164` | `rfc3164` / `rfc5424` |
| 主机名（hostname） | `mock-router-01` | 报头中的主机名 |
| Facility | `23 · local7` | 0–23 全表 |
| 默认 Severity | `6 · info` | 0–7 全表（模板未指定 severity 时使用） |
| 标签（TAG） | `mockd` | RFC3164 的 TAG |
| 速率上限（条/秒） | `20` | 令牌桶限速；>200 时 `sent` 事件自动聚合为 `sent_batch` |
| 持续秒数 | `0` | 0 = 一直发送直到点「停止」 |
| 消息模板 | 内置示例 | 每行 `pattern \| severity \| weight`，后两项可省；按 weight 加权随机 |
| 故障注入：随机截断比例 | `0` | chaos：随机截断报文行尾（0–1） |
| 故障注入：非法 PRI 比例 | `0` | chaos：生成 `<999>` 之类非法 PRI |
| 故障注入：非标准行比例 | `0` | chaos：生成不符合 RFC 的行 |

按钮：**启动发送**（长任务）/ **停止** / **保存配置档** / **删除配置档** / **自检（本地 UDP 自发自收）**（引擎 `SelfProbe`，结果写到日志并 toast）。

> 三个 chaos 比例之和需 ≤1。界面「自检」会在本机回环 UDP 上发一条并校验；想验证真实接收可用 `python\syslog_test.py`（见第七节），或直接用内置「Syslog 接收」工具在服务器上监听。

### 3.3b Syslog 接收（`syslog-recv`，分组：模拟服务）

单页面：接收配置 / 配置档 / 已接收报文表格 / 运行日志。用于在 Linux 服务器（或任意主机）上验证发送端报文是否真实送达、报文内容是否符合预期。

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| 配置档名称 | `default` | 「保存配置档 / 删除配置档」按名称读写 `tool_profiles` 表 |
| 监听地址 | `0.0.0.0` | `0.0.0.0`/`*` 绑定 IPv4 所有网卡（AF_INET）；`::` 绑定 IPv6；`127.0.0.1` 仅本机回环 |
| 监听端口 | `1514` | 514 为特权端口（需 root/管理员），普通用户建议 1514 及以上；填 `0` 由内核分配临时端口 |
| 传输协议 | `udp` | `udp` / `tcp` / `tls`，需与发送端一致 |
| 内存保留条数 | `1000` | 环形缓冲上限，超出后丢弃最旧报文 |

按钮：**启动监听**（长任务）/ **停止** / **保存配置档** / **删除配置档** / **清空已接收** / **导出 CSV** / **导出 JSON**。

- 收到的报文实时进入「已接收报文」表格：序号、接收时间、对端地址、主机、Facility、Severity、标签、内容；未解析的畸形行单独标记。
- 运行日志输出每条报文的解析结果与汇总统计（总条数 / 可解析 / 未解析、facility 与 severity 分布）。
- 典型验证流程：在服务器上启动「Syslog 接收」监听 `0.0.0.0:1514/udp` → 发送端（本工具「Syslog 发送」或其它设备）指向该地址 → 回来看表格是否收到报文、PRI 解码与正文是否正确。
- **外部收不到时的排查顺序**（UDP 无回执，发送端"已发送"只代表本机栈发出，不代表对端收到）：
  1. 先跑无头 CLI 的回环自检 `./syslog-recv --self-test`：通过说明本机 UDP 栈与接收程序正常；
  2. 服务器上 `tcpdump -i any -nn udp port 1514`，再从发送端重发：抓得到包但程序没收到 → 本机防火墙/套接字问题；抓不到包 → 报文在网卡前被丢弃（云安全组 / 主机防火墙 INPUT 链）；
  3. 检查主机防火墙：`firewall-cmd --list-all`（firewalld）或 `iptables -L INPUT -n -v`，放行 UDP 1514；
  4. 检查云平台安全组/防火墙入站规则是否放行 UDP 1514（来源 `0.0.0.0/0` 或发送端公网 IP）；
  5. 确认目标公网 IP 确实绑定在本机网卡（`ip -4 addr` / `curl ifconfig.me`），若为公网 NAT/弹性 IP，需确认 DNAT 已转发 UDP。

### 3.4 IPMI 解析（`ipmi-parse`，分组：数据解析）

单页面：采集配置（ipmitool）/ 采集结果 / 采集运行日志。

| 字段 | 说明 |
| --- | --- |
| 采集模式 | `local`（本机 KCS 通道）/ `bmc`（LAN 连远端 BMC，`ipmitool -I lanplus`） |
| BMC 地址 / 用户名 / 密码 | `bmc` 模式填写；密码经环境变量 `IPMI_PASSWORD` + `-E` 传递，不出现在命令行，日志中自动脱敏 |
| 预录样例目录 | 测试钩子（`--fake-output`）：填了就不执行 ipmitool，直接解析该目录下 `sensor_list.txt` / `sel_list.txt` / `sel_info.txt` / `fru_print.txt`（仓库自带 `tests\ipmitool_samples`） |
| ipmitool 路径 | 可留空（`IPMITOOL_PATH` → PATH） |
| 查看批次 / 记录类型过滤 / 关键字 | 结果表筛选：批次（运行记录）、`全部 / sensor / sel / selinfo / fru`、按名称或值搜索 |

按钮：**开始采集**（长任务，可「取消」）/ **连通性探测**（`probe`）/ **查询** / **导出 CSV**。

- 结果表「采集结果（ipmi_records）」：类型、名称、值、单位、状态、实体/序号（分页）。
- 导出：`<项目根>\exports\ipmi_run{批次ID}_{时间戳}.csv`（UTF-8 BOM）。
- 样例文件：`tests\ipmitool_samples\`（含 `|` 分隔与多空格分隔两种 sensor 行）。

### 3.5 IPMI Mock（`ipmi-mock`，分组：模拟服务）

单页面：模拟配置（传感器状态机）/ 已保存配置档 / 实时值·告警日志。

> 范围说明：v1 不做 RMCP+/IPMI-over-LAN 协议仿真，而是按 tick 推进传感器读数并生成可被 ipmitool 输出格式解析的文件（`sdr.csv` / `sensors.json`）与 syslog 告警。

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| 配置档名称 | `default` | 保存/删除配置档到 `tool_profiles` |
| 告警主机名（host=） | `bmc-mock-01` | syslog 告警报头主机名 |
| 刷新周期 tick（秒） | `1.0` | 每个 tick 推进一步传感器状态机 |
| 随机种子 | `42` | `-1` 不固定；固定 seed 两次运行结果可复现 |
| 持续秒数 | `0` | 0 = 一直运行直到「停止」 |
| 导出目录（相对项目根） | `exports/ipmi-mock` | `sdr.csv` 与 `sensors.json` 的输出目录 |
| 导出 sdr.csv / 导出 sensors.json | 开 / 开 | 每个 tick 持续覆盖写 |
| 越限告警转发 syslog | 开 | 仅在状态迁移（正常→warn/crit、warn→crit、恢复）时发一条 |
| syslog 目标地址 / 端口 / 传输 | `127.0.0.1` / `514` / `udp` | 端口可改 1514 并用 `syslog_test.py` 接收验证 |
| syslog Facility / 告警 Severity | `23 · local7` / `3 · err` | 告警级别 |
| 传感器清单 | 内置示例 | 每行 10 列：`名称 \| 类型 \| 单位 \| 初值 \| 策略 \| step \| range(lo-hi) \| warn \| crit \| hysteresis`；策略为 `fixed` / `increment` / `random` / `sine` / `alert-toggle`，warn/crit 可填 `-` 表示无阈值 |

按钮：**启动模拟**（长任务）/ **停止** / **保存配置档** / **删除配置档** / **自检（跑 1 tick 写导出文件）**（`--probe`）。

- 日志视图：每 500ms 节流输出一次 snapshot 行；告警行 level=`alert`（高亮）。
- `sdr.csv`：10 列，列结构同 `ipmitool sensor list`；`sensors.json`：全部传感器当前状态。

### 3.6 SNMP Mock（`snmp-mock`，分组：模拟服务）

单页面：Mock 配置 / 已保存配置档 / 运行·请求日志。

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| 配置档名称 | `default` | 持久化到旧表 `mock_profiles`（与旧客户端兼容） |
| 监听地址 / 监听端口 | `0.0.0.0` / `1161` | 161 需管理员权限，建议 1161 |
| 团体字（v2c） | `public` | 仅 v2c |
| 关联解析任务 | 可选 | 从 MIB 解析任务的 OID 自动生成对象 |
| 包含的 OID | 空 | 每行一个 OID（来自解析任务） |
| 表列行数（table_rows） | `3` | 表对象自动生成行数 |
| 自动补齐 system 组 | 开 | 补齐 `sysDescr` 等 system 组对象 |
| 手动对象 | 空 | 每行一条 JSON：`name/oid/type/value` |
| 测试 OID | `1.3.6.1.2.1.1.1.0` | 用于 GET/GETNEXT/GETBULK 自测 |
| GETBULK max-repetitions | `10` | GETBULK 自测参数 |

按钮：**启动**（长任务）/ **停止** / **保存配置档** / **删除配置档** / **测试 GET** / **测试 GETNEXT** / **测试 GETBULK**。

- 启动时按当前表单生成临时 JSON 配置并执行 `snmp_mock.py --config-json <tmp> --ndjson`；`request` 事件实时滚到日志视图。
- 停止后端口释放。可用 `python\snmp_mock_test.py 127.0.0.1 1161 public` 对运行中的 mock 做 GET/GETNEXT/GETBULK/SET 回归（需已装旧脚本依赖）。

---

## 四、插件系统（动态扩展）

插件 = **独立可执行程序** + `plugin.yaml` 清单；宿主以子进程方式拉起，通过 stdin/stdout 的 NDJSON JSON-RPC 2.0 通信（`descriptor` 握手 → `invoke` 运行 → `log`/`progress`/`table` 通知 → 结果返回）。

1. 「设置 → 插件管理」输入插件源目录（含 `plugin.yaml` 的目录，例如 `examples\ping-batch`）→ 点「安装并启用」。
2. 宿主校验清单 → 拷贝到 `<项目根>\plugins\<name>\`（限制 ≤500 文件 / ≤200MB，禁止路径穿越）→ 拉起进程 → 15 秒内 `descriptor` 握手 → 注册到导航「插件工具」。
3. 列表可「禁用 / 启用 / 卸载」；启用状态记录在 `plugins\plugins.lock.yaml`（勿手工编辑），下次启动自动恢复。
4. 插件不画 UI，只能声明 form / table / log 视图；导航图标可选 `mib / syslog / ipmi / snmp / send / ping / plugins`。

清单字段、协议样例、最小实现、管道调试与限制见 **[docs/plugin-development.md](docs/plugin-development.md)**；源码蓝本 `cmd\demo-ping\main.go`。

---

## 五、设置页

| 卡片 | 内容 |
| --- | --- |
| Python 运行环境 | 设置 `python_path`（填了会校验可执行，留空自动探测：`ITOPS_PYTHON` → 项目 `.venv` → PATH → `py -3`）；「探测」按钮显示当前选中的解释器；修改后新启动的动作立即生效 |
| IPMI 工具链（ipmitool） | 设置 `ipmitool_path`；留空从 PATH 查找 |
| 插件管理 | 源目录输入框 + 安装并启用 / 刷新；插件列表（运行中 / 已禁用 / 错误信息）+ 启用 / 禁用 / 卸载 |
| 外观 | 主题：浅色 / 深色切换 |
| 目录与关于 | 版本、数据目录、数据库路径、项目根、Python 脚本目录、插件目录 |

---

## 六、数据存储与导出

- **数据目录**：`%APPDATA%\com.whst-t.mib-parser\`（`ITOPS_DATA_DIR` 可覆盖），数据库 `mib_parser.db`（WAL 模式，单连接）。
- **旧 5 表（零改动）**：与旧客户端结构完全一致（MIB 解析任务 / OID 条目 / SNMP Mock 配置档 / 设置 等），旧库可直接打开。
- **新 4 表（幂等创建）**：
  - `tool_runs`：工具运行记录（`tool_id`：`syslog-parse` / `ipmi-parse` 等）；
  - `syslog_events`：Syslog 解析结果（按 run 归属）；
  - `ipmi_records`：IPMI 采集记录（`kind` = sensor / sel / selinfo / fru）；
  - `tool_profiles`：配置档（`tool_id`：`syslog-send` / `ipmi-mock`）。
- **导出目录**：`<项目根>\exports\`：
  - MIB：`oid_task{id}_{stamp}.csv|json`
  - Syslog：`syslog_run{id}_{stamp}.csv|json`
  - IPMI 解析：`ipmi_run{id}_{stamp}.csv`
  - IPMI Mock：`exports\ipmi-mock\sdr.csv`、`sensors.json`（可在表单修改导出目录）

---

## 七、构建、测试与手工联调

```powershell
cd it-ops-tookits
$env:GOPROXY = "off"
go build ./...
go vet ./...
go test ./...                                  # appinit / cmd/demo-ping / store / proc / builtin/ipmi / builtin/syslog / plugin / ui（ui 为离屏测试）
go test ./internal/ui/ -run TestPlugin -v      # 插件全流程：安装→导航→运行→表格→禁用→卸载
python tests\ipmi_mock_test.py                 # IPMI Mock 端到端（60 tick 推演、17 次告警、syslog 联动 17/17、seed 可复现、probe）
```

手工联调脚本：

```powershell
# Syslog 接收端（配合「Syslog 发送」或「IPMI Mock」的 syslog 转发验证）
python python\syslog_test.py --port 1514 --udp --count 20 --json

# 内置无头命令行接收验证器（Linux 服务器无 GUI 时直接跑；Go 原生，不依赖 Python）
# go build -o syslog-recv ./cmd/syslog-recv
./syslog-recv --host 0.0.0.0 --port 1514 --udp --count 20 --json
./syslog-recv --port 1515 --tcp --timeout 10
./syslog-recv --port 1516 --tls --json

# 无硬件演练 IPMI 解析（预录样例）
python python\ipmi_parse.py parse --mode local --fake-output tests\ipmitool_samples
# GUI 里则填表单「预录样例目录」= tests\ipmitool_samples

# 对运行中的 SNMP Mock 做协议回归（需旧依赖 pysnmp）
python python\snmp_mock_test.py 127.0.0.1 1161 public

# 真实 MIB 解析前的 Python 侧冒烟（需旧依赖）
<含 pysnmp 的 python> python\main.py --all <mib目录> --output-dir <输出目录>
```

> `internal\ui\ui_test.go` 用 `ui.NewTester(1400×900)` 离屏驱动真实 `App.view`，不需要桌面窗口。

---

## 八、打包发布

```powershell
.\package.ps1                 # vet + 单测 + 构建 + 收集 dist\it-ops-tookits + 生成 zip（并打开 dist）
.\package.bat                 # 批处理入口，参数同上（优先 pwsh，没有则用 Windows PowerShell）
```

| 参数 | 作用 |
| --- | --- |
| `-SkipTests` | 跳过 `go vet` 与 `go test ./...` |
| `-SkipBuild` | 跳过构建，复用 `build\` 与 `examples\ping-batch\bin\` 现有产物 |
| `-NoZip` | 只整理 `dist\it-ops-tookits\`，不生成 zip |
| `-NoOpen` | 结束后不自动打开 dist 文件夹 |
| `-DryRun` | 只打印将执行的命令与收集项 |
| `-Help` | 显示中文帮助 |

脚本行为（`CGO_ENABLED=0` 纯 Go 交叉编译，无需 C 工具链）：

1. 自动定位 Go（`GOEXE` → `GOROOT` → `D:\code_de\go` → PATH），未设置的 `GOPATH`/`GOPROXY`/`GOTOOLCHAIN` 补本机默认值（`D:\code\go`、`GOPROXY=off` 离线、`GOTOOLCHAIN=auto`）；
2. 校验必要文件存在（python 脚本 + 示例插件清单）；
3. `go vet ./...`、`go test ./...`（可 `-SkipTests`）；
4. 按目标矩阵交叉编译三套产物，每套含 **主程序 GUI** + **`syslog-recv` 无头 CLI** + **ping-batch 示例插件**：

   | 目标 | GOOS/GOARCH | 主程序 | CLI | 插件 |
   | --- | --- | --- | --- | --- |
   | windows-x64 | windows/amd64 | `it-ops-tookits.exe`（`-H windowsgui`） | `syslog-recv.exe` | `ping-batch.exe` |
   | linux-amd64 | linux/amd64 | `it-ops-tookits-linux-amd64` | `syslog-recv-linux-amd64` | `ping-batch-linux-amd64` |
   | linux-arm64 | linux/arm64 | `it-ops-tookits-linux-arm64` | `syslog-recv-linux-arm64` | `ping-batch-linux-arm64` |

5. 各目标分别收集到 `dist\it-ops-tookits\` / `dist\it-ops-tookits-linux-amd64\` / `dist\it-ops-tookits-linux-arm64\`（主程序 + CLI + `python\`（排除 `tests`/`.venv`/`__pycache__`）+ `examples\ping-batch\`（仅当前架构插件二进制）+ `docs\` + `README.md` + `plugins\README.txt`；图标仅 Windows 携带）；
6. 分别压缩为 `dist\it-ops-tookits-v<版本>-<windows-x64|linux-amd64|linux-arm64>.zip`（版本读 `mygo.json`，当前 `1.0.0`）。

> Linux 无头服务器（无图形界面）直接用包内的 `syslog-recv` 监听验证 syslog 接收；主程序 GUI 需带显示环境运行。

注意：

- 若 `dist\it-ops-tookits\it-ops-tookits.exe` 正在运行，脚本会提示无法清理目录，关闭程序后重试即可。
- `package.ps1` 以 **UTF-8 with BOM** 保存，Windows PowerShell 5.1 与 PowerShell 7 均可正确显示中文；修改脚本时请保持该编码。
- 应用图标（中华田园犬坐姿）由母版 `assets/brand_source.png` 经生成器产出：运行 `go test -tags genicon -run TestGenerateBrandAssets ./internal/ui/`，刷新 `assets/icon.ico`、`assets/icon.png`、内嵌用 `internal/ui/assets/brand_white.png`、`brand_blue.png`，以及 `cmd/toolbox/rsrc_windows_amd64.syso`。该 `.syso` 由 go build 自动链接进 exe，标题栏、任务栏与资源管理器均显示犬标；arm64 交叉编译需另生成对应架构的 syso。

---

## 九、目录结构

```
it-ops-tookits/
├── cmd/
│   ├── toolbox\main.go        # 入口：appinit → 注册 6 个内置工具 → 插件 LoadEnabled → ui.App.Run
│   ├── toolbox\rsrc_windows_amd64.syso  # 内嵌图标资源（go build 自动链接，生成器产出）
│   └── demo-ping\main.go      # 示例插件（Go 标准库 + 模块内 x/text 解码 GBK 中文 ping 输出，stdio NDJSON JSON-RPC）
├── .venv\                     # 本项目 Python 虚拟环境（Python 3.14 + pysnmp/pysmi；被 .gitignore 忽略，不进发布包）
├── internal/
│   ├── appinit\               # 数据目录 / SQLite / 项目根 / Python 解释器解析
│   ├── model\                 # 领域模型 + 时间工具
│   ├── store\                 # SQLite（modernc 纯 Go）：旧 5 表 + 新 4 表，幂等迁移
│   ├── proc\                  # 子进程托管：NDJSON 事件、进程树清理、UTF-8/GBK 解码
│   ├── events\                # 工具运行事件类型
│   ├── tool\                  # Tool SPI：Descriptor/Page/ViewSpec + Registry
│   ├── plugin\                # 插件系统：manifest / runtime / manager
│   ├── syslog\                # Go 原生 Syslog 引擎：解析 / 模板 DSL / 编码 / 传输 SPI（无 Python 依赖）
│   ├── builtin\
│   │   ├── mibparse\          # MIB 解析 + 结果浏览 + OID 树
│   │   ├── snmpmock\          # SNMP Mock
│   │   ├── syslog\            # Syslog 解析 / 模板 / 发送 / 接收（委托 internal/syslog 引擎）
│   │   └── ipmi\              # IPMI 解析 / IPMI Mock
│   └── ui\                    # MyGo 界面：app/nav/toolhost/theme/icons + 通用视图 + settings + ui_test
├── python\
│   ├── main.py mib_parser.py mib_service.py snmp_mock.py snmp_mock_test.py smoke_agent.py   # 旧文件，零改动
│   ├── requirements.txt mock_config.example.toml                                           # 旧文件，零改动
│   ├── syslog_test.py                                                                       # 可选独立接收端验证脚本（应用内不再调用）
│   ├── ipmi_parse.py ipmi_mock.py ipmi_mock_config.example.toml                            # 新增（纯标准库）
│   ├── samples\syslog\        # normal3164.log / normal5424.log / mixed.log
│   └── tests\                 # fake_service.py + ipmitool_samples\
├── tests\ipmi_mock_test.py    # IPMI Mock 端到端测试（Python）
├── examples\ping-batch\       # 示例插件（plugin.yaml + bin\ping-batch.exe / ping-batch-linux-amd64）
├── plugins\README.txt         # 运行时插件目录说明
├── docs\                      # 4 份文档（见第十二节）
├── assets\icon.ico / icon.png / brand_source.png
├── internal\ui\assets\brand_white.png / brand_blue.png   # 内嵌品牌位图（embed）
├── package.ps1 / package.bat  # 一键打包（UTF-8 BOM / 纯 ASCII）
├── mygo.json                  # MyGo 元信息（version 1.0.0）
├── go.mod / go.sum            # module it-ops-tookits（mygo v0.7.1、modernc sqlite、yaml.v3、x/text）
├── CLAUDE.md                  # 面向 AI Agent 的仓库速查
└── README.md
```

---

## 十、常见问题（FAQ）

| 现象 | 原因与处理 |
| --- | --- |
| MIB / Syslog / IPMI 解析提示「未找到可用的 Python 解释器」 | 需要 Python 3.11+。宿主会自动跳过 Windows 应用商店占位别名（`WindowsApps\python.exe`，执行返回 9009）并尝试 `py -3` 启动器；仍找不到时到「设置 → Python 运行环境」填真实 `python.exe` 绝对路径（点「探测」可预览当前选中项） |
| MIB 解析报缺 `pysnmp` / `pysmi` | 旧脚本依赖未装：用本项目根的 `.venv`（已装 pysnmp/pysmi），或在设置页把 `python_path` 指向旧项目 `.venv\Scripts\python.exe`，或目标环境里 `pip install -r python\requirements.txt` |
| 设置页显示「项目根」为空或脚本找不到 | exe 与 `python\` 不在同一发布目录：保持 `it-ops-tookits.exe` 与 `python\` 同级（或设置 `ITOPS_ROOT`） |
| Syslog 发送到 514 端口失败 / 无法绑定 | 514 是特权端口：接收端改用 1514 等高端口，或在管理员权限下运行 |
| IPMI 解析 `local` 模式报 ipmitool 不存在 | 未安装 ipmitool：填表单「预录样例目录」= `tests\ipmitool_samples` 离线演练，或到设置页/表单指定 ipmitool 路径 |
| IPMI Mock 的 syslog 告警收不到 | 状态机只在「状态迁移」时发告警（不是每个 tick 都发）；确认目标端口有 `syslog_test.py` 在监听且表单「越限告警转发 syslog」已勾选 |
| 插件安装/启用失败 | 看设置页错误行：清单校验、目录名必须等于清单 `name`、不能与内置工具重名、入口文件必须存在、15 秒内要返回 `descriptor`；详见 `docs\plugin-development.md` 第 7 节 |
| `package.ps1` 报无法清理 dist | `dist\it-ops-tookits\it-ops-tookits.exe` 正在运行或目录被占用：关闭后重试 |
| 双击 `package.bat` 窗口一闪而过 | 仅在失败时 `pause`；成功会直接退出并打开 dist 目录。可命令行运行 `.\package.bat -NoOpen` 查看输出 |
| 表格没有数据 | 先点表单里的「查询」或先运行一次解析/采集；运行中的表格需等任务完成 |

---

## 十一、已知限制

- **v1 范围**：IPMI Mock 不做 RMCP+ 协议仿真（输出文件 + syslog 告警）；插件只支持工具型 + form/table/log 原语；SNMP Mock 仅 v2c（沿用旧脚本）。
- **Windows 优先**：GUI 交互按 Windows x64 验收；Linux（amd64/arm64）已交叉编译主程序、`syslog-recv` CLI 与示例插件，无头服务器以 `syslog-recv` 为准，Linux GUI 未在带显示环境下实测。
- **真实硬件路径**：真实 BMC 的 `ipmitool` 采集、真实 MIB 解析端到端依赖本机环境，需人工按第七节命令验证；离线演练用 `--fake-output` / `tests\ipmitool_samples` 已覆盖解析逻辑。
- **TLS 发送**：`syslog-send` 的 `tls` 选项需要自行准备 TLS 接收端（如 `openssl s_server`）验证。

---

## 十二、文档索引

| 文档 | 内容 |
| --- | --- |
| [docs/refactor-plan.md](docs/refactor-plan.md) | 第一阶段：旧项目梳理 + 参考 Mayoi-itao / deploy-toolkit-go 的重构计划 |
| [docs/toolbox-architecture.md](docs/toolbox-architecture.md) | 工具箱总体架构：Tool SPI、导航三分组、插件 stdio JSON-RPC、数据表 |
| [docs/toolbox-detailed-design.md](docs/toolbox-detailed-design.md) | **主设计文档 v2**：契约 C1–C8、MyGo 规约 R1–R13、Syslog/IPMI 详细设计、Go 接口、任务卡 T01–T16、红线 |
| [docs/plugin-development.md](docs/plugin-development.md) | 插件开发指引（清单字段、协议、视图 DTO、最小实现、调试、限制） |
| [CLAUDE.md](CLAUDE.md) | 面向 AI Agent 的仓库速查（命令、架构地图、规约与踩坑） |

---

## 十三、红线与约定（改代码前必读）

1. `python\mib_parser.py`、`mib_service.py`、`snmp_mock.py`、`requirements.txt` 与既有 5 张表结构 **零改动**。
2. 新增 Python 脚本 **纯标准库**，不改 `requirements.txt`。
3. IPMI Mock 不做 RMCP+ 协议仿真；插件不画 UI。
4. 表格必须分页、树必须懒展开、日志必须截断（MyGo 每帧重建控件树）。
5. 全部界面文案、日志、注释使用中文；Windows 优先。