# IT Ops Toolkit UI 重设计方案（V2 · 整体架构与零删减版）

> 目标气质：**整洁、高端、大气、简单**。  
> 设计前提：  
> 1. **功能与工具 0 删减**——所有工具、页签、字段、按钮、列表动作、条件联动、视图原语与设置模块完整保留。  
> 2. **先设计整体信息架构与全局工作台骨架，再做视觉**——三套方案是三种不同的桌面工作模型，不是同一个详情页换三套颜色。  
> 3. **本轮不修改正式 Go 生产代码**——在用户选定方向后再进入 `internal/ui` 落地。技术底座继续为 Go + MyGo v0.7.1 原生自绘 UI。

---

## 1. 为什么第一版不成立，以及 V2 如何根治

### V1 的两个根因

1. **手工简化表单导致功能缺失**：V1 用手写静态卡片只画了 Syslog 发送的一小部分字段，漏掉 Syslog 模板、Syslog 接收两个工具，条件字段、`InlineActions`、模板 Presets/VarGroups、Profiles 行操作等没有被系统覆盖。
2. **只做单页皮肤，没有做整体架构**：三套方案共用一个详情页骨架，只换了配色；全局导航、配置集合与详情关系、多视图组合、跨工具运行任务、插件扩展和设置中心都没有独立设计。

### V2 的机制性保证

- **直接从源码提取 Schema**：用 Go AST 解析 `internal/builtin` 下各工具 `Descriptor()` 与 `Actions()`，生成 `tool-schema.json`，再用同一个元数据渲染器（`fieldHTML` / `renderFormPane` / `renderProfilesView` / Table / Tree / Log 渲染器）驱动 A、B、C 三套工作台。
- **布局只负责“槽位分配”，绝不负责“删减内容”**：三套方案只替换 Shell、路由组织、列表/详情映射、多视图停靠策略与动作条位置；字段与按钮由 Schema 全量生成。
- **自动化逐页核对**：在 Chrome CDP 中对 **3 套架构 × 8 个工具 × 10 个工具内 Page** 做真实 DOM 断言，同时检查运行时错误、首屏动作栏可见性与联动行为（报告见 `v2-qa-report.json`）。

---

## 2. 源码基线：必须完整承载的功能清单

仓库 `CLAUDE.md` 与部分旧测试注释写的“6 / 7 个内置工具”已经过时。以 `cmd/toolbox/main.go` 的实际注册顺序为准，共 **8 个内置工具**；随后 `plugin.Manager` 把已启用插件放入 `GroupPlugins`。

### 2.1 总体规模（AST 精确统计）

| 指标 | 数量 | 说明 |
| --- | ---: | --- |
| 内置工具 | 8 | MIB 解析、Syslog 解析、Syslog 模板、IPMI 解析、SNMP Mock、Syslog 发送、Syslog 接收、IPMI Mock |
| 工具内 Page（`PageSpec`） | 10 | MIB 解析独占 3 页（解析任务、结果浏览、OID 树），其余 7 个工具各 1 页 |
| `ViewSpec` 实例 | 32 | 含 `Form`、`Profiles`、`Table`、`Tree`、`Log` 各类槽位 |
| 字段声明 | 79 | `text / int / bool / enum / textarea / password` 全类型 |
| `FormSpec.Buttons` | 44 | 按钮 Label 全部按源码原文渲染（如“自检（跑 1 tick 写导出文件）”） |
| 字段 `InlineActions` | 2 | Syslog 发送的“解析并填充”（sample_raw 下）与“预览报文”（templates 下） |
| `ProfileActions` 位置 | 25 | 不含各行固定“详情”入口与 8 处 `NewLabel` |
| 设置中心模块 | 6 | 全部同页完整渲染，顶部锚点仅滚动定位、不隐藏其他模块 |

### 2.2 八个内置工具逐项核对

| 工具 ID（顺序同 `main.go`） | 名称 | 工具内 Page | 字段数 | Form 按钮（原文） | Profiles / 结果视图要点 |
| --- | --- | --- | ---: | --- | --- |
| `mib-parse` | MIB 解析 | 解析任务、结果浏览、OID 树（3 页） | 5（2+2+1） | 解析任务：开始解析、取消当前解析；结果浏览：查询、导出 CSV、导出 JSON；OID 树：加载树 | 任务 Profiles（查看结果*、删除、详情，`NewLabel` 新建任务）；Table“OID 条目”5 列；Tree“OID 树”懒加载 |
| `syslog-parse` | Syslog 解析 | Syslog 解析 | 4 | 开始解析、取消、查询、导出 CSV、导出 JSON | Profiles（新建任务、查看结果*、删除、详情）；Table“解析结果（syslog_events）”5 列 + 日志 |
| `syslog-template` | Syslog 模板 | 模板解析 | 3 | 预解析模板、解析验证、保存模板、删除模板 | Profiles 4 个 ProfileActions（预解析模板*、解析验证*、保存模板*、删除）+ 详情；Table“字段映射”2 列 + 日志 |
| `ipmi-parse` | IPMI 解析 | IPMI 解析 | 9 | 开始采集、取消、连通性探测、查询、导出 CSV | 9 个字段全部始终显示（源码无 `Visible`）；Profiles；Table“采集结果（ipmi_records）”8 列 + 日志 |
| `snmp-mock` | SNMP Mock | SNMP Mock | 11 | 启动、停止、保存配置档、删除配置档、测试 GET、测试 GETNEXT、测试 GETBULK | Profiles 列表 + 表单 + 日志；`task_id` 使用 `taskOptions` |
| `syslog-send` | Syslog 发送 | Syslog 发送 | 27 | 开始发送、停止、保存配置档、删除配置档、自检 | 2 个 InlineActions、6 个 Presets（含占位项共 7 个选项）、3 组 VarGroups 共 **15 个变量 token**、Samples 实时替换预览、Help 模板说明；多组 `Visible` 条件；无 Table |
| `syslog-recv` | Syslog 接收 | Syslog 接收 | 5 | 启动监听、停止、保存配置档、删除配置档、清空已接收、导出 CSV、导出 JSON | Form + Table“已接收报文”8 列 + Log 三视图同时存在 |
| `ipmi-mock` | IPMI Mock | IPMI Mock | 15 | 启动模拟、停止、保存配置档、删除配置档、自检（跑 1 tick 写导出文件） | Form + 日志，条件字段 `Visible` |

> 精确字段 Label、Hint、Row/Width、Advanced 标题、Visible 表达式与按钮列表以 `tool-schema.json` 及原型内「字段核对」页为唯一对照基准，避免文档转写误差。

---

## 3. 三方案共用契约：先统一底层架构，再让上层形态分化

三套方案都遵循以下共同规则，避免只做大桌面好看、细节行为走样。

### 3.1 路由与历史（`ui.Router`）

统一路由对象（仅新增外层壳状态，不破坏 `toolState`）：

```go
Route = {
  Kind:      "tool" | "settings" | "blueprint",
  ToolID:    string,           // 对应 Descriptor().ID
  PageID:    string,           // 对应 PageSpec.ID
  Mode:      "list" | "detail",// 与 toolState.mode 同步
  DetailID:  string,           // 与 toolState.detailID 同步（新建时为空）
}
```

- 前进、后退走 `ui.Router` 自带历史栈；`Ctrl K` 命令面板与全局搜索统一通过 `Router.Push` 跳转。
- 跨工具/跨页动作完全保留源码 `startAction` 语义：若 `Action.PageID` 非空且不等于当前 `pageID`，切换到 `act.PageID`，同时把 `ts.mode` 复位为 `"list"`、清空 `detailID`；不做“留在当前详情页”的私改。

### 3.2 Profiles 两态与动作防重入

- 完整保留 `mode=list`（Profiles 列表 + 页内 Log）与 `mode=detail`（Profile 详情）两态切换。
- Profiles 列表支持：搜索过滤、全部 `NewLabel`、每行全部 `ProfileActions`（保留 `LoadEntry` 标记与原始跨页跳转逻辑）、“详情”入口；动作失败/非选中态徽标与计数保持可读。
- 动作运行状态按 `actionID` 防重入：某个按钮正在运行时只禁用该 `actionID` 对应按钮，其他 `actionID` 按钮依然可并发点击；`LongRunning` 动作额外提供“任务中心”聚合查看与停止入口（工具页内原有按钮和日志一律不替代、不隐藏）。

### 3.3 视图原语 0 删减映射规则

通用布局算法遍历 `pg.Views` **全部分配**，绝不写 `views[0]` 或只取首个同类型视图：

- **Form**：按 `Sections` 原顺序渲染；`Row` / `Width` 决定行内并排与列宽；普通 Section 默认展开不折叠；只有源码标记 `Advanced` 的分组和 `Help` 允许折叠，且页面顶部常驻醒目的“高级参数 N”入口；`Section` 计数显示“当前可见 / 总数”（例如报文头部在 RFC5424 下显示 `8/10 项显示`）。
- **Visible 联动**：支持多依赖 `AND` 逻辑，如 `format` 切到 RFC3164 时 `PROCID` 隐藏、`PID3164` 出现，`stop_mode` 切到按条数/按时长时分别显示 `max_count` / `duration`。隐藏字段保留数据缓存，切回格式不丢输入。
- **InlineActions 与 templates**：字段内联按钮紧贴对应字段下方；`Presets`、`VarGroups`（15 个 token 点击插入）、`Samples` 替换预览、`Help` 完整保留。A/B 右侧还提供“报文预览与发送目标”摘要面板，把「预览报文」的结果和当前目标/协议/Facility 直接放在日志上方，减少来回滚动。
- **Table**：标题、总条数、Source 驱动筛选框、`PageSize`、上一页/下一页/页码、所有源码列（含宽度/弹性）齐全；正式落地用 LIMIT/OFFSET，不在内存全量取数（规约 R9）。
- **Tree**：标题、可见项数、`已选:` 回显、`Selectable`、懒加载 `Children`、选中高亮与展开状态缓存齐全。
- **Log**：终端配色与级别着色、`N 行` 计数、复制、清空、`2000` 行环形截断语义；长行单行省略显示，不产生丑陋横向滚动条。
- **紧凑查询条通用规则**：当某页同时满足“有 Table/Tree、无 Log、Form 字段总数 ≤ 4”（如 MIB 结果浏览 2 字段、OID 树 1 字段）时，三方案统一把 Form 渲染成顶部紧凑查询条，下方完整空间留给表格或懒加载树，避免左侧 1 个下拉框配一整列空白。

### 3.4 设置中心（6 模块同页）

1. **Python 运行环境**：路径保存 + 后台自动探测（探测中防重入、结果显示命中解释器）。
2. **IPMI 工具链（ipmitool）**：路径保存与 PATH 状态说明。
3. **插件管理**：插件源目录、安装并启用、刷新、启用/禁用（实时影响左侧导航插件组）、卸载（二次确认 Modal）。插件市场不虚构，原型中的第 2 个未启用插件仅作多状态展示。
4. **外观**：跟随系统 / 浅色 / 深色三档，原型内可真实切换预览主题。
5. **软件运行日志**：路径条、打开日志目录、刷新日志、`crash.log` 非空警告、自动折行最多 200 行、鼠标拖选松开自动复制并提示字符数、`Ctrl C / Ctrl A` 支持。
6. **目录与关于**：版本、数据目录、数据库、项目根、Python 脚本目录、日志目录、插件目录 7 行完整展示。

---

## 4. 三套整体架构方案（真正不同的工作模型）

### 方案 A｜矩阵 Matrix · 多栏停靠工作台（推荐重负载专业用户首选）

- **核心心智**：像 IDE / NOC 控制台的“停靠工作区”，面向**长时间并排监控与多视图交叉验证**。
- **全局空间骨架**：
  - 54px 最左全局图标轨：工作台、任务中心（运行角标 2）、`Ctrl K` 命令面板、架构蓝图、主题切换、设置中心。
  - 216px 全量分组工具侧栏：数据解析 4 个 + 模拟服务 4 个 + 插件组同屏可见，无需下拉翻页；组标题显示数量，工具名右侧保留源码 `Badge`（如 MIB 3、Syslog 解析 3），运行中的服务带绿色呼吸点。
  - 顶部 46px 上下文栏：前进/后退（`ui.Router` 历史）、面包屑、`Ctrl K` 快速跳转、`N 个任务运行中` 聚合入口。
  - 详情头：工具图标、名称、描述、来源分组、右侧“详情停靠 / 配置档列表”两态切换、配置档计数与字段清单核对入口；多 Page 工具下方排源码 `PageSpec.Title` 页签与源码 Badge。
- **多视图停靠规则**：
  - Form + Table/Tree + Log（如 Syslog 接收）：Form 左停靠（约 43%）+ Table 右停靠 + Log 底部通栏（154px 可拖高调高），三个视图首屏同屏可见。
  - Form + Log（如 Syslog 发送）：Form 左 60%（底部固定 5 个 Form.Buttons 动作条，独立滚动不跑丢）+ 右侧 40% 全高区（上方报文预览摘要、下方终端日志）。
  - 紧凑查询页：顶部查询条 + 全幅 Table/Tree。
- **列表/详情映射**：保留现有 `mode=list / detail` 两态；`list` 模式展示完整 Profiles 卡片流与行按钮、页内 Log，详情头可随时返回或弹出完整配置档选择层。
- **配色与质感**：深石墨 `#0D141D` + 工程蓝 `#4B9BFF` + 冷青绿运行态；细 1px 半透明描边、低噪声分组标题（01 / 02 编号与细线）、小圆角（5–7px），终端用深墨绿/蓝黑底。适合高频、暗光、长时间作业。

### 方案 B｜经纬 Atlas · 三栏主从工作台（推荐配置管理主场景，最稳妥易迁移）

- **核心心智**：传统桌面基础设施软件经典的「导航 → 对象集合 → 对象详情」稳定主从锚定，学习成本最低、对象切换最顺手。
- **全局空间骨架**：
  - 206px 深海军蓝主导航（`#131E33`）：品牌字标、工具分组（支持折叠）、插件入口、底部「架构蓝图 / 设置中心」与 Python/ipmitool/插件进程健康状态。
  - 276px 持久对象栏（仅在有 Profiles 的页面显示）：标题 + `NewLabel` 主按钮、搜索框、`全部 / 运行中 / 非运行` 筛选、完整 Profile 列表（名称、目标摘要、运行状态点、速率/停止方式/级别标签）；选中对象底部固定显示该对象全部 `ProfileActions` 与“详情”。
  - 右侧详情工作区：顶部 44px 历史/面包屑/Ctrl K/任务中心 + 详情头 + Page 页签。
- **多视图组合**：
  - 详情区左侧 Form（独立滚动 + 底部固定 Form.Buttons 动作栏）；右侧上方 Table/Tree、下方 Log 同屏堆叠。
  - 无 Table 时右侧上方“报文预览与目标”摘要、下方全高日志；Form 底部固定动作条始终可见。
  - 紧凑查询页：顶部紧凑查询条 + 下方全宽结果 Table / OID 树。
- **列表/详情映射（B 的差异点）**：
  - 保留 `mode=list` 全宽列表：切到「全宽列表」时对象栏收起，渲染完整 Profiles 列表（每行全部行按钮与动作一个不少）及 Log。
  - `mode=detail` 使用持久对象栏；**按对象缓存独立草稿 `entryDrafts`**（`map[entryID]formState`），切换左侧对象再切回，未保存输入不丢失（正式落地存于 `toolState` 满足规约 R4）。
- **配色与质感**：深海军蓝导航 + 纯白内容面 `#FFFFFF` + 冷雾灰底 `#F4F6FA` + 宝蓝 `#2D5BE3` 主色；状态色克制使用浅底色徽章。明亮办公环境与投影汇报场景下最清晰大气。

### 方案 C｜云帆 Deck · 领域门户与控制台甲板（推荐追求极简横向空间与任务直达）

- **核心心智**：去掉常驻左栏，把导航收进顶部“领域门户 + 全工具快捷带”，把行动集中到统一的**动作甲板（Action Deck）**，画布完全属于当前任务。
- **全局空间骨架**：
  - 52px 墨绿顶栏（`#14352E`）：品牌、领域 Mega-Menu（数据解析、模拟服务、插件工具，对应 `ui.Popover` / `ui.MenuButton`）、居中全局搜索/Ctrl K、运行任务 Popover、主题、设置。
  - 39px 全工具横向快捷带：数据解析、模拟服务、插件组所有工具一字排开，8 个内置工具一屏全可见、一键直达；右侧放蓝图与核对入口。工具或插件数量增多时按组折叠进 Mega-Menu 与溢出菜单，不挤占画布。
- **动作与多视图规则（C 的差异点）**：
  - `FormSpec.Buttons` 从表单底部提升为页面顶部统一的 **Action Deck（动作甲板）**：左侧显示当前表单标题、字段数与运行状态，右侧排放全部 Form.Buttons（主行动实心、次级描边、危险按钮红字），窗口变窄时按 `ui.Toolbar` 溢出规则收进最右菜单。**按钮一个不少，也永不因表单滚动而不可见。**
  - 下方 12 栅格画布：Form 左（约 58% / 5 栅格）+ 右侧 Table 与 Log 上下排，或无 Table 时右侧报文预览摘要 + 日志面板。
  - 紧凑查询页：查询条中的按钮说明指向动作甲板（动作甲板已完整承载同一组 Form.Buttons，避免重复两排按钮）。
- **列表/详情映射**：工具头保留“详情画布 / 配置档列表”两态切换与配置档抽屉；详情头可直接弹出配置档选择器切换 Profile，切换对象同样保留草稿缓存。
- **配色与质感**：建筑暖石 `#F1EFE9` 背景 + 纯白浮层面板 + 墨绿顶栏 `#14352E` + 深翡翠主色 `#0F6B5C`；无蓝色胶囊堆砌，秩序感来自网格、字重与留白。适合管理驾驶舱式工具箱与跨领域频繁跳转的用户。

---

## 5. 三架构横向对比与选型建议

| 维度 | A · 矩阵多栏停靠 | B · 经纬三栏主从 | C · 云帆门户甲板 |
| --- | --- | --- | --- |
| 设计对象 | 多视图并行工作区 | 对象/配置档集合与详情 | 领域切换与模块化任务画布 |
| 常驻全局导航 | 54px 图标轨 + 216px 工具栏 | 206px 深蓝主导航 | 52px 顶部门户 + 39px 全工具带（无常驻左栏） |
| Profiles 组织 | 保留 list/detail 两态 + 详情头弹出层 | 276px 持久对象栏 + 全宽 list 模式 | list/detail 两态 + 工具头/动作甲板对象抽屉 |
| 多 Form / Table / Log 排布 | 左停靠 + 右停靠 + 底部 Log Dock（或右全高 Log） | 左 Form，右上 Table/Tree、右下 Log | 动作甲板置顶，下方 Form 左 + Table/Log 右侧网格 |
| Form 按钮位置 | 表单底部固定栏（始终可见） | 表单底部固定栏（始终可见） | 顶部 Action Deck（与滚动解耦） |
| 草稿切换保护 | 按 Profile/entry 缓存于 `toolState`（建议） | 对象栏切换独立缓存 `entryDrafts` | 抽屉/列表切换独立缓存于 `toolState` |
| 横向空间利用率 | 中高（约 77% 宽用于工作区） | 中（对象栏占 276px，换来极致上下文稳定） | 最高（无左栏，画布接近全宽） |
| 主题默认 | 深石墨深色（支持三档切换） | 深海军蓝导航 + 暖白内容浅色 | 墨绿 + 建筑暖石浅色 |
| 最适合 | NOC、网络测试、协议回放、长时压测 | 日常配置档管理、企业运维标准桌面软件 | 追求极简首屏、宽屏画布、跨工具快速跳转 |
| 主要取舍 | 多栏同时停靠在窄屏下需启用降级规则 | 右侧工作区宽度相对窄（≥1366 宽屏体验最佳） | 用户需适应无左侧常驻栏的顶部领域导航 |

**推荐路径**：
- 若团队最看重**专业感与多视图一屏对照**（接收报文时一边改参数、一边看表格、一边看日志），优先选 **A**。
- 若希望**用户迁移最平滑、界面最经典耐看、对象切换心智最稳**，优先选 **B**（也是三方案中最容易与现有 `toolState.mode / detailID` 平滑映射的方案）。
- 若最看重**画布开阔、按钮永远触手可及、工具切换极快**，选 **C**。

---

## 6. MyGo v0.7.1 原生原语核对与状态/插件边界

以下 API 已逐一核对 `github.com/egoist/mygo@v0.7.1/docs/ui` 文档，不引入 WebView 或第三方控件：

| 架构能力 | MyGo v0.7.1 原生原语 / API | 落地要点 |
| --- | --- | --- |
| 全局路由与前进后退 | `ui.Router`（历史栈、`Push` / `Back` / `Forward`） | 主线程消费路由变化并同步 `toolState.pageID / mode / detailID` |
| 工具分组导航 | `ui.Sidebar` / `ui.SidebarSection` 或普通 `Column` + 行组件 | 插件入口仅遍历 `GroupPlugins` 当前已启用列表 |
| 可拖分栏与停靠比例 | `ui.Split` / `ui.SplitVerticalPercent`（比例 `*float32` 存 state） | 分栏比例持久化到 `App.shellState` 或 `toolState`（规约 R4） |
| 紧凑查询条 / 动作甲板 | `ui.Toolbar` | 宽度不足自动收入最右溢出菜单，不截断按钮功能 |
| 领域菜单 / 顶部下拉 | `ui.MenuButton` / `Element.Menu` | Mega-Menu 项绑定路由跳转，子菜单项数随 Schema 动态生成 |
| 配置档选择器 / 任务面板 | `ui.Popover` / `ui.PopoverBase`（含 `AttachTo` 锚点） | 浮层关闭后焦点回到触发元素；不遮死后台日志滚动 |
| 命令面板 / 预览 / 卸载确认 | `ui.Modal` | 自带焦点圈定、Esc 关闭；点击外部关闭按需开启 |
| 通用表单与列表 | `TextInput` / `NumberInput` / `Select` / `Checkbox` / `Textarea`（以仓库现有封装为准） | 稳定 Key = `toolID + pageID + viewID + field.Key`（规约 R7） |

> **重要避坑**：MyGo 的 `ui.Inspector` 是 F12 开发者 DOM 检查器，**不是**业务用的“右侧属性/对象检查器”。三方案中的对象栏、预览摘要和业务停靠面板全部用普通 `Box / Column` 或 `ui.Split` 搭建。

### 6.1 状态归属与线程红线（与仓库规约对齐）

- **R1 主线程独占 UI 状态**：所有路由、草稿、折叠、分栏比例与列表选中只在主线程读写；后台 goroutine 仅向队列投递事件。
- **R2 异步过期代次**：切换工具、切换 Profile、刷新选项或触发 `OptionsFn` 时携带 generation token，过期结果直接丢弃，防止旧工具下拉框覆盖新工具。
- **R4 状态持久归属**：分栏比例、折叠分组、列表筛选、树展开节点、`entryDrafts` 存放在 `App` 或 `toolState`，不要放在每次重建即销毁的局部组件变量里。
- **R6 / R7 闭包与 Key**：循环渲染字段和按钮时使用当次迭代局部副本；DOM/控件 Key 加入 `toolID/pageID/viewID` 前缀保证唯一稳定。
- **R9 大数据量性能**：Table 继续数据库层 `LIMIT/OFFSET`；Tree 保持 `Children` 懒加载；Log 保持 2000 行截断。V2 的全局任务中心是**附加聚合层**，工具页内按钮与日志原样保留。

### 6.2 插件契约与工程边界

- `internal/ui` **不得 import** `internal/builtin/*` 具体工具包；所有工作台只消费 `tool.Descriptor` / `PageSpec` / `ViewSpec` / `FormSpec` / `ProfilesSpec` 等通用 Schema。
- 插件继续放在 `GroupPlugins` 分组中，与内置工具走完全同一套字段、Profiles、Table/Tree/Log 渲染器和动作调度器；插件声明的多个同类型 `ViewSpec` 也会全部进入槽位，不会被丢弃。
- 不得改动 Python 脚本（`python/mib_parser.py`、`mib_service.py`、`snmp_mock.py`）、`requirements.txt` 与既有 5 张数据库表结构；界面文案、代码注释与日志保持中文。

---

## 7. 原型交互与文件说明

### 7.1 单文件交互原型里可以直接体验

- 默认打开为「三架构对比总览」，顶部导览条可一键切换 **A / B / C 工作台**、三架构总览、设置中心、架构蓝图、字段核对，并支持「纯净视图」（隐藏导览条，模拟真实桌面软件全屏）。
- 三套方案均支持：
  - 8 个内置工具 + 插件分组导航、工具内多 Page 页签（如 MIB 解析的 3 页）；
  - Profiles `list / detail` 切换、搜索、新建配置档（`NewLabel`）、行内 ProfileActions（含跨页 `PageID` 跳转与列表态复位）、“详情”；
  - 字段输入与 `Visible` 实时联动（Syslog 发送切换 RFC5424 / RFC3164 / Raw / 自定义模板、停止方式、时间来源均可试）；顶部“高级参数 7”按钮或原位置折叠区展开高级区；
  - 模板 Presets 追加示例行、点击 15 个变量 token 插入到光标/末尾、示例替换预览、Help 展开；「解析并填充」自动解析粘贴报文回填表单，「预览报文」打开完整报文预览弹窗（或在右侧预览面板查看）；
  - `Ctrl K`（或顶部搜索）命令面板检索并跳转工具/动作；顶部任务中心查看预置运行中的 SNMP Mock 与 Syslog 接收；按钮运行态防重入与停止模拟、日志复制/清空模拟；
  - 主题三档切换、插件启用/禁用实时改变左侧导航、卸载二次确认弹窗、软件运行日志拖选松开自动复制提示。

### 7.2 交付物清单（均位于 `design/ui-redesign/`）

| 文件 | 内容 |
| --- | --- |
| `IT-Ops-Toolkit-UI重设计三方案.html` | V2 单文件自包含交互原型（内联 AST Schema 与全部 CSS/JS，本地可直接打开，线上同一链接已覆盖更新） |
| `UI重设计方案说明.md` | 本说明文档（整体架构、契约、MyGo 原语、零删减规格与对比选型） |
| `tool-schema.json` | Go AST 提取并经工具 ID/动态选项修正的完整功能规格源数据 |
| `v2-qa-report.json` | Chrome CDP 自动化完整性核对原始报告（字段、按钮、内联动作、Profiles、联动、可视区与运行时错误） |
| `v2-architecture-overview.png` | 三架构对比总览预览图 |
| `v2-a-dock.png` / `v2-b-master-detail.png` / `v2-c-portal-deck.png` | A / B / C 在 Syslog 发送（27 字段最复杂工具）下的工作台截图 |
| `v2-a-parse-multiview.png` | A 在 Syslog 解析下的 Form + Table + Log 三视图同时停靠截图 |
| `v2-b-mib-tree.png` | B 在 MIB OID 树下的紧凑查询条 + 懒加载树截图 |
| `v2-c-settings.png` | C 的 6 模块设置中心同页完整展示截图 |
| `v2-a-blueprint.png` | 架构蓝图页面截图（线框、路由/状态伪代码、MyGo 原语映射） |
| `v2-audit-check.png` | 功能零删减核对页截图（AST 数字与逐工具核对表） |

---

## 8. 自动化验证结果（真实浏览器 CDP 实测）

| 验证项 | 结果 |
| --- | --- |
| 3 架构 × 8 工具 × 10 Page 的字段 key 集合与 DOM 数量 | 与 Schema 完全一致，`missingFields=[]`、`fieldDomCount == fields` |
| 79 个字段的 Label 文本 | 与源码原文一致，`badLabels=[]` |
| 44 处 Form.Buttons 与 2 处 InlineActions | 全部存在且文案一致（A/B 在底部动作条，C 在顶部 Action Deck） |
| 非 Profiles 视图槽位（Table / Tree / Log） | 按 `ViewSpec.ID` 检查全部存在，`missingViews=[]` |
| 含 Profiles 工具的 list 模式 | 每行按钮、行内动作 Label、`NewLabel`、“详情”全部存在 |
| `Visible` 条件联动 | 默认 RFC5424 显示 `procid`、隐藏 `pid3164`；切 RFC3164 后反转，全部通过 |
| 高级参数折叠展开与模板 Presets | 展开后高级字段可见；Preset 追加后模板行数 2 → 4 |
| `templates` Presets / VarGroups / Help | Presets 7 个选项（6 预设 + 占位）、VarGroups **15 个 token**（修正早期测试脚本误写 14 的断言）、Help 完整 |
| 设置中心 6 模块、MIB 3 页签、预览弹窗、`Ctrl K`、插件启用禁用、字段核对页自洽 | 全部通过 |
| 首屏动作栏实际可见性（非仅存在于 DOM） | A/B 表单底部动作栏实测 `top=911, bottom=960`（视口高 960）可见；C 顶部 Action Deck 可见；三方案日志横向滚动均关闭 |
| OID 树默认展开 | 默认展开 12 个节点，选中 `ifDescr` 可见并高亮 |
| 浏览器 `Runtime.exceptionThrown` 与 console error | **均为 0**；最终 `FAILURES = []` |

> 本轮没有改动 `cmd/` 或 `internal/` 下任何正式 Go 源码。下一步只需确定选 **A、B 还是 C**（也可以说明希望融合哪两个方案的局部特性，例如“用 B 的主从骨架 + A 的深石墨深色专业主题”），即可按选定架构在 `internal/ui` 中分阶段落地并补 `ui.NewTester` 回归测试。
