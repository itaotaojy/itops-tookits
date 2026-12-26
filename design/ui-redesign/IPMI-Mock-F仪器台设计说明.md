# IPMI Mock · UI 设计说明 v3（7 条监控探针结果 Mock · 双端口单实例 · 多配置）

状态：**仅设计阶段**（未改 Go / Python 代码）。
原型：`design/ui-redesign/IPMI-Mock-F-Instrument.html`（已更新发布到原应用 `app_17mq3p691y0`）。

## 1. 保留 v2 的核心规则

- **服务定位**：Mock 一个对外提供采集能力的 BMC/IPMI 服务，供其它服务器的监控系统采集；支持保存**多套配置档**，但同一时刻**只能启动一套**（默认端口独占）。
- **左侧只突出「名称」**：左栏只有大号「配置档名称」输入框、可搜索的多配置列表（标 `运行中` / `备用`）、双端口服务状态屏。
- **原 15 个字段零删减**：除 `name`（左栏）和 `sensors`（右侧「清单原文」页签，10 列原文可编辑与搜索）外，其余 13 个字段（hostname/tick/seed/duration、文件导出 3 项、Syslog 联动 6 项）继续完整收在右上角「参数设置」弹层。
- **不要的两个模块**：不做「状态迁移」卡、不做「导出快照预览」卡。
- **零自作主张与防误点**：`runningId` 与 `editingId` 分离；其它配置在线时不偷偷先停后启，而是禁用启动并写明端口占用原因；修改任意参数或命令返回内容触发 dirty，`保存配置档` 橙框高亮 `●`；原 5 个按钮 label 与顺序原样保留在底部。

## 2. 7 条监控探针命令全覆盖（本轮新增）

按用户给出的监控系统 Java 常量，主界面默认打开 `02 采集结果模拟 → 探针命令 (7)`，直接以常量名呈现（用户可一键按 `全部 7 / ipmitool 5 / Dell racadm 2` 过滤、按常量名或返回内容搜索）：

| 常量标识 | 协议与端口 | 命令模板（%s 依次为 user / pass / host） | 默认生成来源与输出格式 |
| --- | --- | --- | --- |
| `POWER_STATUS` | IPMI over LAN · UDP 623 | `ipmitool -I lanplus -U %s -P %s -H %s power status` | `Chassis Power is on` / `off` |
| `FRU` | UDP 623 | `... fru` | 标准 `FRU Device Description : ...` + 缩进 `Key : Value` 多块（兼容仓库 `fru_print.txt`） |
| `SDR_LIST` | UDP 623 | `... sdr elist` | **由右侧「传感器」视图读数与阈值自动渲染 `sdr elist` 紧凑格式**（不是 `sensor list` 的 10 列） |
| `DELL_HWINVENTORY` | Dell RACADM · TCP 443 | `racadm -u %s -p %s -r %s --nocertwarn hwinventory` | `Hardware Inventory` + `---` 分隔线 + `[InstanceID: ...]` + `Key = Value` 属性 |
| `DELL_SEL_LOG` | TCP 443 | `... --nocertwarn getsel` | `Record:` / `Date/Time:` / `Source:` / `Severity:` / `Description:` 五行块 + 分隔线 |
| `CHASSIS_STATUS` | UDP 623 | `... chassis status` | 11 行 `System Power` / `Power Overload` / `Power Restore Policy` 等键值 |
| `SEL_LOG` | UDP 623 | `... sel list last 10 \| tac` | `ID \| 日期 \| 时间 \| 传感器 \| 事件 \| Asserted/Deasserted` 最近 10 条正序 |

### 底层状态联动（不让同一台 BMC 自相矛盾）
- **电源一致性**：`POWER_STATUS` 与 `CHASSIS_STATUS` 共享一个电源开关状态，弹窗里可一键切 on/off，避免监控先后查询拿到一 on 一 off。
- **传感器一致性**：`sdr elist` 与右侧「传感器」看板、`清单原文` 联动；启动模拟时读数按策略推进，`sdr elist` 预览同步变化。
- **SEL 一致性**：`SEL_LOG`（ipmitool 格式）与 `DELL_SEL_LOG`（racadm getsel 格式）来自同一组底层事件，只是渲染格式不同。
- **SEL 管道说明**：`| tac` 在监控客户端 shell 执行，服务端在 IPMI 协议层按正常顺序返回最近 10 条即可；弹窗提供「模拟监控端执行 `| tac` 后的顺序」开关，供核对监控最终解析顺序。

### 单条命令的三种返回策略 + 原文覆盖
- 每条命令表格内可直接下拉切换：**正常返回** / **空结果（exit 0，stdout 为空）** / **命令报错（exit 1，返回 stderr）**，方便测监控探针的空结果容错与异常分支。
- 点「预览 / 编辑」打开统一弹窗：左侧 7 条命令导航一键切换（不用反复开关窗），顶部可填 `%s` 对应的 user / pass / host 实时拼出**完整可复制命令**，下方 `结果预览`（黑屏终端展示 exit code 与 stdout/stderr、字节数）与 `编辑返回原文`（直接粘贴真实机器抓下来的输出文本）双页签；改原文后该行标为「自定义」，可随时一键「恢复联动生成 ↺」。
- 这 7 条命令的 `mode` 与 `custom` 配置随配置档保存（扩展配置档 JSON 中的 `cmd_mock` 字段，不改原 15 字段名）。

## 3. 端口与落地实现必须交代的真实约束

1. **Java 常量没传非标准端口**：`ipmitool` 未加 `-p`，`racadm -r` 未指定端口，所以监控端固定连 **UDP 623** 与 **TCP 443**；若用非默认端口，监控侧 Java 模板必须改，不能只在 Mock 端改端口。
2. **两类探针走两种网络协议**：
   - 5 条 `ipmitool -I lanplus` 走 **RMCP+/IPMI 2.0 over UDP 623**（RAKP 会话认证 + IPMI 命令字返回结构化数据，由对端真实 `ipmitool` 二进制负责排版输出）。
   - 2 条 Dell `racadm` 远程模式（`-r` + `--nocertwarn`）走 **iDRAC HTTPS / WS-Man（TCP 443）**，`--nocertwarn` 表示客户端忽略自签证书校验；Mock 端若要真被 `racadm` 采到，需要同时提供 HTTPS/WS-Man 响应（或明确改用本机脚本拦截 `racadm` 可执行文件的替代方案）。
3. **特权端口 443**：TCP 443 < 1024，Linux 非 root 且没有 `CAP_NET_BIND_SERVICE` 时绑定会失败；运维常在无管理员权限跳板机运行，实现时需检测绑定错误并给出明确授权指引（`setcap cap_net_bind_service=+ep` 或改系统策略），**不能把绑定失败伪装成“在线可采集”**。
4. **单实例锁扩大到两个端口**：同一时刻只允许一套配置占用 UDP 623 与 TCP 443；启动时若任一端口被本机其它进程占用（EADDRINUSE），需如实报错回滚另一端口，不能半上线。
5. **现状差距仍未消除**：仓库当前 `python/ipmi_mock.py` 与 `mock_tool.go` v1 只做数值演进 + CSV/JSON 导出 + Syslog/NDJSON，**不监听任何端口**，`docs/toolbox-architecture.md` 也把 RMCP+ 全协议仿真列为 v2 插件。因此：
   - 若目标是让其它服务器**原版 `ipmitool` / `racadm`** 直接采集，实现阶段必须做真实协议端（UDP 623 + TCP 443）。
   - 若监控系统就部署在一台能控制 PATH 的主机上，还有一条**轻量替代路线**：用同名包装脚本（`ipmitool`、`racadm`）放到 PATH 前列，按命令尾参（`power status`/`fru`/`sdr elist`/`hwinventory`/`getsel`/`chassis status`/`sel list last 10`）直接输出这里的自定义原文——这样连 RMCP+/WS-Man 都不用写，且同一台主机可用非 623 端口/无 root 跑。原型在「自定义原文」层完全兼容这两种路线。
6. **fixtures 补充建议**：仓库 `tests/ipmitool_samples/` 现有 `fru_print.txt`、`sel_list.txt`、`sensor_list.txt`，建议实现时补一份真机 `sdr_elist.txt`（本设计中的 `sdr elist` 默认文本已按紧凑 6 列结构给出，列宽与离散状态字需以真机样例最终校对）及真实 `racadm hwinventory` 导出片段，作为默认返回模板与单元测试基准。

## 4. 服务认证位置与策略（本轮调整）

- 探针命令返回设置弹窗**不再展示用户名、密码、目标主机**，只显示子命令标识（如 `ipmitool › power status`）与协议端口，提供「服务认证设置 ›」跳转。
- 认证配置归入配置档，放在模拟台右上角「参数设置 → 服务认证」页签，并联动 dirty 高亮；左侧服务状态屏只读显示当前策略（宽松放行 / 严格 用户 / 拒绝登录）。
- 三档策略：**宽松放行（默认）**（接受监控端携带的凭据完成 lanplus 会话握手，不比对具体密码）/ **严格校验账号密码**（auth_user/auth_pass 必填且匹配，测密码配错）/ **拒绝一切登录**（模拟鉴权故障、HTTP 401）。
- 协议事实：监控 Java 命令固定带 `-U/-P` 和 `-I lanplus`，客户端必然携带凭据并完成 RAKP 会话握手；Mock 可选的是“是否校验这组凭据”。IPMI 2.0 密码常用上限 20 字节。
