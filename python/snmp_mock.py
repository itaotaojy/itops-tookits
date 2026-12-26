#!/usr/bin/env python3
"""
SNMP Mock Agent - 可随意定义 OID 的 SNMPv2c 模拟服务。

========= 项目概述 =========
基于 pysnmp 7.x 实现 SNMP agent（command responder），用于：
1. 手动定义任意 OID 及其值（TOML 配置或命令行）
2. 从 MIB 解析结果数据库（Tauri 客户端的 mib_parser.db）导入整个任务或部分 OID
3. 对外提供标准 SNMPv2c 服务，第三方 NMS / snmpwalk / Zabbix 可直接访问
4. 支持 GET / GETNEXT / GETBULK / SET（写回内存）与动态值（递增/计时/随机）

========= 工作原理 =========
- pysnmp 的 agent 模式：把 OID 实例注册进引擎的 MIB 视图（exportSymbols），
  四个 responder 自动应答协议请求，无需自己处理 UDP/BER 编解码
- 每个对象导出两个节点：
    MibScalar/MibTableColumn  —— 定义节点（类型 + maxAccess）
    MibScalarInstance         —— 实例节点（标量 .0 后缀；表列 .N 行索引）
- 动态值：仿照官方 SysUpTime 的做法，定义 syntax 子类重写 clone()，
  每次 GET 时现算新值（无需后台线程，读取即刷新）

Usage:
    python snmp_mock.py --config mock_config.example.toml
    python snmp_mock.py --task-id 3                          # 导入任务 3 全部 OID
    python snmp_mock.py --task-id 3 --include-oid 1.3.6.1.2  # 只导入 ifMIB 子树
    python snmp_mock.py --list-tasks                          # 查看数据库里有哪些任务
    python snmp_mock.py --oid 1.3.6.1.4.1.9999.1=42 --port 1161   # 无配置文件直接起

    # Tauri 客户端托管模式：完整 JSON 配置 + NDJSON 事件流（stdout）
    python snmp_mock.py --config-json <path> --ndjson

    # 请求测试（客户端模式，不起 agent，stdout 恰好输出一行 JSON 结果）
    python snmp_mock.py --probe get --host 127.0.0.1 --port 1161 --probe-oid 1.3.6.1.2.1.1.1.0

验证（另一终端）:
    python snmp_mock_test.py 127.0.0.1 1161 public
"""

# ============================================================================
# 导入模块详解
# ============================================================================
import argparse          # 命令行参数
import asyncio           # 探测模式（pysnmp hlapi asyncio 风格）
import json              # 解析数据库里的 value_mapping_json / index_fields_json
import logging           # 日志
import random            # dynamic=random 策略
import re                # 对象名清洗成合法 Python 标识符
import sqlite3           # 只读访问解析结果数据库
import sys               # 退出码 / UTF-8 控制台
import time              # 动态值计算
import tomllib           # Python 3.11+ 标准库 TOML 解析
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from pysnmp import debug as snmpdebug
from pysnmp.carrier.asyncio.dgram import udp
from pysnmp.entity import config, engine
from pysnmp.entity.rfc3413 import cmdrsp
from pysnmp.entity.rfc3413.context import SnmpContext
from pysnmp.proto.rfc1902 import (
    Counter32, Counter64, Gauge32, Integer32, IpAddress, ObjectIdentifier,
    OctetString, TimeTicks,
)

# Windows 控制台默认 GBK，强制 UTF-8（与 mib_service.py 同样的处理）
sys.stdout.reconfigure(encoding="utf-8")
sys.stderr.reconfigure(encoding="utf-8")

logger = logging.getLogger("snmp_mock")

# 数据库默认位置：Tauri 客户端 app_data_dir 下的 mib_parser.db
DEFAULT_DB = (Path.home() / "AppData" / "Roaming" / "com.whst-t.mib-parser"
              / "mib_parser.db")


# ============================================================================
# 配置层：TOML 文件 + 命令行参数合并
# ============================================================================
@dataclass
class MockObject:
    """一个待注册的 OID 对象（可能展开成多个实例）。"""
    name: str                        # 对象名（同时作为字符串类占位值）
    oid: str                         # 点分 OID 字符串，如 "1.3.6.1.4.1.9999.1"
    type: str = "OctetString"        # SNMP 数据类型（会被 normalize_type 规整）
    value: Any = None                # 标量值；list 表示表列多行实例
    dynamic: str = ""                # "" 静态 / increment / uptime / random
    source: str = "manual"           # manual / db（日志统计用）


@dataclass
class Config:
    """合并后的运行配置（命令行优先于 TOML）。"""
    host: str = "0.0.0.0"
    port: int = 1161                 # 161 需管理员权限，默认用 1161
    community: str = "public"
    task_id: int = 0                 # >0 时从数据库导入该任务
    db_path: str = str(DEFAULT_DB)
    table_rows: int = 3              # 导入的表列对象生成几行实例
    include_oids: list[str] = field(default_factory=list)  # 前缀过滤，空 = 全部
    auto_system_group: bool = True   # 引擎未提供系统组时补齐
    objects: list[MockObject] = field(default_factory=list)
    ndjson: bool = False             # 客户端托管模式：stdout 逐行输出 JSON 事件


def emit(payload: dict) -> None:
    """NDJSON 模式下输出一行事件到 stdout 并立即 flush（客户端实时依赖此行为）。"""
    sys.stdout.write(json.dumps(payload, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def _apply_mapping(cfg: Config, data: dict) -> Config:
    """
    把 server/mock/objects 三段配置映射进 Config（TOML 与 JSON 同构，共用此逻辑）。
    """
    server = data.get("server", {})
    mock = data.get("mock", {})
    cfg.host = server.get("host", cfg.host)
    cfg.port = int(server.get("port", cfg.port))
    cfg.community = server.get("community", cfg.community)
    cfg.task_id = int(mock.get("task_id", cfg.task_id))
    cfg.db_path = mock.get("db_path", cfg.db_path)
    cfg.table_rows = int(mock.get("table_rows", cfg.table_rows))
    cfg.include_oids = list(mock.get("include_oids", []))
    cfg.auto_system_group = bool(mock.get("auto_system_group", True))

    for obj in data.get("objects", []):
        if "oid" not in obj or "name" not in obj:
            sys.exit("错误: [[objects]] 条目必须包含 name 和 oid 字段")
        cfg.objects.append(MockObject(
            name=str(obj["name"]), oid=str(obj["oid"]),
            type=str(obj.get("type", "OctetString")),
            value=obj.get("value"), dynamic=str(obj.get("dynamic", "")),
        ))
    return cfg


def load_config(args) -> Config:
    """
    TOML 配置 + 命令行参数 -> Config。

    命令行显式给出的参数（非默认值）覆盖 TOML 同名项；
    [[objects]] 数组解析为 MockObject 列表，--oid 参数追加重定义。
    """
    cfg = Config()

    if args.config_json:
        # Tauri 客户端托管模式：完整 JSON 配置文件（结构与 TOML 同构）
        path = Path(args.config_json)
        if not path.exists():
            sys.exit(f"错误: 配置文件不存在: {path}")
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
        cfg = _apply_mapping(cfg, data)
    elif args.config:
        path = Path(args.config)
        if not path.exists():
            sys.exit(f"错误: 配置文件不存在: {path}")
        with open(path, "rb") as f:
            data = tomllib.load(f)
        cfg = _apply_mapping(cfg, data)

    # 命令行覆盖（None/默认值表示用户没给）
    if args.host:
        cfg.host = args.host
    if args.port:
        cfg.port = args.port
    if args.community:
        cfg.community = args.community
    if args.task_id:
        cfg.task_id = args.task_id
    if args.db:
        cfg.db_path = args.db
    if args.table_rows:
        cfg.table_rows = args.table_rows
    if args.include_oid:
        cfg.include_oids = args.include_oid
    if args.no_system_group:
        cfg.auto_system_group = False

    # --oid NAME=1.2.3=VALUE 快速定义（可多次），格式: OID=值 或 OID:类型=值
    for spec in args.oid or []:
        try:
            oid_part, value_part = spec.split("=", 1)
            if ":" in oid_part:
                oid_str, type_name = oid_part.split(":", 1)
            else:
                oid_str, type_name = oid_part, "OctetString"
            # 数字统一按 int 处理，其余按字符串
            value: Any
            try:
                value = int(value_part)
            except ValueError:
                value = value_part
            cfg.objects.append(MockObject(
                name=oid_str.rsplit(".", 1)[-1], oid=oid_str,
                type=type_name, value=value))
        except ValueError:
            sys.exit(f"错误: --oid 格式应为 OID=值 或 OID:类型=值，收到: {spec}")

    return cfg


# ============================================================================
# 导入层：从解析结果数据库读取 OID 定义
# ============================================================================
def list_tasks(db_path: str) -> None:
    """打印数据库中的解析任务清单（辅助用户选 task_id）。"""
    db = Path(db_path)
    if not db.exists():
        sys.exit(f"错误: 数据库不存在: {db}")
    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    try:
        rows = conn.execute(
            "SELECT id, status, total_files, total_oids, source_path, created_at "
            "FROM parse_tasks ORDER BY id").fetchall()
    except sqlite3.OperationalError as e:
        sys.exit(f"错误: 读取任务表失败（不是有效的解析结果库？）: {e}")
    finally:
        conn.close()

    if not rows:
        print("数据库中没有任何解析任务")
        return
    print(f"{'ID':<5}{'状态':<10}{'文件':<6}{'OID数':<8}来源 / 时间")
    for tid, status, files, oids, src, created in rows:
        print(f"{tid:<5}{status:<10}{files:<6}{oids:<8}{src} / {created}")


def load_from_db(cfg: Config) -> tuple[list[MockObject], int]:
    """
    从解析结果数据库导入 OID -> MockObject 列表。

    过滤规则：
    - oid 与 data_type 都非空（结构节点 table/row 与纯 TC 条目天然被排除）
    - include_oids 前缀过滤（OID 等于过滤串或以 过滤串. 开头）
    - value_mapping_json 非空时取首个 itemValue 作为枚举占位值
    - index_fields_json 非空视为表列对象 -> 值展开为 list（table_rows 行）

    返回 (对象列表, 数据库总条数)。
    """
    db = Path(cfg.db_path)
    if not db.exists():
        sys.exit(f"错误: 数据库不存在: {db}（可用 --db 指定路径）")

    conn = sqlite3.connect(f"file:{db}?mode=ro", uri=True)
    try:
        rows = conn.execute(
            "SELECT name, oid, data_type, value_mapping_json, index_fields_json "
            "FROM oid_entries WHERE task_id = ? AND oid <> '' AND data_type <> ''",
            (cfg.task_id,)).fetchall()
    except sqlite3.OperationalError as e:
        sys.exit(f"错误: 读取 OID 表失败（不是有效的解析结果库？）: {e}")
    finally:
        conn.close()

    total = len(rows)
    objects: list[MockObject] = []
    for name, oid, data_type, vm_json, idx_json in rows:
        # 前缀过滤：空列表 = 全部保留
        if cfg.include_oids and not any(
                oid == f or oid.startswith(f + ".") for f in cfg.include_oids):
            continue

        value: Any = None
        try:
            mapping = json.loads(vm_json) if vm_json else []
            if mapping and "itemValue" in mapping[0]:
                value = int(mapping[0]["itemValue"])
        except (ValueError, TypeError):
            pass  # 解析失败则回退为类型占位值

        # 表列对象 -> 展开为 N 行占位值（值缺省时由类型规则生成）
        try:
            is_column = bool(json.loads(idx_json)) if idx_json else False
        except (ValueError, TypeError):
            is_column = False
        if is_column and value is None:
            value = [None] * cfg.table_rows

        objects.append(MockObject(name=name, oid=oid, type=data_type,
                                  value=value, source="db"))

    return objects, total


# ============================================================================
# 类型映射：解析出的数据类型字符串 -> pysnmp syntax 类 + 占位值
# ============================================================================
# 类型名规整表：MIB 常见写法（含厂商 TC 的基础类型）到 pysnmp 类
TYPE_MAP = {
    "INTEGER": Integer32, "INTEGER32": Integer32,
    "OCTET STRING": OctetString, "OCTETSTRING": OctetString,
    "STRING": OctetString, "DISPLAYSTRING": OctetString,
    "OBJECT IDENTIFIER": ObjectIdentifier, "OBJECTIDENTIFIER": ObjectIdentifier,
    "OID": ObjectIdentifier,
    "IPADDRESS": IpAddress,
    "COUNTER32": Counter32, "COUNTER64": Counter64,
    "GAUGE32": Gauge32, "UNSIGNED32": Gauge32,
    "TIMETICKS": TimeTicks,
}


def normalize_type(type_name: str):
    """数据类型字符串 -> (规整名, pysnmp syntax 类)。未知类型回退 OctetString。"""
    key = re.sub(r"\s+", "", str(type_name or "")).upper()
    # 去掉 "OCTET STRING (0..255)" 这类带约束的尾巴
    key = key.split("(")[0].strip()
    cls = TYPE_MAP.get(key, OctetString)
    return cls.__name__, cls


def placeholder_value(cls, name: str, oid_tuple: tuple):
    """按类型生成占位值（对象未配置 value 时使用）。"""
    if cls is IpAddress:
        return "127.0.0.1"
    if cls is ObjectIdentifier:
        return oid_tuple            # OID 类型的值是 tuple
    if cls in (Counter32, Counter64, Gauge32):
        return 0
    if cls is TimeTicks:
        return 100
    if cls is Integer32:
        return 1
    return name                     # 字符串类用对象名做占位


# ============================================================================
# 动态值：仿官方 SysUpTime，重写 clone() 让每次 GET 现算新值
# ============================================================================
def make_dynamic_syntax(cls, dynamic: str, initial):
    """
    按策略生成动态 syntax 子类。

    - uptime:   TimeTicks 自动计时（进程启动至今，百分之一秒）
    - increment: initial 起每秒 +1（适合 Counter 类）
    - random:   每次读取随机 0..100（适合 Gauge/Integer 类）
    动态对象一律只读（maxAccess=read-only），避免 SET 与现算值打架。
    """
    created_at = time.time()

    if dynamic == "uptime":
        class DynTimeTicks(TimeTicks):
            def clone(self, **kwargs):
                if "value" not in kwargs:
                    kwargs["value"] = int((time.time() - created_at) * 100) & 0xFFFFFFFF
                return TimeTicks.clone(self, **kwargs)
        return DynTimeTicks(0)

    if dynamic == "increment":
        base = int(initial) if initial is not None else 0

        class DynCounter(cls):
            def clone(self, **kwargs):
                if "value" not in kwargs:
                    elapsed = int(time.time() - created_at)
                    kwargs["value"] = base + elapsed
                return cls.clone(self, **kwargs)
        return DynCounter(base)

    if dynamic == "random":

        class DynRandom(cls):
            def clone(self, **kwargs):
                if "value" not in kwargs:
                    kwargs["value"] = random.randint(0, 100)
                return cls.clone(self, **kwargs)
        # 初始值本身也随机一次，避免 GETBULK 批量读时全是同一个值
        return DynRandom(random.randint(0, 100))

    sys.exit(f"错误: 未知 dynamic 策略: {dynamic}（可选 increment/uptime/random）")


# ============================================================================
# 注册层：MockObject -> MIB 节点 -> exportSymbols
# ============================================================================
def build_instances(obj: MockObject):
    """
    把一个 MockObject 展开为 (定义节点, [实例节点...]) 生成器需要的材料。

    展开规则：
    - value 是 list -> 表列对象，实例后缀 .1 .. .N（行索引）
    - 其余          -> 标量对象，实例后缀 .0
    - value 为 None -> 按类型占位值

    yields: (oid_tuple, instance_suffix, syntax_obj, max_access)
    """
    type_name, cls = normalize_type(obj.type)
    try:
        oid_tuple = tuple(int(p) for p in obj.oid.split("."))
    except ValueError:
        sys.exit(f"错误: 对象 {obj.name} 的 OID 含非数字段: {obj.oid}")

    if obj.dynamic:
        # 动态值：克隆出携带策略的 syntax 实例
        if isinstance(obj.value, list):
            sys.exit(f"错误: 对象 {obj.name} 动态值不支持 list（表列）")
        syntax = make_dynamic_syntax(cls, obj.dynamic, obj.value)
        yield oid_tuple, (0,), syntax, "read-only"
        return

    if isinstance(obj.value, list):
        # 表列对象：每行一个实例，行内值缺省时用占位值
        for i, v in enumerate(obj.value, start=1):
            v = placeholder_value(cls, obj.name, oid_tuple) if v is None else v
            yield oid_tuple, (i,), coerce_value(cls, v, obj, f"第{i}行"), "read-write"
    else:
        v = placeholder_value(cls, obj.name, oid_tuple) if obj.value is None else obj.value
        yield oid_tuple, (0,), coerce_value(cls, v, obj, "标量"), "read-write"


def coerce_value(cls, value, obj: MockObject, where: str):
    """把配置值转换为对应 syntax 类的实例（类型不符时给出可读错误）。"""
    try:
        if cls is ObjectIdentifier and isinstance(value, str):
            value = tuple(int(p) for p in value.split("."))
        return cls(value)
    except Exception as e:
        sys.exit(f"错误: 对象 {obj.name}（{where}）的值 {value!r} "
                 f"无法按类型 {cls.__name__} 解析: {e}")


def register_objects(snmp_engine, objects: list[MockObject]) -> dict:
    """
    将全部 MockObject 注册进引擎 MIB 视图。

    同一实例 OID 重复时后到者覆盖（手动定义优先于数据库导入——
    调用方保证手动对象排在导入对象之后）。

    返回统计: {"instances": N, "dynamic": K}
    """
    mib_builder = snmp_engine.get_mib_builder()
    MibScalar, MibScalarInstance = mib_builder.import_symbols(
        "SNMPv2-SMI", "MibScalar", "MibScalarInstance")

    definitions = {}   # 定义节点 OID tuple -> (MibScalar/MibTableColumn)
    instances = {}     # 实例 OID tuple -> MibScalarInstance（去重/覆盖）
    dynamic_count = 0

    for obj in objects:
        for oid_tuple, suffix, syntax, access in build_instances(obj):
            # 定义节点：同一 OID 只建一次；maxAccess 以最后出现为准。
            # 统一用 MibScalar 而非 MibTableColumn——pysnmp 的 MIB 索引器
            # 要求列对象必须挂在 MibTableRow 下（Orphan 检查），而 mock 的
            # 扁平布局没有合成父行；MibScalar 接受任意后缀实例，无此约束。
            if oid_tuple in definitions:
                definition = definitions[oid_tuple]
                definition.setMaxAccess(access)
            else:
                definition = MibScalar(oid_tuple, type(syntax)).setMaxAccess(access)
                definitions[oid_tuple] = definition

            inst_oid = oid_tuple + suffix
            if inst_oid in instances:
                logger.info("覆盖重复实例 %s（来源 %s）",
                            ".".join(map(str, inst_oid)), obj.source)
            if obj.dynamic:
                dynamic_count += 1
            instances[inst_oid] = MibScalarInstance(definition.name, suffix, syntax)

    # 全部导出到一个虚拟模块；符号名只需合法且唯一（序号即可，MIB 树按 OID 排序）
    symbols = {f"d{i}": d for i, d in enumerate(definitions.values())}
    symbols.update({f"i{i}": inst for i, inst in enumerate(instances.values())})
    mib_builder.export_symbols("__MOCK_MIB", **symbols)

    return {"instances": len(instances), "dynamic": dynamic_count}


def ensure_system_group(snmp_engine) -> int:
    """
    确认系统组（1.3.6.1.2.1.1）是否已可访问。

    pysnmp 引擎通常会自动加载内置 __SNMPv2-MIB 实例（sysDescr/sysUpTime
    等，其中 sysUpTime 本身就是自动递增的）。若未加载则补一组 mock 值。

    返回补齐的实例数。
    """
    sys_prefix = (1, 3, 6, 1, 2, 1, 1)
    mib_builder = snmp_engine.get_mib_builder()
    # 主动加载 SNMPv2-MIB（会连带加载其内置实例模块 __SNMPv2-MIB，
    # 含 sysDescr / 自动递增的 sysUpTime 等），再检查是否已覆盖系统组
    try:
        mib_builder.import_symbols("SNMPv2-MIB", "sysDescr")
    except Exception as e:  # 加载失败不致命，走下方补齐逻辑
        logger.debug("加载内置 SNMPv2-MIB 失败: %s", e)
    for module in list(getattr(mib_builder, "mibSymbols", {}).values()):
        for sym in list(module.values()):
            name = getattr(sym, "name", None)
            if isinstance(name, tuple) and name[:len(sys_prefix)] == sys_prefix:
                logger.info("系统组 (1.3.6.1.2.1.1) 由 pysnmp 内置 MIB 提供，"
                            "sysUpTime 自动递增，无需补齐")
                return 0

    # 引擎未提供 -> 补一组常用系统标量
    MibScalar, MibScalarInstance = mib_builder.import_symbols(
        "SNMPv2-SMI", "MibScalar", "MibScalarInstance")
    fallback = [
        ((1, 3, 6, 1, 2, 1, 1, 1), OctetString("PySNMP mock agent")),
        ((1, 3, 6, 1, 2, 1, 1, 2), ObjectIdentifier((1, 3, 6, 1, 4, 1, 9999))),
        ((1, 3, 6, 1, 2, 1, 1, 3), make_dynamic_syntax(TimeTicks, "uptime", None)),
        ((1, 3, 6, 1, 2, 1, 1, 4), OctetString("admin@mock")),
        ((1, 3, 6, 1, 2, 1, 1, 5), OctetString("mock-device")),
        ((1, 3, 6, 1, 2, 1, 1, 6), OctetString("mock-location")),
        ((1, 3, 6, 1, 2, 1, 1, 7), Integer32(72)),
    ]
    symbols = {}
    for i, (oid_tuple, syntax) in enumerate(fallback):
        scalar = MibScalar(oid_tuple, type(syntax)).setMaxAccess("read-only")
        symbols[f"sys{i}"] = scalar
        symbols[f"sysInst{i}"] = MibScalarInstance(scalar.name, (0,), syntax)
    mib_builder.export_symbols("__MOCK_SYS", **symbols)
    logger.info("已补齐系统组 %d 个实例", len(fallback))
    return len(fallback)


# ============================================================================
# 引擎层：组装 SnmpEngine 并进入服务循环
# ============================================================================

# PDU 类名 -> 日志用的操作名（pysnmp proto/rfc1905.py 的请求 PDU 类）
_PDU_OP_MAP = {
    "GetRequestPDU": "get",
    "GetNextRequestPDU": "getnext",
    "GetBulkRequestPDU": "getbulk",
    "SetRequestPDU": "set",
}


def make_request_observer(cfg: Config):
    """
    构造请求观察者回调（NDJSON 模式用）。

    注册到 pysnmp 引擎的 "rfc3412.receiveMessage:request" 执行点——
    agent 每收到一个请求 PDU 触发一次，上下文含 transportAddress（对端）、
    securityName（v2c 即团体字）、pdu（请求 PDU）。

    回调在事件循环线程内同步执行，必须快且不得抛异常（整体 try/except）。
    """
    def on_request(snmp_engine, execpoint, variables, cb_ctx):
        try:
            from pysnmp.proto.api import v2c
            pdu = variables.get("pdu")
            op = _PDU_OP_MAP.get(type(pdu).__name__, "other")
            oids = [str(vb[0]) for vb in v2c.apiPDU.get_varbinds(pdu)]
            peer_addr = variables.get("transportAddress")
            peer = f"{peer_addr[0]}:{peer_addr[1]}" if peer_addr else "?"
            max_repetitions = None
            if op == "getbulk":
                try:
                    max_repetitions = int(pdu.getComponentByName("max-repetitions"))
                except Exception:
                    pass
            # securityName 在 v2c 下是 add_v1_system 的内部名（如 "mock"），
            # 不是请求携带的团体字；wholeMsg 是原始报文字节，需先 BER 解码
            # 成 Message（mpmod/rfc3412.py:625 同款做法）再取 community 字段
            community = ""
            try:
                from pyasn1.codec.ber import decoder as ber_decoder
                from pysnmp.proto import rfc1901
                msg, _ = ber_decoder.decode(
                    variables["wholeMsg"], asn1Spec=rfc1901.Message())
                community = str(v2c.apiMessage.get_community(msg))
            except Exception:
                pass
            emit({"event": "request", "op": op, "oids": oids, "peer": peer,
                  "community": community,
                  "max_repetitions": max_repetitions})
        except Exception:
            pass  # 日志失败绝不影响请求处理
    return on_request


def serve(cfg: Config) -> None:
    """组装引擎：注册对象 -> 配置传输/团体字/VACM -> 启动四个 responder。"""
    objects = list(cfg.objects)          # 手动定义
    db_total = 0
    if cfg.task_id:
        imported, db_total = load_from_db(cfg)
        objects = imported + objects     # 手动在后，覆盖同名
        logger.info("从任务 %d 导入 %d/%d 个 OID 对象", cfg.task_id,
                    len(imported), db_total)

    if not objects:
        sys.exit("错误: 没有任何 OID 对象（用 --oid、--task-id 或配置文件定义）")

    snmp_engine = engine.SnmpEngine()

    stats = register_objects(snmp_engine, objects)
    if cfg.auto_system_group:
        stats["instances"] += ensure_system_group(snmp_engine)

    # UDP 监听 + v2c 团体字 + VACM 授权（读写视图放开整个 1.3.6，mock 不做细粒度 ACL）
    config.addSocketTransport(
        snmp_engine, udp.DOMAIN_NAME + (1,),
        udp.UdpTransport().open_server_mode((cfg.host, cfg.port)))
    config.add_v1_system(snmp_engine, "mock", cfg.community)
    config.add_vacm_user(snmp_engine, 2, "mock", "noAuthNoPriv",
                         readSubTree=(1, 3, 6), writeSubTree=(1, 3, 6))

    snmp_context = SnmpContext(snmp_engine)
    for responder in (cmdrsp.GetCommandResponder, cmdrsp.NextCommandResponder,
                      cmdrsp.BulkCommandResponder, cmdrsp.SetCommandResponder):
        responder(snmp_engine, snmp_context)

    # NDJSON 模式：注册请求观察者（收到请求即输出 request 事件）
    if cfg.ndjson:
        snmp_engine.observer.register_observer(
            make_request_observer(cfg), "rfc3412.receiveMessage:request")

    imported_count = len(objects) - len(cfg.objects)
    logger.info("=" * 62)
    logger.info("SNMPv2c mock 服务已启动")
    logger.info("  监听     : %s:%d (UDP)", cfg.host, cfg.port)
    logger.info("  团体字   : %s (读写)", cfg.community)
    logger.info("  实例总数 : %d（手动 %d / 导入 %d / 动态 %d）",
                stats["instances"], len(cfg.objects), imported_count,
                stats["dynamic"])
    if cfg.task_id:
        logger.info("  数据来源 : 任务 %d @ %s", cfg.task_id, cfg.db_path)
    logger.info("=" * 62)
    logger.info("Ctrl+C 停止服务")

    if cfg.ndjson:
        emit({"event": "started", "host": cfg.host, "port": cfg.port,
              "community": cfg.community, "instances": stats["instances"],
              "dynamic": stats["dynamic"], "imported": imported_count,
              "manual": len(cfg.objects)})

    try:
        snmp_engine.transport_dispatcher.job_started(1)
        snmp_engine.transport_dispatcher.run_dispatcher()
    except KeyboardInterrupt:
        logger.info("收到 Ctrl+C，服务停止")
    finally:
        snmp_engine.transport_dispatcher.close_dispatcher()
        if cfg.ndjson:
            emit({"event": "stopped", "reason": "normal", "error": ""})


# ============================================================================
# 命令行入口
# ============================================================================
# ============================================================================
# 探测模式：SNMP 客户端请求测试（请求测试工具的后端）
# ============================================================================
async def run_probe(op: str, host: str, port: int, community: str,
                    oids: list[str], max_repetitions: int) -> None:
    """
    对目标 agent 发起一次请求，stdout 恰好输出一行 JSON 结果。

    复用 snmp_mock_test.py 的 hlapi 写法（timeout=2, retries=1）。
    """
    from pysnmp.hlapi.v3arch.asyncio import (
        CommunityData, ContextData, ObjectIdentity, ObjectType, Null,
        SnmpEngine, UdpTransportTarget, get_cmd, next_cmd, bulk_cmd,
    )

    result = {"ok": False, "op": op, "varbinds": [], "error": ""}
    with SnmpEngine() as cli:
        try:
            tgt = await UdpTransportTarget.create((host, port), timeout=2, retries=1)
            cm = CommunityData(community)
            ctx = ContextData()
            vbs_in = [ObjectType(ObjectIdentity(o), Null()) for o in oids]

            if op == "get":
                ei, es, eidx, vbs = await get_cmd(cli, cm, tgt, ctx, *vbs_in)
            elif op == "getnext":
                ei, es, eidx, vbs = await next_cmd(cli, cm, tgt, ctx, *vbs_in)
            else:
                ei, es, eidx, vbs = await bulk_cmd(
                    cli, cm, tgt, ctx, 0, max_repetitions, *vbs_in)

            if ei:
                result["error"] = str(ei)
            elif es != 0:
                result["error"] = f"errorStatus={es} errorIndex={eidx}"
            else:
                result["ok"] = True
                for vb in vbs:
                    result["varbinds"].append({
                        "oid": str(vb[0]),
                        "type": type(vb[1]).__name__,
                        "value": vb[1].prettyPrint(),
                    })
        except Exception as e:
            result["error"] = str(e)

    emit(result)


def main():
    """解析参数 ->（可选）列任务 -> 合并配置 -> 启动服务。"""
    parser = argparse.ArgumentParser(
        description="SNMPv2c mock agent：随意定义 OID，对外提供 SNMP 服务")
    parser.add_argument("--config", help="TOML 配置文件路径（见 mock_config.example.toml）")
    parser.add_argument("--config-json", dest="config_json",
                        help="JSON 配置文件路径（Tauri 客户端托管模式，结构与 TOML 同构）")
    parser.add_argument("--ndjson", action="store_true",
                        help="客户端托管模式：stdout 逐行输出 JSON 事件（started/request/stopped）")
    parser.add_argument("--probe", choices=["get", "getnext", "getbulk"],
                        help="探测模式：作为客户端对目标发起一次请求后退出（stdout 一行 JSON）")
    parser.add_argument("--probe-oid", action="append", dest="probe_oid",
                        help="探测的 OID（可多次，多 varbind）")
    parser.add_argument("--max-repetitions", type=int, default=10,
                        dest="max_repetitions",
                        help="getbulk 的 max-repetitions（默认 10）")
    parser.add_argument("--host", help="监听地址（默认 0.0.0.0）")
    parser.add_argument("--port", type=int, help="监听端口（默认 1161，161 需管理员）")
    parser.add_argument("--community", help="v2c 团体字（默认 public）")
    parser.add_argument("--task-id", type=int, dest="task_id",
                        help="从解析结果数据库导入该任务的 OID")
    parser.add_argument("--db", help="解析结果数据库路径（默认 Tauri 应用数据目录）")
    parser.add_argument("--include-oid", action="append", dest="include_oid",
                        help="导入时只保留该 OID/前缀（可多次，默认全部）")
    parser.add_argument("--table-rows", type=int, dest="table_rows",
                        help="导入的表列对象生成几行实例（默认 3）")
    parser.add_argument("--oid", action="append",
                        help="快速定义 OID，格式 OID=值 或 OID:类型=值（可多次）")
    parser.add_argument("--no-system-group", action="store_true",
                        dest="no_system_group",
                        help="不补齐 SNMPv2-MIB 系统组")
    parser.add_argument("--list-tasks", action="store_true", dest="list_tasks",
                        help="列出数据库中的解析任务后退出")
    parser.add_argument("--verbose", action="store_true",
                        help="开启 pysnmp 协议调试日志（排障用）")
    args = parser.parse_args()

    logging.basicConfig(level=logging.INFO,
                        format="%(asctime)s %(levelname)s %(message)s",
                        datefmt="%H:%M:%S")
    if args.verbose:
        snmpdebug.set_logger(snmpdebug.Debug("io", "dsp", "acl"))

    # 探测模式：客户端请求测试，不起 agent；logging 提到 WARNING 保证 stdout 只有一行 JSON
    if args.probe:
        if not args.probe_oid:
            sys.exit("错误: --probe 需要至少一个 --probe-oid")
        logging.getLogger().setLevel(logging.WARNING)
        host = args.host or "127.0.0.1"
        port = args.port or 1161
        community = args.community or "public"
        asyncio.run(run_probe(args.probe, host, port, community,
                              args.probe_oid, args.max_repetitions))
        return

    if args.list_tasks:
        list_tasks(load_config(args).db_path if args.config or args.config_json or args.db
                   else str(DEFAULT_DB))
        return

    cfg = load_config(args)
    cfg.ndjson = args.ndjson
    serve(cfg)


if __name__ == "__main__":
    main()
