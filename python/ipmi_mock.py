#!/usr/bin/env python3
"""ipmi_mock.py — IPMI 传感器 / SEL 模拟器（传感器状态机 + 导出 + syslog 告警联动，纯标准库）。

v1 范围：不做 RMCP+/IPMI-over-LAN 协议仿真；输出通道为：
    1) export_dir/sdr.csv（列序与 `ipmitool sensor list` 一致）+ export_dir/sensors.json（结构化快照）
    2) 状态迁移时向 syslog（UDP/TCP）发送 ipmi_alert(...) 告警消息（[syslog] enabled 时）
    3) NDJSON 快照流（stdout，宿主消费）

用法：
    python ipmi_mock.py --config ipmi_mock_config.example.toml --ndjson [--root <项目根>]
    python ipmi_mock.py --config-json cfg.json --ndjson
    python ipmi_mock.py --config ... --probe          # 跑 1 个 tick 校验导出文件，stdout 单行 JSON
    （CLI 覆盖：--tick --duration <秒> --seed --export-dir --hostname --no-syslog --syslog-host --syslog-port）

值策略（每 tick，n 从 1 开始）：
    fixed         不变
    increment     value += step；> range[1] 回卷到 range[0]
    random        range 内均匀随机
    sine          range[0] + (range[1]-range[0]) * (0.5 + 0.5*sin(2π*n/60))
    alert-toggle  每 step 个 tick 在「配置的正常值」与「越限值（crit+1，否则 warn+2）」之间跳变

阈值状态机：ok →(>warn) warn →(>crit) crit；恢复需回落到 (warn - hysteresis) 以下；仅状态迁移时发 alert 事件。

NDJSON 事件：
    {"event":"started","sensors":2,"tick":1.0,"export_dir":"exports/ipmi-mock"}
    {"event":"snapshot","t":"2026-12-22T10:00:00Z","tick":1,"sensors":[{"name":"CPU0 Temp","value":"45","status":"ok","units":"degrees C"}]}
    {"event":"alert","sensor":"CPU0 Temp","from":"ok","to":"crit","value":"66.1","status":"Upper Critical going high","msg":"ipmi_alert(...)"}
    {"event":"error","error":"..."}
    {"event":"stopped","reason":"normal","ticks":60}
"""
import argparse
import csv
import io
import json
import math
import os
import random
import socket
import sys
import tempfile
import time

try:
    import tomllib
except ImportError:  # pragma: no cover
    tomllib = None

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
sys.stderr.reconfigure(encoding="utf-8", errors="replace")

DEFAULTS = {
    "sim": {"tick": 1.0, "seed": 42, "export_dir": "exports/ipmi-mock", "export_csv": True, "export_json": True},
    "syslog": {"enabled": True, "host": "127.0.0.1", "port": 514, "transport": "udp", "facility": 23, "severity": 3},
    "sensors": [
        {"name": "CPU0 Temp", "type": "temperature", "units": "degrees C", "value": 45,
         "strategy": "sine", "step": 1, "range": [38, 62], "thresholds": {"warn": 60, "crit": 65}, "alert_hysteresis": 2},
        {"name": "Fan 1", "type": "fan", "units": "RPM", "value": 5200,
         "strategy": "sine", "step": 1, "range": [4800, 6100], "thresholds": {}, "alert_hysteresis": 0},
    ],
}

STRATEGIES = ("fixed", "increment", "random", "sine", "alert-toggle")
CSV_HEADER = ["Name", "Reading", "Unit", "Status", "Lower Non-Recoverable", "Lower Critical", "Lower Non-Critical",
              "Upper Non-Critical", "Upper Critical", "Upper Non-Recoverable"]

STATUS_DESC = {
    ("ok", "warn"): "Upper Non-Critical going high",
    ("warn", "crit"): "Upper Critical going high",
    ("ok", "crit"): "Upper Critical going high",
    ("warn", "ok"): "Upper Non-Critical going low",
    ("crit", "warn"): "Upper Critical going low",
    ("crit", "ok"): "Upper Critical going low",
}


def emit(obj):
    try:
        sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
        sys.stdout.flush()
    except OSError:
        raise SystemExit(0)


def deep_merge(base, override):
    if not isinstance(base, dict) or not isinstance(override, dict):
        return override
    out = dict(base)
    for k, v in override.items():
        if k in out and isinstance(out[k], dict) and isinstance(v, dict):
            out[k] = deep_merge(out[k], v)
        else:
            out[k] = v
    return out


def load_config(args):
    cfg = json.loads(json.dumps(DEFAULTS))
    if args.config_json:
        with open(args.config_json, "r", encoding="utf-8") as f:
            cfg = deep_merge(cfg, json.load(f))
    elif args.config:
        if tomllib is None:
            raise SystemExit("Python 3.11+ 才支持 TOML（tomllib）")
        with open(args.config, "rb") as f:
            cfg = deep_merge(cfg, tomllib.load(f))
    sim, sysl = cfg["sim"], cfg["syslog"]
    if args.tick is not None:
        sim["tick"] = args.tick
    if args.seed is not None:
        sim["seed"] = args.seed
    if args.export_dir:
        sim["export_dir"] = args.export_dir
    if args.no_syslog:
        sysl["enabled"] = False
    if args.syslog_host:
        sysl["host"] = args.syslog_host
    if args.syslog_port is not None:
        sysl["port"] = args.syslog_port
    # 归一化
    sim["tick"] = max(0.01, float(sim.get("tick", 1.0)))
    sim["export_csv"] = bool(sim.get("export_csv", True))
    sim["export_json"] = bool(sim.get("export_json", True))
    sysl["port"] = int(sysl.get("port", 514))
    sysl["facility"] = int(sysl.get("facility", 23))
    sysl["severity"] = int(sysl.get("severity", 3))
    sysl["transport"] = "tcp" if sysl.get("transport") == "tcp" else "udp"
    sysl["enabled"] = bool(sysl.get("enabled", True))
    for i, s in enumerate(cfg.get("sensors", [])):
        st = s.get("strategy", "fixed")
        if st not in STRATEGIES:
            raise SystemExit(f"sensors[{i}] strategy 非法: {st!r}（可选 {'/'.join(STRATEGIES)}）")
        s["strategy"] = st
        s["value"] = float(s.get("value", 0))
        s["step"] = max(1, int(s.get("step", 1)))
        rng = s.get("range")
        if not rng or len(rng) != 2 or float(rng[0]) >= float(rng[1]):
            s["range"] = [0.0, max(100.0, s["value"] * 2)]
        else:
            s["range"] = [float(rng[0]), float(rng[1])]
        th = s.get("thresholds") or {}
        s["thresholds"] = {k: float(v) for k, v in th.items() if k in ("warn", "crit") and v is not None}
        s["alert_hysteresis"] = max(0.0, float(s.get("alert_hysteresis", 0) or 0))
        s.setdefault("units", "")
        s.setdefault("type", "")
        s.setdefault("name", f"sensor-{i}")
    return cfg


def fmt_num(v):
    """数值 → 简洁字符串（45.0→'45'，47.5→'47.5'，66.1234→'66.123'）。"""
    s = f"{float(v):.3f}".rstrip("0").rstrip(".")
    return s if s not in ("", "-0") else "0"


def next_value(sensor, tick_no, rng, normal):
    """按策略计算第 tick_no 个 tick 的读数。normal 为 alert-toggle 的正常值（配置初值）。"""
    st = sensor["strategy"]
    lo, hi = sensor["range"]
    if st == "fixed":
        return sensor["value"]
    if st == "increment":
        v = sensor["value"] + sensor["step"]
        if v > hi:
            v = lo
        return v
    if st == "random":
        return rng.uniform(lo, hi)
    if st == "sine":
        return lo + (hi - lo) * (0.5 + 0.5 * math.sin(2.0 * math.pi * tick_no / 60.0))
    if st == "alert-toggle":
        normal_v = min(max(normal, lo), hi)
        th = sensor["thresholds"]
        if "crit" in th:
            over = th["crit"] + 1.0
        elif "warn" in th:
            over = th["warn"] + 2.0
        else:
            over = hi
        return over if (tick_no // sensor["step"]) % 2 == 1 else normal_v
    return sensor["value"]


def next_state(state, value, thresholds, hyst):
    """阈值状态机（带恢复迟滞）。"""
    warn = thresholds.get("warn")
    crit = thresholds.get("crit")
    if state == "crit":
        if crit is not None and value > crit:
            return "crit"
        if crit is not None and value >= crit - hyst:
            return "crit"  # 处于 crit 回差带，保持
        # 已跌出 crit 回差带 → 按 warn 规则判断
        if warn is not None:
            if value > warn:
                return "warn"
            if value >= warn - hyst:
                return "warn" if state == "crit" else state
            return "ok"
        return "ok"
    if state == "warn":
        if crit is not None and value > crit:
            return "crit"
        if warn is not None and value > warn:
            return "warn"
        if warn is not None and value < warn - hyst:
            return "ok"
        return "warn"
    # ok（或未知）
    if crit is not None and value > crit:
        return "crit"
    if warn is not None and value > warn:
        return "warn"
    return "ok"


def ipmi_alert(hostname, sensor_name, reading, status):
    """告警消息模板（模块级函数，两个 mock 脚本各自内联实现，不跨文件 import）。"""
    return f'ipmi_alert(host={hostname}, sensor="{sensor_name}", reading="{reading}", status="{status}")'


def send_syslog(sysl, hostname, content):
    """状态迁移时的 syslog 直发（UDP/TCP），失败返回错误字符串。"""
    pri = int(sysl["facility"]) * 8 + int(sysl["severity"])
    ts = time.strftime("%b %d %H:%M:%S")
    line = f"<{pri}>{ts} {hostname} ipmitool: {content}"
    data = line.encode("utf-8")
    try:
        if sysl["transport"] == "tcp":
            with socket.create_connection((sysl["host"], int(sysl["port"])), timeout=3) as s:
                s.sendall(data + b"\n")
        else:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
                s.sendto(data, (sysl["host"], int(sysl["port"])))
        return None
    except OSError as e:
        return str(e)


def export_dir_path(cfg, root):
    d = cfg["sim"]["export_dir"]
    if not os.path.isabs(d):
        d = os.path.join(root, d)
    return d


def write_exports(cfg, out_dir, states, t_iso):
    """写 sdr.csv 与 sensors.json（整体覆盖）。返回 (files, error 列表)。"""
    files, errors = [], []
    sim = cfg["sim"]
    try:
        os.makedirs(out_dir, exist_ok=True)
    except OSError as e:
        return files, [f"创建导出目录失败: {e}"]
    if sim["export_csv"]:
        path = os.path.join(out_dir, "sdr.csv")
        try:
            buf = io.StringIO()
            w = csv.writer(buf, lineterminator="\n")
            w.writerow(CSV_HEADER)
            for st in states:
                th = st["thresholds"]
                w.writerow([st["name"], f"{st['value']:.3f}", st["units"], st["status"], "na", "na", "na",
                            f"{th['warn']:.3f}" if "warn" in th else "na",
                            f"{th['crit']:.3f}" if "crit" in th else "na", "na"])
            with open(path, "w", encoding="utf-8", newline="") as f:
                f.write(buf.getvalue())
            files.append("sdr.csv")
        except OSError as e:
            errors.append(f"写 sdr.csv 失败: {e}")
    if sim["export_json"]:
        path = os.path.join(out_dir, "sensors.json")
        try:
            doc = {"t": t_iso, "sensors": [
                {"name": st["name"], "type": st["type"], "value": fmt_num(st["value"]), "units": st["units"],
                 "status": st["status"], "thresholds": st["thresholds"]} for st in states]}
            with open(path, "w", encoding="utf-8") as f:
                json.dump(doc, f, ensure_ascii=False, indent=2)
            files.append("sensors.json")
        except OSError as e:
            errors.append(f"写 sensors.json 失败: {e}")
    return files, errors


def run(cfg, args, probe=False):
    sim, sysl = cfg["sim"], cfg["syslog"]
    root = args.root or os.getcwd()
    out_dir = export_dir_path(cfg, root) if not probe or not args.export_dir else args.export_dir
    rng = random.Random(sim["seed"]) if sim.get("seed") is not None and sim["seed"] >= 0 else random.Random()
    hostname = args.hostname or socket.gethostname()
    tick_s = sim["tick"]

    states = []
    for s in cfg["sensors"]:
        states.append({
            "name": s["name"], "type": s["type"], "units": s["units"], "value": s["value"], "strategy": s["strategy"],
            "thresholds": s["thresholds"], "state": "ok", "sensor": s,
            "normal": s["value"],  # alert-toggle 的正常值
        })
        # 初始状态按初值过一遍状态机（不发告警）
        states[-1]["state"] = next_state("ok", s["value"], s["thresholds"], s["alert_hysteresis"])

    if not probe:
        emit({"event": "started", "sensors": len(states), "tick": tick_s, "export_dir": sim["export_dir"],
              "syslog": bool(sysl["enabled"]), "syslog_target": f"{sysl['host']}:{sysl['port']}/{sysl['transport']}"})

    tick_no = 0
    alerts = 0
    t0 = time.time()
    try:
        while True:
            tick_no += 1
            t_iso = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
            snap = []
            for st in states:
                s = st["sensor"]
                st["value"] = next_value(s, tick_no, rng, st["normal"])
                new_state = next_state(st["state"], st["value"], st["thresholds"], s["alert_hysteresis"])
                value_txt = fmt_num(st["value"])
                if new_state != st["state"]:
                    old = st["state"]
                    st["state"] = new_state
                    alerts += 1
                    desc = STATUS_DESC.get((old, new_state), f"{old} -> {new_state}")
                    msg = ipmi_alert(hostname, st["name"], value_txt, desc)
                    if not probe:  # probe 模式 stdout 只允许最终的单行 JSON
                        emit({"event": "alert", "sensor": st["name"], "from": old, "to": new_state, "value": value_txt,
                              "status": desc, "msg": msg})
                    if sysl["enabled"] and not probe:
                        err = send_syslog(sysl, hostname, msg)
                        if err:
                            emit({"event": "error", "error": f"syslog 发送失败: {err}"})
                snap.append({"name": st["name"], "value": value_txt, "status": st["state"], "units": st["units"]})

            files, errors = write_exports(
                {"sim": sim, "sensors": cfg["sensors"]},
                out_dir,
                [{"name": st["name"], "type": st["type"], "units": st["units"], "value": st["value"],
                  "status": st["state"], "thresholds": st["thresholds"]} for st in states],
                t_iso)
            if not probe:
                for e in errors:
                    emit({"event": "error", "error": e})
                emit({"event": "snapshot", "t": t_iso, "tick": tick_no, "sensors": snap})

            if probe:
                ok = len(errors) == 0 and len(files) > 0
                detail = {}
                try:
                    if "sensors.json" in files:
                        with open(os.path.join(out_dir, "sensors.json"), "r", encoding="utf-8") as f:
                            detail["sensors"] = len(json.load(f).get("sensors", []))
                    if "sdr.csv" in files:
                        with open(os.path.join(out_dir, "sdr.csv"), "r", encoding="utf-8") as f:
                            rows = list(csv.reader(f))
                        detail["csv_rows"] = max(0, len(rows) - 1)
                except (OSError, ValueError) as e:
                    ok = False
                    errors.append(f"导出文件校验失败: {e}")
                result = {"ok": ok, "files": files, "sensors": len(states), "alerts": alerts}
                result.update(detail)
                if errors:
                    result["errors"] = errors
                if not ok and not errors:
                    result["error"] = "未生成任何导出文件（export_csv / export_json 均为 false 或写入失败）"
                print(json.dumps(result, ensure_ascii=False))
                return 0 if ok else 1

            if args.duration and args.duration > 0 and (time.time() - t0) >= args.duration:
                break
            if args.ticks and args.ticks > 0 and tick_no >= args.ticks:
                break
            # 睡眠到下一 tick（扣除写文件耗时）
            nxt = t0 + tick_no * tick_s
            remain = nxt - time.time()
            if remain > 0:
                time.sleep(remain)
    except KeyboardInterrupt:
        pass
    emit({"event": "stopped", "reason": "normal", "ticks": tick_no, "alerts": alerts})
    return 0


def main():
    ap = argparse.ArgumentParser(description="IPMI 传感器 / SEL 模拟器（传感器状态机 + 导出 + syslog 联动）")
    ap.add_argument("--config", help="TOML 配置路径")
    ap.add_argument("--config-json", dest="config_json", help="JSON 配置路径（宿主生成）")
    ap.add_argument("--root", default="", help="项目根（export_dir 相对路径的基准；缺省 cwd）")
    ap.add_argument("--ndjson", action="store_true", help="NDJSON 输出（宿主托管模式）")
    ap.add_argument("--probe", action="store_true", help="跑 1 个 tick 校验导出文件后输出单行 JSON")
    ap.add_argument("--tick", type=float)
    ap.add_argument("--duration", type=float, default=0, help="持续秒数；0 = 一直运行直到宿主停止")
    ap.add_argument("--ticks", type=int, default=0, help="只跑 N 个 tick 后退出（0 = 不限；测试用，确定性）")
    ap.add_argument("--seed", type=int)
    ap.add_argument("--export-dir", dest="export_dir", default="")
    ap.add_argument("--hostname", default="", help="告警消息中的 host 字段（缺省本机名）")
    ap.add_argument("--no-syslog", dest="no_syslog", action="store_true")
    ap.add_argument("--syslog-host", dest="syslog_host", default="")
    ap.add_argument("--syslog-port", dest="syslog_port", type=int)
    args = ap.parse_args()
    cfg = load_config(args)
    sys.exit(run(cfg, args, probe=args.probe))


if __name__ == "__main__":
    main()