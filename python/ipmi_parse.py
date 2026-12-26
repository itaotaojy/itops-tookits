#!/usr/bin/env python3
"""ipmi_parse.py — ipmitool 数据解析器（纯标准库，调用外部 ipmitool）。

用法：
    python ipmi_parse.py parse --mode local
    python ipmi_parse.py parse --mode bmc --host 10.0.0.5 --user admin --password calvin
    python ipmi_parse.py parse --mode local --fake-output tests/ipmitool_samples   # 测试钩子：不执行 ipmitool，读预录样例
    python ipmi_parse.py probe --mode local|bmc [--host --user --password]          # 连通性，stdout 单行 JSON

工具链解析：--ipmitool PATH → 环境变量 IPMITOOL_PATH → PATH 里的 ipmitool。
bmc 模式使用 `-I lanplus`；密码通过环境变量 IPMI_PASSWORD + `-E` 传递（不出现在命令行）。

命令与 record_kind：
    sensor list → sensor   （ID / 读取值 / 单位 / 状态 + 6 个阈值列；兼容 `|` 分隔与空格≥2 分列两种输出）
    sel list    → sel      （序号 | 日期 | 时间 | 传感器名 | 事件描述 | 方向）
    sel info    → selinfo  （键 : 值 逐行成一条 summary record）
    fru print   → fru      （键 : 值 逐行；按 Chassis / Board / Product 前缀归入 entity）

NDJSON 事件：
    {"event":"command_start","kind":"sensor","cmd":"ipmitool sensor list"}
    {"event":"records","kind":"sensor","records":[{"name":"CPU0 Temp","value":"45","units":"degrees C","status":"ok","entity":"","raw":"..."}]}
    {"event":"command_error","kind":"sel","error":"..."}
    {"event":"done","records":N,"failed":K,"commands":4}
契约 C8：某条命令失败只发 command_error，不中断其余命令。
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
sys.stderr.reconfigure(encoding="utf-8", errors="replace")

IPMITOOL_DOWNLOAD = "https://github.com/ipmitool/ipmitool/releases"

COMMANDS = [
    ("sensor", ["sensor", "list"], "sensor_list.txt"),
    ("sel", ["sel", "list"], "sel_list.txt"),
    ("selinfo", ["sel", "info"], "sel_info.txt"),
    ("fru", ["fru", "print"], "fru_print.txt"),
]


def emit(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def resolve_ipmitool(arg_path):
    """--ipmitool → 环境变量 IPMITOOL_PATH → PATH。返回路径或 None。"""
    for cand in (arg_path, os.environ.get("IPMITOOL_PATH", "")):
        cand = (cand or "").strip().strip('"')
        if cand:
            if os.path.isfile(cand):
                return cand
            found = shutil.which(cand)
            if found:
                return found
    return shutil.which("ipmitool")


def format_reading(text):
    """把 '45.000' → '45'，'47.500' → '47.5'；非数字原样返回。"""
    try:
        v = float(text)
    except ValueError:
        return text.strip()
    s = f"{v:.3f}".rstrip("0").rstrip(".")
    return s if s not in ("", "-0") else "0"


# ---------- 各命令输出的解析规则 ----------

SENSOR_STATUS = {
    "ok", "ns", "cr", "nc", "crt", "ncr", "uc", "lc", "unc", "lnc", "lcr", "lnr", "unr",
    "nr", "ur", "ec", "state", "disabled", "na",
}


def parse_sensor_line(line):
    """解析一行 `ipmitool sensor list` 输出；非数据行返回 None。"""
    s = line.strip()
    if not s:
        return None
    if "|" in s:
        parts = [p.strip() for p in s.split("|")]
    else:
        parts = re.split(r"\s{2,}", s)
    if len(parts) < 4:
        return None
    name, reading, units, status = parts[0], parts[1], parts[2], parts[3]
    if not name:
        return None
    status_norm = status.lower()
    # 有些版本 status 列是数值（如 0x01），保留原样但统一用小写匹配
    if status_norm not in SENSOR_STATUS and not status_norm.startswith("0x"):
        # 4 列但第 4 列不像状态 → 可能是换行的续行或表头
        if not re.match(r"^[a-z]{1,4}$", status_norm):
            return None
    if reading.lower() in ("ns", "na", "disabled"):
        value = reading.lower()
        if status_norm == "":
            status_norm = "ns"
    else:
        value = format_reading(reading)
    return {
        "name": name,
        "value": value,
        "units": units,
        "status": status_norm,
        "entity": "",
        "raw": s,
    }


def parse_sel_line(line):
    """解析一行 `ipmitool sel list` 输出：序号 | 日期 | 时间 | 传感器 | 事件描述 | 方向。"""
    s = line.strip()
    if not s or "|" not in s:
        return None
    parts = [p.strip() for p in s.split("|")]
    if len(parts) < 5:
        return None
    seq, date, tm, sensor = parts[0], parts[1], parts[2], parts[3]
    event = parts[4]
    direction = parts[5] if len(parts) > 5 else ""
    if not sensor or not event:
        return None
    return {
        "name": sensor,
        "value": event,
        "units": "",
        "status": direction,
        "entity": f"{date} {tm}".strip(),
        "raw": s,
    }


def parse_selinfo_line(line):
    """解析一行 `ipmitool sel info` 输出：键 : 值。"""
    s = line.strip()
    if ":" not in s:
        return None
    key, val = s.split(":", 1)
    key, val = key.strip(), val.strip()
    if not key:
        return None
    return {"name": key, "value": val, "units": "", "status": "", "entity": "", "raw": s}


def fru_entity(key, current):
    k = key.lower()
    for prefix, ent in (("chassis", "Chassis"), ("board", "Board"), ("product", "Product")):
        if k.startswith(prefix):
            return ent
    if k.startswith("fru device"):
        return "Device"
    return current


def parse_fru_line(line, current_entity):
    """解析一行 `ipmitool fru print` 输出；返回 (record 或 None, 新的 current_entity)。"""
    s = line.strip()
    if ":" not in s:
        return None, current_entity
    key, val = s.split(":", 1)
    key, val = key.strip(), val.strip()
    if not key or not re.match(r"^[A-Za-z][A-Za-z0-9 /\-\.#]*$", key):
        return None, current_entity
    ent = fru_entity(key, current_entity)
    rec = {"name": key, "value": val, "units": "", "status": "", "entity": ent, "raw": s}
    return rec, ent


def parse_command_output(kind, text):
    """把命令输出文本解析为 records 列表。"""
    records = []
    if kind == "sensor":
        for line in text.splitlines():
            rec = parse_sensor_line(line)
            if rec:
                records.append(rec)
    elif kind == "sel":
        for line in text.splitlines():
            rec = parse_sel_line(line)
            if rec:
                records.append(rec)
    elif kind == "selinfo":
        for line in text.splitlines():
            rec = parse_selinfo_line(line)
            if rec:
                records.append(rec)
    elif kind == "fru":
        cur = ""
        for line in text.splitlines():
            rec, cur = parse_fru_line(line, cur)
            if rec:
                records.append(rec)
    return records


# ---------- 命令执行 ----------

def run_real(ipmitool, args, env, timeout):
    """执行 ipmitool 命令，返回 (text, error)。"""
    try:
        cp = subprocess.run([ipmitool] + args, capture_output=True, timeout=timeout, env=env)
    except subprocess.TimeoutExpired:
        return "", f"命令超时（{timeout}s）: ipmitool {' '.join(args)}"
    except OSError as e:
        return "", f"无法执行 ipmitool: {e}"
    stdout = cp.stdout.decode("utf-8", "replace") if isinstance(cp.stdout, (bytes, bytearray)) else (cp.stdout or "")
    stderr = cp.stderr.decode("utf-8", "replace") if isinstance(cp.stderr, (bytes, bytearray)) else (cp.stderr or "")
    if cp.returncode != 0:
        tail = (stderr.strip() or stdout.strip())[-200:]
        return stdout, f"exit={cp.returncode}: {tail}"
    return stdout, None


def cmd_display(args):
    """命令行展示文本（隐藏密码）。"""
    out = ["ipmitool"]
    i = 0
    while i < len(args):
        a = args[i]
        if a == "-P":
            out += ["-P", "***"]
            i += 2
            continue
        out.append(a)
        i += 1
    return " ".join(out)


def run_parse(args):
    fake_dir = args.fake_output
    ipmitool = None
    env = dict(os.environ)
    base_args = []
    timeout = args.timeout if args.timeout else (60 if args.mode == "bmc" else 30)

    if not fake_dir:
        ipmitool = resolve_ipmitool(args.ipmitool)
        if not ipmitool:
            emit({"event": "command_error", "kind": "ipmitool", "error": f"未找到 ipmitool，请安装并加入 PATH 或在设置里填写 ipmitool_path（下载：{IPMITOOL_DOWNLOAD}）"})
            emit({"event": "done", "records": 0, "failed": 1, "commands": 0})
            return 1
        if args.mode == "bmc":
            if not args.host:
                emit({"event": "command_error", "kind": "ipmitool", "error": "bmc 模式需要 --host"})
                emit({"event": "done", "records": 0, "failed": 1, "commands": 0})
                return 1
            base_args = ["-I", "lanplus", "-H", args.host]
            if args.user:
                base_args += ["-U", args.user]
            if args.password:
                env["IPMI_PASSWORD"] = args.password
                base_args += ["-E"]
        else:
            base_args = []

    total = 0
    failed = 0
    commands_ok = 0
    for kind, cmd_args, fake_name in COMMANDS:
        display_args = base_args + cmd_args
        emit({"event": "command_start", "kind": kind, "cmd": cmd_display(display_args)})
        text, err = "", None
        if fake_dir:
            path = os.path.join(fake_dir, fake_name)
            try:
                with open(path, "r", encoding="utf-8", errors="replace") as f:
                    text = f.read()
            except OSError as e:
                err = f"读取样例文件失败: {path}: {e}"
        else:
            text, err = run_real(ipmitool, display_args, env, timeout)
        if err:
            failed += 1
            emit({"event": "command_error", "kind": kind, "error": str(err)[:300]})
            continue
        recs = parse_command_output(kind, text)
        total += len(recs)
        commands_ok += 1
        emit({"event": "records", "kind": kind, "records": recs})

    emit({"event": "done", "records": total, "failed": failed, "commands": commands_ok})
    return 0


def run_probe(args):
    fake_dir = args.fake_output
    if fake_dir:
        missing = [name for _, _, name in COMMANDS if not os.path.isfile(os.path.join(fake_dir, name))]
        if missing:
            print(json.dumps({"ok": False, "mode": args.mode, "error": "样例目录缺少文件: " + ", ".join(missing)}, ensure_ascii=False))
            return 1
        print(json.dumps({"ok": True, "mode": args.mode, "ipmitool": "fake-output", "samples": [n for _, _, n in COMMANDS]}, ensure_ascii=False))
        return 0

    ipmitool = resolve_ipmitool(args.ipmitool)
    if not ipmitool:
        print(json.dumps({"ok": False, "mode": args.mode, "error": f"未找到 ipmitool：请安装并加入 PATH，或在设置中填写 ipmitool_path。下载：{IPMITOOL_DOWNLOAD}"}, ensure_ascii=False))
        return 1
    env = dict(os.environ)
    text, err = run_real(ipmitool, ["-V"], env, 10)
    version = (text or "").strip().splitlines()[0] if text and text.strip() else ""
    if err and not version:
        print(json.dumps({"ok": False, "mode": args.mode, "ipmitool": ipmitool, "error": f"ipmitool -V 执行失败: {err}"}, ensure_ascii=False))
        return 1
    if args.mode == "local":
        # 本机通道可用性：`mc info` 能连上说明驱动/KCS 正常
        mc_text, mc_err = run_real(ipmitool, ["mc", "info"], env, 15)
        ok = mc_err is None
        print(json.dumps({"ok": ok, "mode": "local", "ipmitool": ipmitool, "version": version,
                          "detail": "本机 BMC 通道可用" if ok else f"本机通道不可用: {mc_err}"}, ensure_ascii=False))
        return 0 if ok else 1
    # bmc 模式：连通性验证
    if not args.host:
        print(json.dumps({"ok": False, "mode": "bmc", "ipmitool": ipmitool, "version": version, "error": "bmc 模式需要 --host"}, ensure_ascii=False))
        return 1
    bmc_args = ["-I", "lanplus", "-H", args.host]
    if args.user:
        bmc_args += ["-U", args.user]
    if args.password:
        env["IPMI_PASSWORD"] = args.password
        bmc_args += ["-E"]
    mc_text, mc_err = run_real(ipmitool, bmc_args + ["mc", "info"], env, 20)
    ok = mc_err is None
    mc_summary = ""
    if ok:
        for line in mc_text.splitlines():
            if line.strip().lower().startswith("product name") or "firmware revision" in line.lower():
                mc_summary += line.strip() + "; "
        mc_summary = mc_summary.strip("; ")
    print(json.dumps({"ok": ok, "mode": "bmc", "ipmitool": ipmitool, "version": version, "host": args.host,
                      "mc_info": mc_summary, "error": "" if ok else f"BMC 连接失败: {mc_err}"}, ensure_ascii=False))
    return 0 if ok else 1


def main():
    ap = argparse.ArgumentParser(description="ipmitool 数据解析器")
    sub = ap.add_subparsers(dest="cmd")
    for name in ("parse", "probe"):
        p = sub.add_parser(name)
        p.add_argument("--mode", choices=["local", "bmc"], default="local")
        p.add_argument("--host", default="")
        p.add_argument("--user", default="")
        p.add_argument("--password", default="")
        p.add_argument("--ipmitool", default="", help="ipmitool 可执行文件路径（缺省读 IPMITOOL_PATH 或 PATH）")
        p.add_argument("--fake-output", dest="fake_output", default="", help="测试钩子：从目录读取预录输出而非执行 ipmitool")
        if name == "parse":
            p.add_argument("--timeout", type=int, default=0, help="单条命令超时秒数（默认 local 30 / bmc 60）")
    args = ap.parse_args()
    if args.cmd == "parse":
        sys.exit(run_parse(args))
    elif args.cmd == "probe":
        sys.exit(run_probe(args))
    ap.print_help()
    sys.exit(2)


if __name__ == "__main__":
    main()