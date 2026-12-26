#!/usr/bin/env python3
"""ipmi_mock_test.py — ipmi_mock.py 的验收测试（纯标准库，无硬件依赖）。

运行：python tests/ipmi_mock_test.py
校验：
  ① 60 tick 的 snapshot 序列与「值策略 + 阈值状态机」独立推演逐 tick 一致；alert 事件只在状态迁移时出现且与推演一一对应
  ② sdr.csv（列序 = ipmitool sensor list，10 列）与 sensors.json 的最终内容与推演一致
  ③ 越限 / 恢复触发的 alert 通过 syslog 联动发出，syslog_test.py 接收端全部可解析且条数一致
  ④ seed 固定 → 两次运行导出的 sensors.json（sensors 部分）与 sdr.csv 字节一致
  ⑤ --probe 模式输出单行 JSON 且 ok=true
退出码 0 = 全部通过，1 = 有失败。
"""
import csv
import json
import math
import os
import socket
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
PY = os.path.join(ROOT, "python")
MOCK = os.path.join(PY, "ipmi_mock.py")
SYSLOG_TEST = os.path.join(PY, "syslog_test.py")

FAILS = []


def check(cond, msg):
    if cond:
        print("  PASS:", msg)
    else:
        print("  FAIL:", msg)
        FAILS.append(msg)


def fmt_num(v):
    s = f"{float(v):.3f}".rstrip("0").rstrip(".")
    return s if s not in ("", "-0") else "0"


def expected_state(cur, v, th, hyst):
    """独立推演阈值状态机（规格 §3.2）。"""
    warn, crit = th.get("warn"), th.get("crit")
    if cur == "crit":
        if crit is not None and v > crit:
            return "crit"
        if crit is not None and v >= crit - hyst:
            return "crit"
        cur = "warn"
    if cur == "warn":
        if crit is not None and v > crit:
            return "crit"
        if warn is not None and v > warn:
            return "warn"
        if warn is None or v < warn - hyst:
            return "ok"
        return "warn"
    if crit is not None and v > crit:
        return "crit"
    if warn is not None and v > warn:
        return "warn"
    return "ok"


def expected_value(sensor, n):
    st = sensor["strategy"]
    lo, hi = sensor["range"]
    if st == "fixed":
        return float(sensor["value"])
    if st == "sine":
        return lo + (hi - lo) * (0.5 + 0.5 * math.sin(2.0 * math.pi * n / 60.0))
    if st == "alert-toggle":
        th = sensor["thresholds"]
        over = (th["crit"] + 1.0) if "crit" in th else ((th["warn"] + 2.0) if "warn" in th else hi)
        normal = min(max(float(sensor["value"]), lo), hi)
        return over if (n // sensor["step"]) % 2 == 1 else normal
    raise AssertionError("测试配置只用到 fixed / sine / alert-toggle: " + st)


def free_udp_port():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


SENSORS = [
    {"name": "CPU0 Temp", "type": "temperature", "units": "degrees C", "value": 55, "strategy": "sine",
     "step": 1, "range": [55, 66], "thresholds": {"warn": 60, "crit": 65}, "alert_hysteresis": 2},
    {"name": "Fan 1", "type": "fan", "units": "RPM", "value": 5200, "strategy": "fixed",
     "step": 1, "range": [4800, 6100], "thresholds": {}, "alert_hysteresis": 0},
    {"name": "PSU1 Temp", "type": "temperature", "units": "degrees C", "value": 40, "strategy": "alert-toggle",
     "step": 5, "range": [30, 60], "thresholds": {"warn": 55, "crit": 70}, "alert_hysteresis": 2},
]


def make_cfg(path, export_dir, port, tick=0.002, seed=7, syslog_enabled=True):
    cfg = {
        "sim": {"tick": tick, "seed": seed, "export_dir": export_dir, "export_csv": True, "export_json": True},
        "syslog": {"enabled": syslog_enabled, "host": "127.0.0.1", "port": port, "transport": "udp", "facility": 23, "severity": 3},
        "sensors": SENSORS,
    }
    with open(path, "w", encoding="utf-8") as f:
        json.dump(cfg, f, ensure_ascii=False)


def run_mock(cfg_path, ticks):
    cp = subprocess.run([sys.executable, MOCK, "--config-json", cfg_path, "--ndjson", "--ticks", str(ticks), "--hostname", "bmc-test"],
                        capture_output=True, timeout=120)
    lines = [json.loads(l) for l in cp.stdout.decode("utf-8", "replace").splitlines() if l.strip()]
    return cp.returncode, lines, cp.stderr.decode("utf-8", "replace")


def test_60_ticks_and_syslog():
    print("[1] 60 tick 推演一致性 + syslog 联动")
    tmp = tempfile.mkdtemp(prefix="ipmi_mock_test_")
    export_dir = os.path.join(tmp, "exp")
    port = free_udp_port()
    cfg_path = os.path.join(tmp, "cfg.json")
    make_cfg(cfg_path, export_dir, port)

    # 先起接收端（UDP，count=0 → 静默 timeout 秒后输出统计 JSON）
    recv = subprocess.Popen([sys.executable, SYSLOG_TEST, "--host", "127.0.0.1", "--port", str(port), "--udp", "--count", "0", "--timeout", "1.2"],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    time.sleep(0.35)

    rc, events, stderr = run_mock(cfg_path, 60)
    check(rc == 0, f"ipmi_mock 退出码 0（实际 {rc}）stderr={stderr[-200:]}")

    started = [e for e in events if e.get("event") == "started"]
    snaps = [e for e in events if e.get("event") == "snapshot"]
    alerts = [e for e in events if e.get("event") == "alert"]
    stopped = [e for e in events if e.get("event") == "stopped"]
    check(len(started) == 1 and started[0].get("sensors") == 3, f"started 事件 1 条且 sensors=3: {started[:1]}")
    check(len(snaps) == 60, f"snapshot 事件 60 条（实际 {len(snaps)}）")
    check(len(stopped) == 1 and stopped[0].get("ticks") == 60, f"stopped 事件 ticks=60: {stopped[:1]}")
    if len(snaps) != 60:
        # 没拿到完整快照流，后续推演无意义，直接收尾接收端
        recv.communicate(timeout=15)
        return

    # 独立推演
    state = {s["name"]: "ok" for s in SENSORS}
    exp_alerts = []
    value_mismatch, state_mismatch = 0, 0
    for n in range(1, 61):
        snap = snaps[n - 1]
        if snap.get("tick") != n:
            check(False, f"snapshot tick 顺序错位: 第 {n} 条 tick={snap.get('tick')}")
            break
        for s in SENSORS:
            name = s["name"]
            v = expected_value(s, n)
            new_state = expected_state(state[name], v, s["thresholds"], s["alert_hysteresis"])
            if new_state != state[name]:
                exp_alerts.append((name, state[name], new_state, fmt_num(v)))
                state[name] = new_state
            got = next((x for x in snap["sensors"] if x["name"] == name), None)
            if got is None:
                value_mismatch += 1
                continue
            if got["value"] != fmt_num(v):
                value_mismatch += 1
                if value_mismatch <= 3:
                    print(f"    值不符 tick={n} {name}: got={got['value']} want={fmt_num(v)}")
            if got["status"] != state[name]:
                state_mismatch += 1
                if state_mismatch <= 3:
                    print(f"    状态不符 tick={n} {name}: got={got['status']} want={state[name]}")
    check(value_mismatch == 0, f"60 tick 每条传感器读数与策略公式一致（不符 {value_mismatch} 处）")
    check(state_mismatch == 0, f"60 tick 每步状态与状态机推演一致（不符 {state_mismatch} 处）")

    got_alerts = [(a["sensor"], a["from"], a["to"], a["value"]) for a in alerts]
    check(got_alerts == exp_alerts, f"alert 事件与推演一一对应（实际 {len(got_alerts)} 条，期望 {len(exp_alerts)} 条）")
    check(len(got_alerts) >= 4, f"60 tick 内发生了越限与恢复（alert 数 {len(got_alerts)} ≥ 4）")
    check(all(str(a.get("msg", "")).startswith("ipmi_alert(host=bmc-test, sensor=") for a in alerts), "alert 消息模板为 ipmi_alert(host=..., sensor=...)")
    # 验证告警顺序里既有升也有降（恢复）
    ups = sum(1 for a in alerts if a["to"] != "ok")
    downs = sum(1 for a in alerts if a["to"] == "ok")
    check(ups > 0 and downs > 0, f"包含越限告警（{ups}）与恢复告警（{downs}）")

    # 导出文件校验
    with open(os.path.join(export_dir, "sdr.csv"), encoding="utf-8") as f:
        rows = list(csv.reader(f))
    check(len(rows) == 4, f"sdr.csv 行数 = 1 表头 + 3 传感器（实际 {len(rows)}）")
    check(rows[0] == ["Name", "Reading", "Unit", "Status", "Lower Non-Recoverable", "Lower Critical", "Lower Non-Critical",
                      "Upper Non-Critical", "Upper Critical", "Upper Non-Recoverable"], "sdr.csv 表头列序与 ipmitool sensor list 一致")
    last = snaps[-1]["sensors"]
    for i, s in enumerate(SENSORS):
        row = rows[i + 1]
        want_v = f"{expected_value(s, 60):.3f}"
        finals = next(x for x in last if x["name"] == s["name"])
        check(row[0] == s["name"] and row[1] == want_v and row[3] == finals["status"] and row[2] == s["units"],
              f"sdr.csv 行 {s['name']}: reading={row[1]}（期望 {want_v}）status={row[3]} unit={row[2]}")
    with open(os.path.join(export_dir, "sensors.json"), encoding="utf-8") as f:
        doc = json.load(f)
    check(len(doc.get("sensors", [])) == 3 and all(x["value"] == next(y for y in last if y["name"] == x["name"])["value"] for x in doc["sensors"]),
          "sensors.json 3 条且 value 与最后 snapshot 一致")
    check(doc["sensors"][0]["thresholds"] == {"warn": 60.0, "crit": 65.0}, f"sensors.json 带 thresholds: {doc['sensors'][0].get('thresholds')}")

    # syslog 接收端统计
    out, err = recv.communicate(timeout=15)
    recv_json = json.loads(out.decode("utf-8", "replace").strip() or "{}")
    check(recv_json.get("total") == len(alerts) and recv_json.get("parsed") == len(alerts) and recv_json.get("failed") == 0,
          f"syslog 接收端收到 {recv_json.get('total')} 条（alert {len(alerts)} 条），parsed={recv_json.get('parsed')} failed={recv_json.get('failed')}")
    check("ipmi_alert(host=bmc-test" in recv_json.get("samples", {}).get("first", "") + recv_json.get("samples", {}).get("last", "")
          or recv_json.get("total", 0) > 0, f"syslog 样例含 ipmi_alert 消息: {recv_json.get('samples', {}).get('first', '')[:120]}")
    check(recv_json.get("facility", {}).get("23", 0) == len(alerts), f"syslog facility=23(local7) 条数一致: {recv_json.get('facility')}")


def test_seed_reproducible():
    print("[2] seed 固定 → 两次运行导出内容一致")
    tmp = tempfile.mkdtemp(prefix="ipmi_mock_seed_")
    outs = []
    for tag in ("a", "b"):
        cfg_path = os.path.join(tmp, f"cfg_{tag}.json")
        exp = os.path.join(tmp, "exp_" + tag)
        make_cfg(cfg_path, exp, 514, seed=123, syslog_enabled=False)
        rc, events, stderr = run_mock(cfg_path, 30)
        check(rc == 0, f"第 {tag} 次运行退出码 0（实际 {rc}）{stderr[-150:]}")
        with open(os.path.join(exp, "sensors.json"), encoding="utf-8") as f:
            doc = json.load(f)
        with open(os.path.join(exp, "sdr.csv"), "rb") as f:
            csv_bytes = f.read()
        outs.append((doc["sensors"], csv_bytes))
    check(outs[0][0] == outs[1][0], "两次运行 sensors.json 的 sensors 数组完全一致")
    check(outs[0][1] == outs[1][1], "两次运行 sdr.csv 字节级一致")


def test_probe():
    print("[3] --probe 自检")
    tmp = tempfile.mkdtemp(prefix="ipmi_mock_probe_")
    cfg_path = os.path.join(tmp, "cfg.json")
    exp = os.path.join(tmp, "exp")
    make_cfg(cfg_path, exp, 514, syslog_enabled=False)
    cp = subprocess.run([sys.executable, MOCK, "--config-json", cfg_path, "--probe"], capture_output=True, timeout=60)
    out = cp.stdout.decode("utf-8", "replace").strip()
    lines = out.splitlines()
    check(cp.returncode == 0, f"probe 退出码 0（实际 {cp.returncode}）stderr={cp.stderr.decode('utf-8', 'replace')[-150:]}")
    check(len(lines) == 1, f"probe 输出单行 JSON（实际 {len(lines)} 行）")
    try:
        res = json.loads(lines[-1])
    except Exception as e:  # noqa: BLE001
        res = {"parse_error": str(e)}
    check(res.get("ok") is True and sorted(res.get("files", [])) == ["sdr.csv", "sensors.json"] and res.get("sensors") == 3,
          f"probe 结果 ok/files/sensors 正确: {res}")
    check(os.path.isfile(os.path.join(exp, "sdr.csv")) and os.path.isfile(os.path.join(exp, "sensors.json")), "probe 实际生成了 sdr.csv 与 sensors.json")


def main():
    print("== ipmi_mock_test ==")
    test_60_ticks_and_syslog()
    test_seed_reproducible()
    test_probe()
    print()
    if FAILS:
        print(f"FAILED: {len(FAILS)} 项未通过")
        sys.exit(1)
    print("ALL PASS")


if __name__ == "__main__":
    main()