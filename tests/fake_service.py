#!/usr/bin/env python3
"""proc 包单测用的假子进程服务（tests/fake_service.py）。

用法：
    python fake_service.py normal            # 输出固定 NDJSON 事件序列
    python fake_service.py sleep             # 输出 started 后 sleep 30s（取消测试）
    python fake_service.py gbk               # 输出 GBK 编码的中文事件（Windows 解码测试）
    python fake_service.py fail              # 输出一条 error 后以退出码 3 退出，stderr 写中文
    python fake_service.py garbage           # 输出非 JSON 行 + 正常行（bad_line 测试）
"""
import json
import sys
import time

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
sys.stderr.reconfigure(encoding="utf-8", errors="replace")


def emit(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "normal"
    if mode == "normal":
        emit({"event": "started", "n": 3})
        for i in range(1, 4):
            emit({"event": "records", "seq": i, "value": i * 10})
        emit({"event": "done", "total": 3})
    elif mode == "sleep":
        emit({"event": "started"})
        time.sleep(30)
        emit({"event": "done"})
    elif mode == "gbk":
        raw = json.dumps({"event": "log", "line": "中文日志：接口 Gi0/1 链路断开"}, ensure_ascii=False)
        sys.stdout.buffer.write(raw.encode("gbk") + b"\n")
        sys.stdout.buffer.flush()
        emit({"event": "done"})
    elif mode == "fail":
        emit({"event": "error", "message": "boom"})
        sys.stderr.write("错误：模拟失败\n")
        sys.stderr.flush()
        sys.exit(3)
    elif mode == "garbage":
        sys.stdout.write("this is not json\n")
        sys.stdout.flush()
        emit({"event": "done", "total": 1})
    else:
        sys.exit(2)


if __name__ == "__main__":
    main()