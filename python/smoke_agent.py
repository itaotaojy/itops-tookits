"""pysnmp 7.1.32 agent 侧 API 冒烟验证（跑通即删）。"""
import asyncio
import threading
import time

from pysnmp import debug as snmpdebug
snmpdebug.set_logger(snmpdebug.Debug('acl', 'msgproc', 'secmod'))

from pysnmp.entity import config, engine
from pysnmp.entity.rfc3413 import cmdrsp
from pysnmp.entity.rfc3413.context import SnmpContext
from pysnmp.carrier.asyncio.dgram import udp
from pysnmp.proto.rfc1902 import Integer32

snmpEngine = engine.SnmpEngine()
mibBuilder = snmpEngine.get_mib_builder()
MibScalar, MibTableColumn, MibScalarInstance = mibBuilder.importSymbols(
    'SNMPv2-SMI', 'MibScalar', 'MibTableColumn', 'MibScalarInstance')

OID = tuple(int(p) for p in '1.3.6.1.4.1.9999.1'.split('.'))
mockScalar = MibScalar(OID, Integer32()).setMaxAccess('read-write')
mibBuilder.exportSymbols(
    '__SMOKE_MIB',
    mockScalar,
    MibScalarInstance(mockScalar.name, (0,), Integer32(42)),
)

config.addSocketTransport(
    snmpEngine, udp.domainName + (1,),
    udp.UdpTransport().openServerMode(('127.0.0.1', 11611)))
config.add_v1_system(snmpEngine, 'mock-area', 'smokepublic')
# VACM：securityModel=2 即 v2c，读/写视图放开到整个 OID 树（mock 场景不做细粒度 ACL）
config.add_vacm_user(snmpEngine, 2, 'mock-area', 'noAuthNoPriv',
                     readSubTree=(1, 3, 6), writeSubTree=(1, 3, 6))

snmpContext = SnmpContext(snmpEngine)
for resp in (cmdrsp.GetCommandResponder, cmdrsp.NextCommandResponder,
             cmdrsp.BulkCommandResponder, cmdrsp.SetCommandResponder):
    resp(snmpEngine, snmpContext)

snmpEngine.transport_dispatcher.job_started(1)
t = threading.Thread(target=snmpEngine.transport_dispatcher.run_dispatcher, daemon=True)
t.start()
time.sleep(0.5)

# ---- 客户端验证（7.x 为 asyncio 风格，GET 用 Null 占位）----
from pysnmp.hlapi.v3arch.asyncio import (
    SnmpEngine as CliEngine, CommunityData, UdpTransportTarget, ContextData,
    ObjectIdentity, ObjectType, Integer32 as CliInteger, Null,
    get_cmd, next_cmd, set_cmd,
)


async def client_check():
    cli = CliEngine()
    tgt = await UdpTransportTarget.create(('127.0.0.1', 11611), timeout=2, retries=0)
    cm = CommunityData('smokepublic')
    ctx = ContextData()

    ei, es, eidx, vbs = await get_cmd(
        cli, cm, tgt, ctx, ObjectType(ObjectIdentity('1.3.6.1.4.1.9999.1.0'), Null()))
    print('GET   :', int(es), vbs[0].prettyPrint())
    assert int(vbs[0][1]) == 42, vbs

    ei, es, eidx, vbs = await set_cmd(
        cli, cm, tgt, ctx, ObjectType(ObjectIdentity('1.3.6.1.4.1.9999.1.0'), CliInteger(100)))
    print('SET   :', int(es), vbs[0].prettyPrint())
    assert int(es) == 0, f'SET 失败: {es}'

    ei, es, eidx, vbs = await get_cmd(
        cli, cm, tgt, ctx, ObjectType(ObjectIdentity('1.3.6.1.4.1.9999.1.0'), Null()))
    assert int(vbs[0][1]) == 100, 'SET 写回失败'
    print('SET 写回 OK')

    ei, es, eidx, vbs = await next_cmd(
        cli, cm, tgt, ctx, ObjectType(ObjectIdentity('1.3.6.1.4.1.9999.1.0'), Null()))
    print('GETNEXT:', int(es), vbs[0][0].prettyPrint())


asyncio.run(client_check())
print('SMOKE PASS')
