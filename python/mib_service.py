#!/usr/bin/env python3
"""
MIB Parser Service - 供 Tauri 客户端调用的 Python 服务层。

========= 项目概述 =========
将现有 MIB 解析能力（mib_parser.py）封装为子进程服务：
- 从 stdin/命令行接收解析请求
- 以 NDJSON（每行一个 JSON 对象）事件流输出到 stdout
- 客户端（Rust 侧）逐行读取，实现实时进度展示

========= NDJSON 事件协议 =========
每行一个 JSON 对象，UTF-8 编码，事件类型见 "event" 字段：

{"event":"file_start","file":"AGENTX-MIB.txt","module":"AGENTX-MIB"}
{"event":"file_result","file":"AGENTX-MIB.txt","module":"AGENTX-MIB","oids":[...]}
{"event":"file_error","file":"xxx.txt","module":"...","error":"错误信息"}
{"event":"done","total_oids":2691,"files":62,"failed":0}

说明：
- file_result 携带该文件全部 OID 条目（字段与现有 JSON 输出一致）
- 单文件失败不中断批次（沿用 main.py 的容错模式）
- 每个事件写入后立即 flush，保证客户端实时读取

Usage:
    python mib_service.py parse --dir <mib_dir> [--no-http]
    python mib_service.py parse --file <mib_file> [--no-http]
"""

import argparse
import contextlib
import json
import sys
from pathlib import Path

# 客户端 spawn 本脚本时 cwd 可能不在项目根，需将脚本所在目录加入模块搜索路径
sys.path.insert(0, str(Path(__file__).resolve().parent))

# 复用现有解析器（零改动）
from mib_parser import MibParser, get_mib_module_name


def emit(payload: dict) -> None:
    """输出一行 NDJSON 事件并立即 flush（客户端实时依赖此行为）。"""
    sys.stdout.write(json.dumps(payload, ensure_ascii=False) + "\n")
    sys.stdout.flush()


def collect_mib_files(mib_dir: Path) -> list[Path]:
    """
    收集目录下所有 MIB 文件（与 main.py 批量模式的逻辑一致）。

    遍历 *.mib / *.my / *.txt 及无扩展名文件，set 去重后返回文件列表。
    """
    mib_files = []
    for ext in ["*.mib", "*.my", "*.txt", "*"]:
        if ext == "*":
            for f in mib_dir.iterdir():
                if f.is_file() and f.suffix == "" and f.name not in [".", ".."]:
                    mib_files.append(f)
        else:
            mib_files.extend(mib_dir.glob(ext))
    return [f for f in set(mib_files) if f.is_file()]


def parse_files(mib_files: list[Path], mib_dirs: list[str], use_http: bool) -> None:
    """
    逐个解析 MIB 文件并输出 NDJSON 事件流。

    参数：
        mib_files: 待解析文件列表
        mib_dirs: MIB 依赖搜索目录
        use_http: 是否允许从网络下载缺失依赖
    """
    parser = MibParser(mib_dirs, use_http=use_http)
    total_oids = 0
    failed = 0

    for mib_file in mib_files:
        try:
            mib_name = get_mib_module_name(str(mib_file))
        except Exception as e:
            failed += 1
            emit({"event": "file_error", "file": mib_file.name, "module": "",
                  "error": f"读取模块名失败: {e}"})
            continue

        emit({"event": "file_start", "file": mib_file.name, "module": mib_name})

        try:
            # pysmi 内部会向 stdout print "MIBs analyzed..." 等统计信息，
            # 会污染 NDJSON 事件流，解析期间将 stdout 重定向到 stderr
            with contextlib.redirect_stdout(sys.stderr):
                data = parser.parse(mib_name, no_deps=False)
                if not data:
                    data = parser.parse(mib_name, no_deps=True)

            if data:
                oids = parser.extract_oids(data)
                total_oids += len(oids)
                emit({"event": "file_result", "file": mib_file.name,
                      "module": mib_name, "oids": oids})
            else:
                failed += 1
                emit({"event": "file_error", "file": mib_file.name,
                      "module": mib_name, "error": "No data extracted"})
        except Exception as e:
            failed += 1
            emit({"event": "file_error", "file": mib_file.name,
                  "module": mib_name, "error": str(e)})

    emit({"event": "done", "total_oids": total_oids,
          "files": len(mib_files), "failed": failed})


def main():
    """命令行入口：解析参数并执行解析任务。"""
    # Windows 子进程管道默认 GBK，强制 UTF-8 避免中文/特殊字符乱码
    sys.stdout.reconfigure(encoding="utf-8")
    sys.stderr.reconfigure(encoding="utf-8")

    parser = argparse.ArgumentParser(description="MIB parse service (NDJSON on stdout)")
    sub = parser.add_subparsers(dest="command", required=True)

    parse_cmd = sub.add_parser("parse", help="Parse MIB file(s)")
    parse_cmd.add_argument("--dir", help="Parse all MIB files in directory")
    parse_cmd.add_argument("--file", help="Parse a single MIB file")
    parse_cmd.add_argument("--no-http", action="store_true",
                           help="Disable HTTP source for missing MIBs")
    args = parser.parse_args()

    if not args.dir and not args.file:
        parser.print_help()
        sys.exit(1)

    use_http = not args.no_http

    if args.dir:
        mib_dir = Path(args.dir)
        if not mib_dir.exists():
            emit({"event": "done", "total_oids": 0, "files": 0, "failed": 0,
                  "error": f"Directory not found: {mib_dir}"})
            sys.exit(1)
        mib_files = collect_mib_files(mib_dir)
        if not mib_files:
            emit({"event": "done", "total_oids": 0, "files": 0, "failed": 0,
                  "error": f"No MIB files found in {mib_dir}"})
            sys.exit(1)
        parse_files(mib_files, [str(mib_dir)], use_http)
    else:
        mib_file = Path(args.file)
        if not mib_file.exists():
            emit({"event": "done", "total_oids": 0, "files": 0, "failed": 0,
                  "error": f"File not found: {mib_file}"})
            sys.exit(1)
        parse_files([mib_file], [str(mib_file.parent)], use_http)


if __name__ == "__main__":
    main()
