#!/usr/bin/env python3
"""
MIB Parser CLI - 解析 SNMP MIB 文件并提取 OID 映射信息。

========= 项目概述 =========
本项目是一个 SNMP MIB (Management Information Base) 解析工具，用于：
1. 读取 MIB 文件（网络设备管理信息的标准化定义文件）
2. 解析 MIB 模块结构，提取 OID (Object Identifier) 对象标识符
3. 导出为 CSV 或 JSON 格式，供网络管理系统使用

SNMP 协议背景：
- SNMP (Simple Network Management Protocol) 是网络设备管理的标准协议
- MIB 定义了网络设备上可管理的对象及其数据类型
- OID 是树形结构的标识符，如 1.3.6.1.2.1.1.1.0 表示系统描述

========= Python 知识点索引 =========
本文件涉及的 Python 特性：
1. argparse - 命令行参数解析库
2. pathlib - 现代路径操作库（替代 os.path）
3. sys.exit() - 程序退出控制
4. Path.mkdir() - 目录创建
5. Path.glob() - 文件模式匹配
6. Path.stem - 文件名（不含扩展名）
7. try-except - 异常处理机制
8. if __name__ == "__main__" - 模块入口判断
9. list comprehension - 列表推导式
10. set - 集合去重

========= Java 开发者对照 =========
| Python 概念         | Java 对应                          |
|--------------------|----------------------------------|
| argparse           | 手动解析 args[0], args[1]...     |
| pathlib.Path       | java.nio.file.Path               |
| sys.exit(1)        | System.exit(1)                   |
| try-except         | try-catch                       |
| list comprehension  | Stream API .map().collect()     |
| dict               | Map<String, Object>             |
| tuple              | 自定义类或 List                  |

Usage:
    python main.py <mib_file> [--output-dir <dir>]
    python main.py --all <mib_dir> [--output-dir <dir>]
"""

# ============================================================================
# 导入模块详解
# ============================================================================
import argparse   # 命令行参数解析库，类似 Java 的手动解析 args[]
import sys        # 系统相关功能，如 sys.exit() 退出程序
from pathlib import Path  # 现代路径操作库，比 os.path 更优雅

# 从 mib_parser 模块导入核心类和函数
# 这种导入方式类似于 Java 的 import com.example.MibParser;
from mib_parser import MibParser, parse_mib_file, get_mib_module_name


# ============================================================================
# 主函数 - Python 的程序入口
# ============================================================================
def main():
    """
    主函数：程序执行的起点。

    Python 特点说明：
    - Python 不需要显式的 main 方法，但约定使用 main() 函数作为入口
    - if __name__ == "__main__" 判断确保此代码只在直接运行时执行
      （被其他模块导入时不会自动执行）

    Java 对照：
    public static void main(String[] args) { ... }
    """

    # --------------------------------------------------------------------
    # 1. 命令行参数解析 (argparse)
    # --------------------------------------------------------------------
    # argparse.ArgumentParser 创建一个参数解析器对象
    # 类似于 Java 中手动遍历 args[] 数组并解析参数
    parser = argparse.ArgumentParser(
        description="Parse SNMP MIB files and extract OID mappings"
    )

    # 添加位置参数（可选）
    # nargs="?" 表示这个参数是可选的，可以不提供
    parser.add_argument(
        "mib_file",           # 参数名称，访问时用 args.mib_file
        nargs="?",            # 接受 0 或 1 个值
        help="Path to MIB file to parse"  # 帮助文本
    )

    # 添加可选参数 --all / -a
    # dest="mib_dir" 指定存储到 args.mib_dir 属性
    parser.add_argument(
        "--all", "-a",        # 长选项和短选项
        dest="mib_dir",       # 存储目标变量名
        help="Parse all MIB files in directory"
    )

    # 添加可选参数 --output-dir / -o，带默认值
    parser.add_argument(
        "--output-dir", "-o",
        default="output",     # 默认值为 "output"
        help="Output directory for generated files (default: output)"
    )

    # 添加格式选择参数，限制可选值
    parser.add_argument(
        "--format", "-f",
        choices=["csv", "json", "both"],  # 只允许这三个值
        default="both",       # 默认输出两种格式
        help="Output format (default: both)"
    )

    # 添加布尔开关参数
    # action="store_true" 表示如果提供了这个参数，值就是 True
    parser.add_argument(
        "--no-http",
        action="store_true",
        help="Disable HTTP source for missing MIBs"
    )

    # 解析所有命令行参数，返回一个命名空间对象
    # 例如：args.mib_file, args.output_dir 等
    args = parser.parse_args()

    # --------------------------------------------------------------------
    # 2. 参数校验
    # --------------------------------------------------------------------
    # 如果既没有提供 mib_file 也没有提供 mib_dir，显示帮助并退出
    if not args.mib_file and not args.mib_dir:
        parser.print_help()   # 打印帮助信息
        sys.exit(1)           # 退出程序，返回非零状态码表示错误
                               # Java 对照：System.exit(1);

    # --------------------------------------------------------------------
    # 3. 创建输出目录
    # --------------------------------------------------------------------
    # Path 对象将字符串路径转换为面向对象的路径接口
    # Java 对照：Path outputDir = Paths.get(args.output_dir);
    output_dir = Path(args.output_dir)

    # mkdir(parents=True, exist_ok=True) 创建目录
    # parents=True: 递归创建父目录（类似 mkdir -p）
    # exist_ok=True: 如果目录已存在不报错
    output_dir.mkdir(parents=True, exist_ok=True)

    # 计算是否使用 HTTP 源（取反）
    use_http = not args.no_http

    # --------------------------------------------------------------------
    # 4. 批量解析模式（--all 参数）
    # --------------------------------------------------------------------
    if args.mib_dir:
        # 将字符串路径转为 Path 对象
        mib_dir = Path(args.mib_dir)

        # 检查目录是否存在
        if not mib_dir.exists():
            print(f"Error: Directory not found: {mib_dir}")
            sys.exit(1)

        # --------------------------------------------------------------------
        # 5. 查找所有 MIB 文件
        # --------------------------------------------------------------------
        mib_files = []

        # 遍历多种可能的文件扩展名
        for ext in ["*.mib", "*.my", "*.txt", "*"]:
            if ext == "*":
                # 对于无扩展名的文件，手动遍历目录
                for f in mib_dir.iterdir():
                    # f.is_file() 检查是否是文件（不是目录）
                    # f.suffix == "" 检查是否有扩展名
                    if f.is_file() and f.suffix == "" and f.name not in [".", ".."]:
                        mib_files.append(f)
            else:
                # Path.glob(pattern) 返回匹配模式的文件列表
                # 类似于 Java 的 Files.walk() 或 File.listFiles()
                mib_files.extend(mib_dir.glob(ext))

        # 使用 set() 去重，然后转回 list
        # Python 的 set 类似于 Java 的 HashSet
        mib_files = list(set(mib_files))

        # 过滤掉非文件项
        mib_files = [f for f in mib_files if f.is_file()]

        # 如果没有找到任何 MIB 文件，退出
        if not mib_files:
            print(f"No MIB files found in {mib_dir}")
            sys.exit(1)

        print(f"Found {len(mib_files)} MIB files in {mib_dir}")

        # --------------------------------------------------------------------
        # 6. 初始化 MIB 解析器
        # --------------------------------------------------------------------
        # MibParser 构造函数接收 MIB 目录列表和是否使用 HTTP 的配置
        mib_parser = MibParser([str(mib_dir)], use_http=use_http)
        total_oids = 0  # 累计提取的 OID 总数

        # --------------------------------------------------------------------
        # 7. 逐个解析 MIB 文件
        # --------------------------------------------------------------------
        for mib_file in mib_files:
            # f.stem 获取文件名（不含扩展名）
            # 例如："IF-MIB.mib" -> "IF-MIB"
            output_name = mib_file.stem
            print(f"\nParsing: {mib_file.name}...")

            try:
                # 从 MIB 文件内容提取模块名
                # 有些 MIB 文件的模块名与文件名不同
                mib_name = get_mib_module_name(str(mib_file))
                print(f"  Module name: {mib_name}")

                # 尝试解析（包含依赖）
                data = mib_parser.parse(mib_name, no_deps=False)

                # 如果失败，尝试不带依赖解析
                if not data:
                    data = mib_parser.parse(mib_name, no_deps=True)

                if data:
                    # 提取 OID 列表
                    oids = mib_parser.extract_oids(data)
                    total_oids += len(oids)

                    # 根据格式参数输出文件
                    if args.format in ("csv", "both"):
                        # Path 支持 / 运算符拼接路径
                        mib_parser.to_csv(oids, str(output_dir / f"{output_name}.csv"))
                    if args.format in ("json", "both"):
                        mib_parser.to_json(oids, str(output_dir / f"{output_name}.json"))

                    print(f"  Extracted {len(oids)} OIDs")
                else:
                    print(f"  No data extracted")

            except Exception as e:
                # 捕获所有异常，打印错误信息
                # Java 对照：try { ... } catch (Exception e) { ... }
                print(f"  Error: {e}")

        # 打印汇总信息
        print(f"\nTotal: {total_oids} OIDs extracted")
        print(f"Output directory: {output_dir}")

    else:
        # --------------------------------------------------------------------
        # 8. 单文件解析模式
        # --------------------------------------------------------------------
        mib_file = Path(args.mib_file)

        if not mib_file.exists():
            print(f"Error: File not found: {mib_file}")
            sys.exit(1)

        print(f"Parsing: {mib_file}")

        try:
            # 获取 MIB 模块名
            mib_name = get_mib_module_name(str(mib_file))
            output_name = mib_file.stem
            print(f"Module name: {mib_name}")

            # 初始化解析器，使用 MIB 文件所在目录
            mib_parser = MibParser([str(mib_file.parent)], use_http=use_http)

            # 解析 MIB
            data = mib_parser.parse(mib_name, no_deps=False)
            if not data:
                data = mib_parser.parse(mib_name, no_deps=True)

            if data:
                oids = mib_parser.extract_oids(data)

                # 输出文件
                if args.format in ("csv", "both"):
                    mib_parser.to_csv(oids, str(output_dir / f"{output_name}.csv"))
                if args.format in ("json", "both"):
                    mib_parser.to_json(oids, str(output_dir / f"{output_name}.json"))

                print(f"Extracted {len(oids)} OIDs")
                print(f"Output: {output_dir}")
            else:
                print("No data extracted from MIB file")
                sys.exit(1)

        except Exception as e:
            print(f"Error: {e}")
            sys.exit(1)


# ============================================================================
# 模块入口判断
# ============================================================================
# 这是 Python 的标准入口写法
# __name__ 是模块的内置属性：
# - 当模块直接运行时，__name__ == "__main__"
# - 当模块被导入时，__name__ == 模块名（如 "__main__"）
#
# Java 对照：
# public class Main {
#     public static void main(String[] args) { ... }
# }
#
# Python 不需要显式的类定义，直接写函数即可
if __name__ == "__main__":
    main()