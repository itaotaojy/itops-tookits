#!/usr/bin/env python3
"""syslog_test.py — 独立 Syslog 接收端验证脚本（可选；应用内 Go 引擎自检已不依赖本脚本）。

用法：
    python syslog_test.py --port 1514 --udp --count 100 --json
    python syslog_test.py --port 1514 --tcp --count 50 --timeout 10

行为：监听端口，收集 --count 条报文（或 --timeout 秒无新报文后停止），
输出统计 JSON：总条数、可解析条数、失败条数、facility/severity 分布、首尾样例。
退出码：收到 ≥ count（count>0 时）且全部可解析 → 0；否则 1。
"""
import argparse
import json
import re
import socket
import sys
import time

sys.stdout.reconfigure(encoding="utf-8", errors="replace")

RFC5424 = re.compile(
    r"^<(?P<pri>\d{1,3})>(?P<ver>\d)\s+(?P<ts>\S+)\s+(?P<host>\S+)\s+(?P<app>\S+)\s+"
    r"(?P<procid>\S+)\s+(?P<msgid>\S+)\s+(?P<sd>\[.*?\]|-)\s*(?P<msg>.*)$"
)
RFC3164 = re.compile(
    r"^<(?P<pri>\d{1,3})>(?P<ts>[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+"
    r"(?P<host>\S+)\s+(?P<tag>[^:\[\s]+)(?:\[(?P<pid>\d+)\])?:?\s*(?P<msg>.*)$"
)


def parse(text):
    """返回 (facility, severity) 或 None。"""
    for rx in (RFC5424, RFC3164):
        m = rx.match(text)
        if m:
            pri = int(m.group("pri"))
            if pri > 191:  # 非法 PRI，视为不可解析
                continue
            return pri // 8, pri % 8
    return None


def main():
    ap = argparse.ArgumentParser(description="Syslog 接收端验证脚本")
    ap.add_argument("--host", default="0.0.0.0")
    ap.add_argument("--port", type=int, default=1514)
    ap.add_argument("--udp", action="store_true", help="UDP 模式（默认）")
    ap.add_argument("--tcp", action="store_true", help="TCP 模式")
    ap.add_argument("--count", type=int, default=100, help="期望收到条数（0 = 不设目标）")
    ap.add_argument("--timeout", type=float, default=5.0, help="多久没有新报文后结束（秒）")
    ap.add_argument("--json", action="store_true", help="输出 JSON 统计（默认也是 JSON，保留参数兼容）")
    args = ap.parse_args()

    transport = "tcp" if args.tcp else "udp"
    total = 0
    parsed = 0
    failed = 0
    fac, sev = {}, {}
    samples = {"first": "", "last": ""}
    start = time.time()

    def record(text):
        nonlocal total, parsed, failed
        total += 1
        if samples["first"] == "":
            samples["first"] = text[:200]
        samples["last"] = text[:200]
        r = parse(text)
        if r is None:
            failed += 1
            return
        parsed += 1
        fac[r[0]] = fac.get(r[0], 0) + 1
        sev[r[1]] = sev.get(r[1], 0) + 1

    if transport == "udp":
        sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        sock.bind((args.host, args.port))
        sock.settimeout(args.timeout)
        try:
            while True:
                try:
                    data, _addr = sock.recvfrom(65535)
                except socket.timeout:
                    break
                record(data.decode("utf-8", "replace").rstrip("\r\n"))
                if args.count > 0 and total >= args.count:
                    break
        finally:
            sock.close()
    else:
        srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        srv.bind((args.host, args.port))
        srv.listen(4)
        srv.settimeout(args.timeout)
        try:
            while True:
                try:
                    conn, _addr = srv.accept()
                except socket.timeout:
                    break
                conn.settimeout(args.timeout)
                buf = b""
                try:
                    while True:
                        try:
                            chunk = conn.recv(65535)
                        except socket.timeout:
                            break
                        if not chunk:
                            break
                        buf += chunk
                        while b"\n" in buf:
                            line, buf = buf.split(b"\n", 1)
                            record(line.decode("utf-8", "replace").rstrip("\r"))
                            if args.count > 0 and total >= args.count:
                                break
                        if args.count > 0 and total >= args.count:
                            break
                finally:
                    conn.close()
                if args.count > 0 and total >= args.count:
                    break
        finally:
            srv.close()

    ok = (args.count <= 0 and total > 0) or (total >= args.count and failed == 0)
    summary = {
        "ok": ok,
        "transport": transport,
        "port": args.port,
        "total": total,
        "parsed": parsed,
        "failed": failed,
        "facility": fac,
        "severity": sev,
        "samples": samples,
        "duration_s": round(time.time() - start, 3),
    }
    print(json.dumps(summary, ensure_ascii=False))
    sys.exit(0 if ok else 1)


if __name__ == "__main__":
    main()