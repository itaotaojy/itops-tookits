# MIB Parser 客户端重构计划（Tauri/Vue → Go + MyGo）

> 参考 `Mayoi-itao`（Mayoi 编辑器）与 `deploy-toolkit-go`（部署工具）。
> 两者均为 **Go + MyGo** 架构：原生 GPU 自绘 UI，无 WebView、无 Electron，打包体积小、内存占用低。
> deploy-toolkit-go 与本项目形态最接近（子进程调用外部工具 + SQLite + 多页面 + 实时日志流），作为**架构蓝本**；Mayoi-itao 作为 UI 细节（表格/树/搜索/快捷键/主题）参考。

## 一、目标与原则

1. **功能零丢失**：重构前后，用户可见功能逐项对齐（见 P0 冒烟清单），不允许行为退化。
2. **Python 后端完全不动**：`mib_parser.py` / `mib_service.py` / `snmp_mock.py` / `main.py` 及 `requirements.txt` 一行不改，子进程调用契约（NDJSON 事件流）原样复用。
3. **数据库直接复用**：沿用现有 5 张表 schema（`parse_tasks` / `parse_files` / `oid_entries` / `settings` / `mock_profiles`），建表语句幂等，**旧库（%APPDATA%\com.whst-t.mib-parser\mib_parser.db）无缝打开**，历史任务与 mock 配置档不丢。
4. **UI 层整体重写**：Tauri 2 + Vue 3 + shadcn-vue → Go + MyGo 自绘界面，页面结构保持「左侧导航 + 4 页」（解析任务 / 结果浏览 / SNMP Mock / 设置）。
5. 旧 `app/`（Tauri 工程）在验收通过前**保留不删**，验收后归档（见 P7）。

## 二、现状盘点（重构的输入）

### 2.1 后端命令面（Rust `commands.rs` → Go backend 方法）

现有 19 个 Tauri 命令即新 Go 后端需要提供的全部能力：

| 分组 | 命令 | 对应 Go 方法（backend 包） |
|---|---|---|
| 解析 | start_parse / cancel_parse | `StartParse` / `CancelParse`（spawn `mib_service.py`） |
| 任务 | list_tasks / query_tasks / delete_task / get_task_files | `ListTasks` / `QueryTasks` / `DeleteTask` / `TaskFiles` |
| 结果 | query_oids / query_all_oids | `QueryOids`（分页+搜索）/ `QueryAllOids`（导出用） |
| 设置 | get_settings / set_python_path | `Settings` / `SetSetting` |
| Mock 配置档 | list/save/delete_mock_profile | `MockProfiles` / `SaveMockProfile` / `DeleteMockProfile` |
| Mock 运行 | start_mock / stop_mock / mock_status | `StartMock` / `StopMock` / `MockStatus`（spawn `snmp_mock.py --config-json --ndjson`） |
| Mock 测试 | mock_probe | `MockProbe`（spawn `--probe` 模式） |
| 辅助 | project_root / default_max_repetitions | `ProjectRoot` / 常量 |

### 2.2 数据模型（`db.rs` 已确认，Go `store` 包 1:1 移植）

- `parse_tasks`：source_path / mode / no_http / status / total·success·failed_files / total_oids / created_at / finished_at
- `parse_files`：file_name / module_name / status / oid_count / error
- `oid_entries`：mib_module / name / oid / description / data_type / value_mapping_json / index_fields_json / device_type / brand
- `settings`：key-value（python_path 等）
- `mock_profiles`：host / port / community / task_id / include_oids_json / table_rows / auto_system_group / objects_json
- 索引：task、oid、name 三条 + parse_files(task_id)

### 2.3 Python 子进程契约（复用点）

- `mib_service.py`：NDJSON 事件流（进度/单文件完成/OID 批量/结束/错误），Rust `runner.rs` 现有读取逻辑作为 Go 实现的规格说明。
- `snmp_mock.py`：`--config-json`（整份配置档 JSON 注入）+ `--ndjson`（运行日志/请求日志流）+ `--probe`（一次性质询测试），由 `mock_runner.rs` 现有逻辑作为规格。
- Python 解释器解析顺序：项目根 `.venv\Scripts\python.exe` → 设置页 python_path → PATH（Go 实现参考 deploy-toolkit-go `internal/build/python.go` 的 `resolvePythonInterp` / `venvPython`）。

## 三、目标架构（对齐 deploy-toolkit-go 的分层）

```
mib-parser/
├── main.py / mib_parser.py / mib_service.py / snmp_mock.py ...   # Python 后端，不动
├── docs/
└── client-go/                        # 新 Go 客户端（目录名可议，见 P1）
    ├── mygo.json                     # name=“MIB Parser”, main=./cmd/mibparser, out=build
    ├── go.mod                        # module mibparser；依赖 mygo、modernc.org/sqlite（纯 Go，无 CGO）
    ├── cmd/mibparser/main.go         # 入口：appinit.Init → ui.NewApp → Run（蓝本：toolkit/main.go）
    └── internal/
        ├── appinit/                  # 数据目录（沿用 %APPDATA%\com.whst-t.mib-parser）、日志、DB 打开
        ├── store/                    # SQLite 读写：5 张表 CRUD + 幂等建表迁移（移植 db.rs）
        ├── model/                    # ParseTask / OidEntry / MockProfile / MockObject 等结构体
        ├── proc/                     # 通用子进程引擎：spawn、逐行读、NDJSON 解码、
        │                             #   Windows GBK/ANSI 输出解码（参考 exec_decode.go）、取消与 kill
        ├── mipsvc/                   # mib_service.py 对接：事件分发 → 写库 + UiEvent 推送
        ├── mockagent/                # snmp_mock.py 对接：config-json 组装、ndjson 日志流、probe
        ├── events/                   # UiEvent 定义（任务进度、日志行、mock 请求日志、toast）
        └── ui/                       # MyGo 界面（蓝本：toolkit/internal/ui）
            ├── app.go                # App 结构体：状态 + mu 锁 + queue（主线程任务队列）+ 事件 pump
            ├── nav.go                # 左侧导航 + 4 页签切换 + toast 提示条
            ├── tasks.go              # 解析任务页（对应 TasksView.vue）
            ├── results.go            # 结果浏览页（ResultsView.vue：表格/树切换、搜索、导出）
            ├── mibtree.go            # OID 树控件（对应 MibTreeNode.vue + lib/mibTree.ts）
            ├── mock.go               # SNMP Mock 页（MockView.vue：配置档/多选/启停/测试/请求日志）
            ├── settings.go           # 设置页（SettingsView.vue：python 路径/版本/仓库地址）
            └── theme.go              # 主题与配色
```

**线程模型**（照搬 deploy-toolkit-go `app.go` 的注释约定）：
- 所有控件构建/回调在 MyGo 主线程；后台 goroutine（mipsvc/mockagent）只经 `events` 通道发 `UiEvent`；`pump()` 接收后写 mu 保护状态并 invalidate 重绘；`drain()` 在每帧开头统一执行主线程队列。

## 四、分阶段计划（约 10–12 个工作日）

### P0 基线冻结（0.5 天）
- 用现有客户端跑一遍完整冒烟清单并截图/记录（见 §六），作为验收基准。
- 固定测试数据：`tmp/all_mibs` 一批 + 已有真实 AppData 库的 DB 快照（拷贝备份）。
- 导出当前 DB 一份测试库（`--db` 指定），供后续 Go 端单测与联调。
- 验证：冒烟清单成文（对照验收用）；Python 依赖在 .venv 可用。

### P1 Go 骨架 + store 层（1 天）
- 建 `client-go/`、`go.mod`、`mygo.json`、`cmd/mibparser/main.go`、`appinit`、`store`、`model`。
- store 移植 db.rs 全部建表/索引/CRUD，**语句一字不改**（保证旧库兼容）。
- `go test`：内存库建表幂等、settings upsert、任务/OID 分页查询、mock_profiles 存取。
- 验证：单测全绿；程序能起一个空窗口并打开旧库无报错。

### P2 子进程引擎 + Python 解析器探测（1 天）
- `proc` 包：跨平台 spawn、stdout 逐行、NDJSON 逐行解析、取消（context + 进程 kill）、Windows 下 GBK→UTF-8 解码（抄 deploy-toolkit-go `exec_decode.go`）。
- Python 解释器解析：`.venv → 设置 → PATH`，含版本探测与缺失时的错误提示。
- `go test`：用假 python 脚本（输出固定 NDJSON）验证行读取、事件顺序、取消。
- 验证：Go 程序内能手动调 `mib_service.py` 解析一个目录，库中出现数据。

### P3 解析任务页（1.5 天）
- 页面：选目录/文件、禁止网络下载开关、开始/取消、实时进度（总数/成功/失败/OID 计数）、历史任务列表（搜索、分页、删除、文件明细展开）。
- `mipsvc`：事件 → store 落库 + UiEvent（进度/单文件状态/完成/失败原因）。
- 验证：P0 清单「解析」项逐条对齐（含 Q3 失败原因展示、取消即停）。

### P4 结果浏览页（2 天）
- 表格视图：分页、搜索（name/oid/description）、列（模块/名称/OID/类型/描述）、行展开枚举映射与索引字段。
- 树视图：Go 端由 `oid_entries` 构 OID 前缀树（移植 `lib/mibTree.ts` 逻辑），节点勾选/懒展开；大结果集注意一次只构子树。
- 导出 CSV（带 BOM）/ JSON：`QueryAllOids` 全量导出，写 `exports/`。
- 验证：与旧客户端同任务、同搜索词的行数与内容一致；CSV Excel 打开无乱码。

### P5 SNMP Mock 页（2.5 天）
- 配置档管理：列表/新建/复制/删除/切换，编辑表单（host/port/community/task_id/table_rows/auto_system_group）。
- OID 选择器：从解析任务结果构 MIB 树多选 → `include_oids_json`；手动对象编辑（oid/type/value/dynamic）→ `objects_json`。
- 运行控制：启停/状态（监听地址、实例数）、实时请求日志（来源 IP/团体字/PDU/varbinds，MyGo 文本区滚动+暂停）、GET/GETNEXT/GETBULK probe 测试面板。
- `mockagent`：`--config-json` 组装、`--ndjson` 日志流、`--probe` 请求-响应。
- 验证：mock 起服后 `snmp_mock_test.py 127.0.0.1 1161 public` 全 PASS；第三方 snmpwalk 抽查。

### P6 设置页 + 打包（1 天）
- 设置页：python 路径（含探测按钮）、DB 路径展示、版本号、仓库地址。
- 打包：`mygo` build（参考 deploy-toolkit-go 的 `package.ps1`/`mygo.json`/rsrc 图标）；图标沿用现有 `app/src-tauri/icons`。
- 版本自更新**降级为可选后续项**（先保证手装可用；如需要，移植 deploy-toolkit-go `internal/updater` 的 releases 检查 + helper 替换方案，另立一期）。
- 验证：`build/` 产物双击可跑，全部功能可用；卸载旧 Tauri 版后无残留影响。

### P7 对比验收与切换（1 天）
- 逐条跑 P0 冒烟清单，新旧客户端行为/数据对齐；用旧库直接打开验证数据继承。
- 更新 README（安装/构建/打包章节）、CLAUDE.md 项目结构说明。
- 归档 `app/`（移入 `legacy/app-tauri/` 或打 tag 后删除，按届时意愿定）。
- 收尾：删除 Go 端过程性临时代码，补关键单测。

## 五、风险与对策

| 风险 | 对策 |
|---|---|
| MyGo 控件能力不及 shadcn-vue（复杂表单/树） | deploy-toolkit-go 已用 MyGo 实现同级复杂度（配置详情页 7 万行 UI 代码）；P4/P5 先做 UI 最小闭环再补交互 |
| 大结果集（数万 OID）渲染卡顿 | Mayoi 经验：树按需展开 + 表格分页；必要时虚拟滚动（MyGo 每帧重建控件树，严禁一次构全树） |
| 旧库兼容 | store 建表语句与 db.rs 完全一致；P0 已备份库快照可回滚 |
| snmp_mock.py 输出编码/换行差异 | proc 层统一 CRLF 截断 + GBK 解码，P2 单测覆盖 |
| 更新签名体系（Tauri updater）失效 | 自更新列 P6 可选项，不阻塞主交付；期间沿用 Gitee 手动发 release |

## 六、P0 冒烟清单（验收基准，重构后逐项复跑）

1. 解析 `tmp/all_mibs` 目录：进度实时、成功/失败计数正确、可中途取消。
2. 依赖缺失文件解析失败原因可见（Q3 场景）。
3. 结果浏览：任务选择、搜索 `ifType`、表格分页、行展开枚举、切树视图。
4. 导出 CSV（Excel 打开不乱码）与 JSON，行数与库一致。
5. Mock：新建配置档、从 MIB 树勾选 OID、加手动对象、起停服务、请求测试三连、实时请求日志滚动。
6. `snmp_mock_test.py 127.0.0.1 1161 public` 断言全 PASS（GET/GETNEXT/GETBULK/SET）。
7. 设置：改 python 路径立即生效；无 python 时报「未找到 Python 解释器」。
8. 旧库直开：历史任务、配置档、设置项全部可见。

## 七、明确不做的事

- 不动 Python 任何文件与依赖版本。
- 不做新功能（UI 重构不是加需求的机会）；v3/Trap/多语言等沿用原「不做」边界。
- 不在本期做自动更新与多语言主题体系（只做一套干净主题）。
- 不做 macOS/Linux 适配（与现状一致，Windows 优先）。
