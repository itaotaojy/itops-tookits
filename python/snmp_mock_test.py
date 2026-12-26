#!/usr/bin/env python3
"""
SNMP Mock Agent 客户端验证脚本。

对目标 agent 依次执行 GET / GETNEXT / GETBULK / SET 并断言结果，
全部通过打印 ALL PASS；任一断言失败抛异常并退码 1。

Usage:
    python snmp_mock_test.py [host] [port] [community]
    # 默认: 127.0.0.1 1161 public

配合 mock_config.example.toml 启动的 agent 使用:
    python snmp_mock.py --config mock_config.example.toml
    python snmp_mock_test.py 127.0.0.1 1161 public
"""

# ============================================================================
# 导入模块详解
# ============================================================================
import asyncio             # pysnmp 7.x hlapi 是 asyncio 风格
import sys                 # 退出码 / UTF-8 控制台
from pysnmp.hlapi.v3arch.asyncio import (
    SnmpEngine, CommunityData, UdpTransportTarget, ContextData,
    ObjectIdentity, ObjectType, Null, Integer32,
    get_cmd, next_cmd, bulk_cmd, set_cmd,
)

sys.stdout.reconfigure(encoding="utf-8")

# 与 mock_config.example.toml 中手动定义的 [[objects]] 对应的验证目标
SCALAR_OID = "1.3.6.1.4.1.9999.1.0"     # deviceStatus 标量实例（Integer32, 值 5）
TABLE_OID = "1.3.6.1.4.1.9999.2"        # ifInOctets 表列（3 行: .1/.2/.3）
RANDOM_OID = "1.3.6.1.4.1.9999.3.0"     # cpuLoad（Gauge32, dynamic=random）


async def run_tests(host: str, port: int, community: str) -> None:
    """依次执行四类请求并断言，失败直接抛 AssertionError。"""
    with SnmpEngine() as cli:
        tgt = await UdpTransportTarget.create((host, port), timeout=2, retries=1)
        cm = CommunityData(community)
        ctx = ContextData()

        # ---- 1. GET: 精确读标量，值应为配置的 5 ----
        ei, es, eidx, vbs = await get_cmd(
            cli, cm, tgt, ctx, ObjectType(ObjectIdentity(SCALAR_OID), Null()))
        print(f"GET    {vbs[0].prettyPrint()}  error={es}")
        assert es == 0, f"GET 失败: {es}"
        assert int(vbs[0][1]) == 5, f"deviceStatus 期望 5，实际 {vbs[0][1].prettyPrint()}"

        # ---- 2. GETNEXT: 从表列定义 OID 走一步，应落在第 1 行实例 .1 ----
        ei, es, eidx, vbs = await next_cmd(
            cli, cm, tgt, ctx, ObjectType(ObjectIdentity(TABLE_OID), Null()))
        print(f"GETNEXT {vbs[0][0].prettyPrint()}  error={es}")
        assert es == 0, f"GETNEXT 失败: {es}"
        got_oid = str(vbs[0][0])
        assert got_oid == TABLE_OID + ".1", \
            f"GETNEXT 期望 {TABLE_OID}.1，实际 {got_oid}"

        # ---- 3. GETBULK: 从表列定义取 6 个（non_repeaters=0, max_repetitions=6），
        #      3 行实例 + 后续节点，至少应覆盖 .1/.2/.3 三行 ----
        ei, es, eidx, vbs = await bulk_cmd(
            cli, cm, tgt, ctx, 0, 6, ObjectType(ObjectIdentity(TABLE_OID), Null()))
        print(f"GETBULK {[str(v[0]) for v in vbs]}  error={es}")
        assert es == 0, f"GETBULK 失败: {es}"
        rows = [str(v[0]) for v in vbs]
        for suffix in (".1", ".2", ".3"):
            assert TABLE_OID + suffix in rows, \
                f"GETBULK 缺少表行 {TABLE_OID}{suffix}"

        # ---- 4. SET: 写回标量，再 GET 确认值已变 ----
        ei, es, eidx, vbs = await set_cmd(
            cli, cm, tgt, ctx, ObjectType(ObjectIdentity(SCALAR_OID), Integer32(42)))
        print(f"SET    {vbs[0].prettyPrint()}  error={es}")
        assert es == 0, f"SET 失败: {es}"
        ei, es, eidx, vbs = await get_cmd(
            cli, cm, tgt, ctx, ObjectType(ObjectIdentity(SCALAR_OID), Null()))
        assert int(vbs[0][1]) == 42, \
            f"SET 写回失败: 期望 42，实际 {vbs[0][1].prettyPrint()}"
        print("SET 写回验证 OK")

        # ---- 5. 附加: dynamic=random 的对象，读两次值应大概率不同 ----
        vals = set()
        for _ in range(3):
            ei, es, eidx, vbs = await get_cmd(
                cli, cm, tgt, ctx, ObjectType(ObjectIdentity(RANDOM_OID), Null()))
            vals.add(int(vbs[0][1]))
        print(f"DYNAMIC {RANDOM_OID} 三次读取: {sorted(vals)}")
        assert len(vals) > 1, "dynamic=random 三次读取值完全相同，动态策略疑似失效"

    print("\nALL PASS")


def main():
    host = sys.argv[1] if len(sys.argv) > 1 else "127.0.0.1"
    port = int(sys.argv[2]) if len(sys.argv) > 2 else 1161
    community = sys.argv[3] if len(sys.argv) > 3 else "public"
    asyncio.run(run_tests(host, port, community))


if __name__ == "__main__":
    main()
