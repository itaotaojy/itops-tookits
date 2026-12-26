"""
MIB Parser - 解析 SNMP MIB 文件并提取 OID 映射信息。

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
1. type hints - 类型注解（Python 3.5+）
2. re module - 正则表达式
3. class inheritance - 类继承
4. super() - 调用父类方法
5. callback function - 回调函数
6. nonlocal keyword - 嵌套函数变量作用域
7. list comprehension - 列表推导式
8. dict methods - 字典操作
9. tuple return - 多值返回
10. nested function - 嵌套函数
11. string manipulation - 字符串处理
12. json/csv modules - 数据序列化

========= Java 开发者对照 =========
| Python 概念              | Java 对应                          |
|------------------------|----------------------------------|
| type hints             | 无直接对应，IDE 可推断类型         |
| re.match() / re.sub() | String.matches() / replaceAll()  |
| class A(B):           | class A extends B { }            |
| super().method()      | super.method()                   |
| callback function      | Interface/Functional Interface    |
| nonlocal               | 需用 final 数组或类包装          |
| [x for x in y]        | y.stream().map(x -> x).collect()  |
| dict                   | Map<String, Object>             |
| tuple                  | 自定义类或 List                  |
| def f(): ...           | public void f() { }              |
| str                    | String                            |
| list                   | List                              |
"""

import json          # JSON 序列化库，将 Python 对象转为 JSON 字符串
import csv           # CSV 读写库，用于生成表格文件
import re            # 正则表达式库，用于文本模式匹配和替换
import tempfile     # 临时文件/目录操作
import os           # 操作系统相关功能（已较少使用，被 pathlib 替代）
from pathlib import Path       # 现代路径操作库
from typing import Optional    # 类型注解（Python 3.5+）

# pysmi 库用于读取、解析和编译 MIB 文件
# 这是第三方库，需要 pip install pysmi 安装
from pysmi.reader import FileReader, HttpReader      # MIB 文件读取器
from pysmi.searcher import StubSearcher              # MIB 存根搜索器
from pysmi.writer import CallbackWriter              # 回调写入器
from pysmi.parser import SmiStarParser               # MIB 语法解析器
from pysmi.codegen import JsonCodeGen                # JSON 代码生成器
from pysmi.compiler import MibCompiler              # MIB 编译器


# ============================================================================
# 预处理函数：修复 MIB 文件中的常见语法问题
# ============================================================================
def preprocess_mib(content: str) -> str:
    """
    预处理 MIB 内容，修复常见的语法问题。

    ========== 函数签名详解 ==========
    def preprocess_mib(content: str) -> str:
        |-- content: str  输入参数，类型为字符串
        |-- -> str        返回值类型为字符串

    ========== 类型注解 (Type Hints) ==========
    这是 Python 3.5+ 的特性，用于：
    1. 提高代码可读性
    2. 支持静态类型检查工具（如 mypy）
    3. IDE 可以提供更好的自动补全

    Java 对照：
    public String preprocessMib(String content) { ... }

    ========== MIB 文件结构说明 ==========
    典型 MIB 文件结构：
    MODULE-NAME DEFINITIONS ::= BEGIN
        ...
        OBJECT-TYPE-DEFINITIONS
        ...
    END

    修复项：
    - 标准化行尾符（移除 \r）
    - 将制表符转换为空格（每 tab 4 个空格）
    - 移除 OBJECTS { } 列表中的尾随逗号
    - 标准化 OBJECT-TYPE、NOTIFICATION-TYPE 等的缩进
    - 修复以大写字母开头的 OBJECT-TYPE 名称（SMI 违规）
    - 移除 OBJECTS { } 块内的注释行
    - 移除 OBJECTS { } 块内的内联注释
    - 修复以 '-' 结尾的标识符名称（SMI 违规）
    """

    # --------------------------------------------------------------------
    # 1. 标准化行尾符
    # --------------------------------------------------------------------
    # Windows 换行符是 \r\n，Mac 旧版是 \r，Unix/Linux 是 \n
    # 统一转换为 \n 以避免解析问题
    content = content.replace('\r\n', '\n').replace('\r', '\n')

    # 按行分割，便于逐行处理
    lines = content.split('\n')
    fixed_lines = []

    # --------------------------------------------------------------------
    # 2. 状态跟踪变量
    # --------------------------------------------------------------------
    # in_mib: 是否在 MIB 定义内部（BEGIN 之后）
    # in_definition: 是否在某个类型定义内部
    # in_objects_block: 是否在 OBJECTS { } 块内部
    in_mib = False
    in_definition = False
    in_objects_block = False
    definition_indent = 8  # 顶层定义的标准缩进（8 个空格）

    # --------------------------------------------------------------------
    # 3. 逐行处理
    # --------------------------------------------------------------------
    for line in lines:
        # 保存原始行（用于后续处理）
        original_line = line

        # 将制表符转换为 4 个空格
        # Python 推荐使用 4 空格缩进，而不是 Tab
        line = line.replace('\t', '    ')

        # 检查 BEGIN 标记
        # 'DEFINITIONS ::= BEGIN' 表示 MIB 定义开始
        if 'DEFINITIONS ::= BEGIN' in line:
            in_mib = True

        # 检查 END 标记
        # strip() 移除首尾空白字符
        if line.strip() == 'END':
            in_mib = False

        # 获取去除首尾空白后的行内容
        stripped = line.strip()

        # --------------------------------------------------------------------
        # 4. 处理 OBJECTS { } 块
        # --------------------------------------------------------------------
        # re.match() 从字符串开头匹配模式
        # r'OBJECTS\s*\{' 中：
        #   r'' 表示原始字符串，不需要转义反斜杠
        #   \s* 匹配零个或多个空白字符
        #   \{ 匹配左花括号
        has_objects_start = re.match(r'OBJECTS\s*\{', stripped) is not None
        has_objects_end = '}' in stripped and in_objects_block

        # 处理 OBJECTS 块中的内联注释
        # -- 是 MIB 注释符号，类似于 // 或 /* */
        if (has_objects_start or in_objects_block) and '--' in line:
            # split('--')[0] 取注释前的部分
            line = line.split('--')[0].rstrip()
            stripped = line.strip()

        # 更新 OBJECTS 块状态
        if has_objects_start:
            in_objects_block = True
        if has_objects_end:
            in_objects_block = False

        # 跳过完全注释的行
        if in_objects_block and stripped.startswith('--'):
            continue  # continue 跳过当前循环，进入下一行

        # --------------------------------------------------------------------
        # 5. 修复 MIB 内部类型定义的缩进
        # --------------------------------------------------------------------
        if in_mib:
            # 检查是否是 OBJECT-TYPE 或 NOTIFICATION-TYPE 定义
            # 且首字母大写（SMI 违规）
            # re.match() 返回 Match 对象或 None
            # match.group(1) 获取第一个捕获组的内容
            match = re.match(r'^([A-Z]\w*-?)\s+(OBJECT-TYPE|NOTIFICATION-TYPE)\b', stripped)
            if match:
                name = match.group(1)           # 对象名称
                type_keyword = match.group(2)   # 类型关键字

                # 转换首字母为小写并移除尾部 '-'
                # name[0].lower() 取第一个字符并转小写
                # name[1:] 取从第二个字符开始的所有字符
                fixed_name = name[0].lower() + name[1:]
                if fixed_name.endswith('-'):
                    fixed_name = fixed_name[:-1]  # [:-1] 取除最后一个字符外的所有字符

                # 重建行内容
                rest_of_line = stripped[len(name):]  # 跳过名称部分
                stripped = fixed_name + rest_of_line
                line = '        ' + stripped  # 添加 8 空格缩进
                in_definition = True

            # 检查是否需要统一缩进的类型定义
            # \b 是单词边界，确保匹配完整单词
            elif re.match(r'^\w+\s+(OBJECT-TYPE|NOTIFICATION-TYPE|OBJECT-IDENTITY|MODULE-IDENTITY|TEXTUAL-CONVENTION|OBJECT IDENTIFIER)\b', stripped):
                line = '        ' + stripped
                in_definition = True

            elif in_definition and stripped:
                # 续行处理：SYNTAX、MAX-ACCESS 等应该有更深缩进
                if re.match(r'^(SYNTAX|MAX-ACCESS|STATUS|DESCRIPTION|REFERENCE|DEFVAL|INDEX|AUGMENTS|ACCESS|::=)\b', stripped):
                    line = '            ' + stripped  # 12 空格缩进

                # 描述文本续行（以引号开头）
                elif stripped.startswith('"') or stripped.startswith('\"'):
                    line = '                ' + stripped  # 16 空格缩进

                # 注释保持相对缩进
                elif stripped.startswith('--'):
                    pass  # pass 表示什么都不做

                # 闭合括号结束定义
                elif stripped == '}':
                    in_definition = False

                # OID 赋值结束定义
                # ::= 是 MIB 中的赋值符号
                elif '::=' in stripped:
                    line = '            ' + stripped
                    in_definition = False

        fixed_lines.append(line)

    # 合并所有行
    content = '\n'.join(fixed_lines)

    # --------------------------------------------------------------------
    # 6. 修复 OBJECTS { } 块中的尾随逗号
    # --------------------------------------------------------------------
    # 尾随逗号示例：OBJECTS { item1, item2, } -> OBJECTS { item1, item2 }

    def fix_trailing_comma(match):
        """
        嵌套函数：用于 re.sub() 的回调函数。

        ========== 嵌套函数 (Nested Function) ==========
        Python 允许在函数内部定义函数：
        - 内部函数可以访问外部函数的变量（闭包）
        - 常用于回调和装饰器

        Java 对照：
        Java 没有真正的嵌套函数，但可以用私有内部类模拟
        """
        objects_content = match.group(1)  # 获取匹配的内容
        # re.sub(r',\s*$', '', ...) 移除末尾的逗号和空白
        # $ 表示字符串末尾
        objects_content = re.sub(r',\s*$', '', objects_content.strip())
        return f'OBJECTS {{ {objects_content} }}'  # f-string 格式化字符串

    # re.sub() 执行正则替换
    # flags=re.DOTALL 使 . 匹配包括换行符在内的所有字符
    content = re.sub(
        r'OBJECTS\s*\{([^}]+)\}',
        fix_trailing_comma,
        content,
        flags=re.DOTALL
    )

    # --------------------------------------------------------------------
    # 7. 修复以 '-' 结尾的标识符名称
    # --------------------------------------------------------------------
    # 模式：identifier-(number) -> identifier(number)
    # \w+ 匹配一个或多个单词字符
    # (\d+) 捕获数字到一个组
    # \1 和 \2 引用捕获组
    content = re.sub(r'(\w+)-\s*\((\d+)\)', r'\1(\2)', content)

    # --------------------------------------------------------------------
    # 8. 清理 IMPORTS 块中导入内建类型的 SMI 违规
    # --------------------------------------------------------------------
    # INTEGER、NULL 等是 ASN.1 内建类型，不能出现在 IMPORTS 列表中
    # （如 JM-TEST-1-MIB.txt 导入 INTEGER，会导致解析失败），
    # 移除后需修复残留的悬空逗号
    def remove_builtin_imports(match):
        """嵌套函数：移除 IMPORTS 块中的内建类型名并修复逗号。"""
        block = match.group(0)
        block = re.sub(r'\b(INTEGER|NULL)\b\s*,\s*', '', block)   # "INTEGER, item" -> "item"
        block = re.sub(r',\s*\b(INTEGER|NULL)\b', '', block)      # "item, INTEGER" -> "item"
        block = re.sub(r',\s*,', ',', block)                      # 合并连续逗号
        block = re.sub(r',\s*(FROM|;)', r' \1', block)            # 移除 FROM/; 前的悬空逗号
        return block

    content = re.sub(r'IMPORTS[^;]*;', remove_builtin_imports, content, flags=re.DOTALL)

    # --------------------------------------------------------------------
    # 9. 补充缺失的 SNMPv2-SMI 根符号导入
    # --------------------------------------------------------------------
    # 部分 MIB 引用了 experimental/mib-2 等根 OID 符号但未在 IMPORTS 中声明
    # （如 JM-TEST-1-MIB.txt 使用 experimental 却未导入，导致
    # "Unknown parent symbol" 编译失败），扫描 OID 赋值中用到的根符号，
    # 若未导入则补充到 FROM SNMPv2-SMI 子句
    snmpv2_smi_roots = {
        "internet", "directory", "mgmt", "mib-2", "transmission",
        "experimental", "private", "enterprises", "snmpV2",
        "snmpDomains", "snmpProxies", "snmpModules",
    }
    # 扫描 ::= { xxx ... } 形式的 OID 赋值中作为父节点的符号
    used_roots = set(re.findall(r'::=\s*\{\s*([a-zA-Z][\w-]*)\s', content)) & snmpv2_smi_roots

    if used_roots:
        def add_missing_roots(match):
            """嵌套函数：向 FROM SNMPv2-SMI 子句补充缺失的根符号。"""
            names = match.group(1)
            existing = set(re.findall(r'[A-Za-z][\w-]*', names))
            missing = sorted(used_roots - existing)
            if missing:
                return ' '.join(missing) + ', ' + names + 'FROM SNMPv2-SMI'
            return match.group(0)

        # 匹配紧邻 FROM SNMPv2-SMI 之前的导入名称列表（允许空白和换行）
        content = re.sub(
            r'((?:[A-Za-z][\w-]*\s*,\s*)+[A-Za-z][\w-]*\s*)FROM\s+SNMPv2-SMI\b',
            add_missing_roots,
            content
        )

    return content


# ============================================================================
# 自定义 FileReader 类：在读取时预处理 MIB 内容
# ============================================================================
class PreprocessingFileReader(FileReader):
    """
    在解析前预处理 MIB 内容的 FileReader。

    ========== 类继承 (Class Inheritance) ==========
    Python 使用括号表示继承：
    class PreprocessingFileReader(FileReader):
        相当于 Java 的：
        class PreprocessingFileReader extends FileReader {

    ========== super() 调用父类方法 ==========
    super() 返回父类的代理对象，用于调用父类方法
    super().getData(filename) 相当于 Java 的 super.getData(filename)
    """

    def getData(self, filename):
        """
        重写父类的 getData 方法。

        方法重写 (Method Overriding)：
        - 子类提供与父类同名的方法实现
        - 调用时优先使用子类版本
        - Java 中使用 @Override 注解标记
        """
        # 调用父类的 getData 方法获取原始数据
        result = super().getData(filename)

        if result:
            # result 是一个元组 (mib_info, content)
            # Python 元组解包：mib_info, content = result
            mib_info, content = result

            # isinstance() 检查对象类型
            # 类似于 Java 的 instanceof
            if isinstance(content, str):
                # 修复缺少 "XXX DEFINITIONS ::= BEGIN" 头部的文件
                # （如 JM-TEST-1-MIB.txt 直接以 IMPORTS 开头，会导致语法错误）
                # filename 即模块名，包装为标准 MIB 结构；END 已存在则不重复追加
                if 'DEFINITIONS ::= BEGIN' not in content:
                    content = f"{filename} DEFINITIONS ::= BEGIN\n{content}"
                    if not re.search(r'\bEND\s*$', content.rstrip()):
                        content += "\nEND\n"

                # 预处理内容
                content = preprocess_mib(content)
                return (mib_info, content)

        return result


# ============================================================================
# MibParser 主类：解析 MIB 文件并提取 OID 信息
# ============================================================================
class MibParser:
    """
    解析 MIB 文件并提取 OID 信息。

    ========== 类设计说明 ==========
    Python 类的特点：
    1. 不需要显式的构造函数声明，__init__ 就是构造函数
    2. 实例属性在 __init__ 中初始化，不需要声明
    3. 方法的第一个参数必须是 self（类似 Java 的 this）
    4. 没有访问修饰符（public/private），约定以下划线开头表示私有

    Java 对照：
    public class MibParser {
        private List<Path> mibDirs;
        private boolean useHttp;
        private Map<String, Object> oidData;

        public MibParser(List<String> mibDirs, boolean useHttp) {
            this.mibDirs = ...;
            this.useHttp = useHttp;
            this.oidData = new HashMap<>();
        }
    }
    """

    def __init__(self, mib_dirs: list[str], use_http: bool = True):
        """
        初始化 MIB 解析器。

        ========== 构造函数 ==========
        __init__ 是 Python 的构造函数：
        - 每次创建实例时自动调用
        - self 是实例本身的引用（类似 Java 的 this）
        - 参数默认值：use_http=True 表示可选参数

        参数：
            mib_dirs: 包含 MIB 文件的目录列表
            use_http: 是否使用 HTTP 源获取缺失的 MIB（默认 True）
        """
        # 将字符串路径列表转换为 Path 对象列表
        # [Path(d) for d in mib_dirs] 是列表推导式
        # 相当于 Java 的：mibDirs.stream().map(Path::new).collect(Collectors.toList())
        self.mib_dirs = [Path(d) for d in mib_dirs]
        self.use_http = use_http
        # dict 是 Python 的字典，类似 Java 的 HashMap
        self.oid_data: dict[str, dict] = {}
        # 最近一次 parse() 编译的依赖模块数据（模块名 -> 解析数据）
        # 用于 extract_oids() 解析跨模块引用的文本约定（TC）
        self._dep_data: dict[str, dict] = {}

    def parse(self, mib_name: str, no_deps: bool = False) -> dict:
        """
        解析单个 MIB 文件。

        参数：
            mib_name: MIB 模块名称（如 "IF-MIB"）
            no_deps: 跳过依赖解析（默认 False）

        返回：
            包含解析后 MIB 数据的字典
        """
        result = {}
        # 收集所有编译产物（目标模块 + 依赖模块）
        all_results = {}
        target_mib = mib_name

        # --------------------------------------------------------------------
        # 回调函数：用于接收编译结果
        # --------------------------------------------------------------------
        def capture_output(mib: str, json_doc: str, context: dict) -> None:
            """
            嵌套函数作为回调使用。

            ========== 回调函数 (Callback) ==========
            回调函数是作为参数传递的函数，在特定时机被调用：
            - Python 中函数是一等公民，可以作为参数传递
            - 类似于 Java 的 Function<T, R> 接口

            Java 对照：
            Function<String, Void> callback = (mib, jsonDoc, context) -> { ... };
            """
            nonlocal result  # 声明 result 来自外部作用域
            # 依赖模块的编译结果也一并收集，供 extract_oids() 解析
            # 跨模块引用的文本约定（如 IF-MIB 引用 IANAifType-MIB 的枚举）
            if json_doc:
                # json.loads() 将 JSON 字符串解析为 Python 对象
                # 类似于 Java 的 objectMapper.readValue(json, Map.class)
                all_results[mib] = json.loads(json_doc)
                if mib == target_mib:
                    result = all_results[mib]

        # --------------------------------------------------------------------
        # 初始化编译器组件
        # --------------------------------------------------------------------
        codegen = JsonCodeGen()
        compiler = MibCompiler(
            SmiStarParser(),           # MIB 语法解析器
            codegen,                   # JSON 代码生成器
            CallbackWriter(capture_output)  # 回调写入器
        )

        # 添加 MIB 源目录
        for mib_dir in self.mib_dirs:
            if mib_dir.exists():
                compiler.addSources(PreprocessingFileReader(str(mib_dir)))

        # 为缺失的 MIB 添加 HTTP 源
        if self.use_http:
            # @mib@ 是占位符，会被替换为实际的 MIB 名称
            compiler.addSources(HttpReader("https://mibs.pysnmp.com/asn1/@mib@"))

        # 为缺失的 MIB 添加基础 MIB 的存根搜索器
        # 注意：需排除当前目标模块自身 —— 若目标模块（如 SNMPv2-SMI、RFC1213-MIB）
        # 出现在存根列表中，pysmi 会认为它"已编译"而跳过实际解析，导致无输出
        compiler.addSearchers(StubSearcher(*[m for m in JsonCodeGen.baseMibs if m != target_mib]))

        # 编译 MIB
        # **kwargs 将字典解包为关键字参数
        # {'genTexts': True, 'ignoreErrors': True} 等价于 genTexts=True, ignoreErrors=True
        compiler.compile(mib_name, noDeps=no_deps, **{'genTexts': True, 'ignoreErrors': True})

        # 保存依赖模块数据（排除目标模块自身），供 extract_oids() 使用
        self._dep_data = {k: v for k, v in all_results.items() if k != target_mib}

        return result

    def parse_all(self, mib_names: list[str]) -> dict[str, dict]:
        """
        解析多个 MIB 文件。

        参数：
            mib_names: MIB 模块名称列表

        返回：
            映射 MIB 名称到解析数据的字典
        """
        results = {}
        for mib_name in mib_names:
            data = self.parse(mib_name)
            if data:
                results[mib_name] = data
        return results

    def extract_oids(self, mib_data: dict) -> list[dict]:
        """
        从解析后的 MIB 数据中提取 OID 条目。

        ========== 算法流程 ==========
        1. 第一遍遍历：收集所有带索引的行条目（表头）
        2. 收集所有文本约定（自定义类型）定义
        3. 第二遍遍历：提取每个 OID 的信息
        4. 将索引从行传播到列子节点
        5. 按 OID 排序

        参数：
            mib_data: 解析后的 MIB 数据字典

        返回：
            包含名称、OID、描述等信息的 OID 条目列表
        """
        # --------------------------------------------------------------------
        # 第一遍：收集所有带索引的行条目
        # --------------------------------------------------------------------
        row_indexes = {}  # 键：行 OID 前缀，值：索引字符串

        # dict.items() 返回 (key, value) 对的迭代
        # for name, entry in mib_data.items() 是字典遍历
        for name, entry in mib_data.items():
            # isinstance() 类型检查
            if not isinstance(entry, dict):
                continue

            # dict.get(key, default) 安全获取值，不存在返回默认值
            if entry.get("nodetype") == "row" and "oid" in entry:
                indices = entry.get("indices", [])
                if indices:
                    # 列表推导式提取索引名称
                    # [idx.get("object", "") for idx in indices if isinstance(idx, dict)]
                    # 相当于 Java 的：
                    # indices.stream()
                    #     .filter(Map.class::isInstance)
                    #     .map(idx -> idx.getOrDefault("object", ""))
                    #     .collect(Collectors.toList());
                    index_names = [idx.get("object", "") for idx in indices if isinstance(idx, dict)]
                    row_indexes[entry["oid"]] = ", ".join(index_names)

        # --------------------------------------------------------------------
        # 收集所有文本约定（自定义类型）定义
        # --------------------------------------------------------------------
        # 先收集依赖模块的 TC（如 IF-MIB 依赖的 IANAifType-MIB），
        # 再收集本模块的 TC —— 同名时本模块定义优先（字典 update 覆盖）
        type_definitions = {}
        for dep_data in getattr(self, "_dep_data", {}).values():
            for name, entry in dep_data.items():
                if isinstance(entry, dict) and entry.get("class") == "textualconvention":
                    type_definitions[name] = entry
        for name, entry in mib_data.items():
            if isinstance(entry, dict) and entry.get("class") == "textualconvention":
                type_definitions[name] = entry

        # --------------------------------------------------------------------
        # 第二遍：提取 OID 条目
        # --------------------------------------------------------------------
        oids = []
        for name, entry in mib_data.items():
            if not isinstance(entry, dict):
                continue

            # 只包含有 OID 的条目
            if "oid" not in entry:
                continue

            # 构建 OID 条目字典
            oid_entry = {
                "对象名称": entry.get("name", name),
                "对象中文名称": entry.get("name", name),
                "OID值": entry.get("oid", ""),
                "设备类型": "switch",
                "设备品牌": "",
                "告警指标": "",
                "描述": entry.get("description", ""),
                "中文描述": "",
            }

            # 提取语法信息
            syntax = entry.get("syntax", {})
            data_type, value_mapping = self._extract_syntax(syntax, type_definitions)
            oid_entry["数据类型"] = data_type
            oid_entry["值映射"] = value_mapping

            # 提取索引信息
            indices = entry.get("indices", [])
            if indices:
                index_list = [
                    {"name": idx.get("object", ""), "chineseName": idx.get("object", "")}
                    for idx in indices if isinstance(idx, dict)
                ]
                oid_entry["索引字段"] = index_list
            else:
                oid_entry["索引字段"] = []

            oids.append(oid_entry)

        # --------------------------------------------------------------------
        # 导出本模块的文本约定（TC）定义作为独立条目
        # --------------------------------------------------------------------
        # TC（如 IANAifType 的 251 个接口类型枚举）没有 OID，之前被直接跳过；
        # 现在作为独立条目导出，OID值 留空。仅导出本模块定义的 TC，
        # 依赖模块的 TC 由其自身文件解析时导出，避免批量处理时重复。
        for name, entry in mib_data.items():
            # 带 oid 的条目已在上面第二遍遍历中导出，这里只处理纯 TC 定义
            if not isinstance(entry, dict) or entry.get("class") != "textualconvention" or "oid" in entry:
                continue

            syntax = entry.get("type", {})
            data_type, value_mapping = self._extract_syntax(syntax, type_definitions)
            # 无基础类型但有枚举约束的 TC（如 IANAifType），回退为 INTEGER
            if not data_type and value_mapping:
                data_type = "INTEGER"

            oids.append({
                "对象名称": entry.get("name", name),
                "对象中文名称": entry.get("name", name),
                "OID值": "",
                "设备类型": "switch",
                "设备品牌": "",
                "告警指标": "",
                "描述": entry.get("description", ""),
                "中文描述": "",
                "数据类型": data_type,
                "值映射": value_mapping,
                "索引字段": [],
            })

        # --------------------------------------------------------------------
        # 将索引从行传播到列子节点
        # --------------------------------------------------------------------
        # sorted() 排序函数
        # key=lambda x: len(x) 指定排序依据
        # reverse=True 降序排列
        sorted_row_oids = sorted(row_indexes.keys(), key=len, reverse=True)

        for oid_entry in oids:
            if oid_entry.get("索引字段"):  # 已有索引，跳过
                continue

            oid = oid_entry.get("OID值", "")

            # 通过 OID 前缀查找父行
            for row_oid in sorted_row_oids:
                # startswith() 检查字符串前缀
                if oid.startswith(row_oid + "."):
                    # split(',') 分割字符串
                    index_names = [n.strip() for n in row_indexes[row_oid].split(",") if n.strip()]
                    oid_entry["索引字段"] = [
                        {"name": name, "chineseName": name}
                        for name in index_names
                    ]
                    break

        # --------------------------------------------------------------------
        # 按 OID 排序
        # --------------------------------------------------------------------
        # lambda x: ... 匿名函数
        # x["OID值"].split(".") 将 OID 按点分割
        # map(int, ...) 将每个部分转为整数
        # tuple(...) 转换为元组用于比较
        # TC 条目没有 OID（空字符串），排到列表末尾
        oids.sort(key=lambda x: tuple(int(p) for p in x["OID值"].split(".")) if x["OID值"] else (float("inf"),))

        return oids

    def _extract_syntax(self, syntax: dict, type_definitions: dict) -> tuple:
        """
        提取语法信息为 dataType 和 valueMapping。

        ========== 元组返回 (Tuple Return) ==========
        Python 可以返回多个值，实际上是返回一个元组：
        return (a, b) 等价于 return a, b
        调用时：data_type, value_mapping = self._extract_syntax(...)

        Java 对照：
        需要返回自定义类或数组：
        public SyntaInfo extractSyntax(...) {
            return new SyntaInfo(dataType, valueMapping);
        }

        参数：
            syntax: 来自解析后 MIB 数据的语法字典
            type_definitions: 类型名称 -> 类型定义的字典

        返回：
            (dataType, valueMapping) 元组
        """
        if not isinstance(syntax, dict):
            return (str(syntax) if syntax else "", [])

        # 获取基础类型
        base_type = syntax.get("type", "")

        # 检查是否有直接约束包含枚举
        constraints = syntax.get("constraints", {})
        if "enumeration" in constraints:
            enum_values = constraints["enumeration"]
            value_mapping = self._format_enumeration_json(enum_values)
            return (base_type, value_mapping)

        # 检查是否引用自定义类型（文本约定）
        if base_type in type_definitions:
            type_def = type_definitions[base_type]
            type_info = type_def.get("type", {})
            if isinstance(type_info, dict):
                inner_type = type_info.get("type", base_type)
                inner_constraints = type_info.get("constraints", {})
                if "enumeration" in inner_constraints:
                    enum_values = inner_constraints["enumeration"]
                    value_mapping = self._format_enumeration_json(enum_values)
                    return (inner_type, value_mapping)
                return (inner_type, [])

        return (base_type, []) if base_type else ("", [])

    def _format_enumeration_json(self, enum_values: dict) -> list[dict]:
        """
        将枚举值格式化为 JSON 列表。

        参数：
            enum_values: 名称 -> 值对的字典

        返回：
            包含 itemKey、itemValue、itemChinese、alarmFlag 字段的项目列表
        """
        if not enum_values:
            return []

        # sorted() 对字典项排序
        # items() 返回 (key, value) 对
        # key=lambda x: x[1] 指定按值（第二个元素）排序
        sorted_items = sorted(enum_values.items(), key=lambda x: x[1])

        # 列表推导式生成字典列表
        return [
            {"itemKey": name, "itemValue": str(value), "itemChinese": name, "alarmFlag": False}
            for name, value in sorted_items
        ]

    def to_csv(self, oids: list[dict], output_path: str) -> None:
        """
        将 OID 数据导出到 CSV 文件。

        ========== CSV 模块说明 ==========
        csv.DictWriter 可以将字典列表写入 CSV：
        - fieldnames 指定列顺序
        - extrasaction="ignore" 忽略不在 fieldnames 中的键

        参数：
            oids: OID 条目列表
            output_path: 输出 CSV 文件路径
        """
        if not oids:
            return

        fieldnames = ["对象名称", "对象中文名称", "OID值", "设备类型", "设备品牌", "告警指标", "描述", "中文描述", "数据类型", "值映射", "索引字段"]

        # with open() as f: 自动关闭文件
        # newline="" 防止 Windows 下出现空行
        # encoding="utf-8" 指定编码格式
        with open(output_path, "w", newline="", encoding="utf-8") as f:
            writer = csv.DictWriter(f, fieldnames=fieldnames, extrasaction="ignore")
            writer.writeheader()  # 写入标题行

            for oid_entry in oids:
                # copy() 创建字典副本，避免修改原数据
                row = oid_entry.copy()

                # 将列表转换为 JSON 字符串
                # json.dumps() 序列化为 JSON 字符串
                # ensure_ascii=False 保留中文字符
                if isinstance(row.get("值映射"), list) and row.get("值映射"):
                    row["值映射"] = json.dumps(row["值映射"], ensure_ascii=False)
                else:
                    row["值映射"] = ""

                if isinstance(row.get("索引字段"), list) and row.get("索引字段"):
                    row["索引字段"] = json.dumps(row["索引字段"], ensure_ascii=False)
                else:
                    row["索引字段"] = ""

                writer.writerow(row)

    def to_json(self, oids: list[dict], output_path: str) -> None:
        """
        将 OID 数据导出到 JSON 文件。

        参数：
            oids: OID 条目列表
            output_path: 输出 JSON 文件路径
        """
        with open(output_path, "w", encoding="utf-8") as f:
            # json.dump() 将对象序列化到文件
            # indent=2 美化输出，缩进 2 空格
            json.dump(oids, f, indent=2, ensure_ascii=False)


# ============================================================================
# 辅助函数
# ============================================================================
def get_mib_module_name(mib_path: str) -> str:
    """
    从 MIB 文件提取模块名称。

    参数：
        mib_path: MIB 文件路径

    返回：
        MIB 模块名称（如 "IF-MIB"）
    """
    mib_path = Path(mib_path)

    # with open() as f: 自动关闭文件
    # errors="ignore" 忽略解码错误
    with open(mib_path, "r", encoding="utf-8", errors="ignore") as f:
        content = f.read()

    # re.search() 在整个字符串中搜索模式
    # (\S+) 捕获非空白字符
    # \s+ 匹配一个或多个空白
    # ::=\s*BEGIN 匹配 ::= BEGIN（可能有空格）
    match = re.search(r'(\S+)\s+DEFINITIONS\s*::=\s*BEGIN', content)
    if match:
        return match.group(1)  # 返回第一个捕获组

    # 如果没找到，回退到文件名
    return mib_path.stem


def parse_mib_file(mib_path: str, output_dir: str = "output", use_http: bool = True) -> dict:
    """
    解析单个 MIB 文件并导出结果。

    参数：
        mib_path: MIB 文件路径
        output_dir: 输出文件目录（默认 "output"）
        use_http: 使用 HTTP 源获取缺失的依赖（默认 True）

    返回：
        解析后的 MIB 数据
    """
    mib_path = Path(mib_path)
    if not mib_path.exists():
        raise FileNotFoundError(f"MIB 文件未找到: {mib_path}")

    # 从文件内容获取 MIB 模块名
    mib_name = get_mib_module_name(str(mib_path))
    output_name = mib_path.stem

    # 创建解析器
    parser = MibParser([str(mib_path.parent)], use_http=use_http)

    # 解析 MIB
    data = parser.parse(mib_name, no_deps=False)

    if not data:
        data = parser.parse(mib_name, no_deps=True)

    if data:
        # 提取 OIDs
        oids = parser.extract_oids(data)

        # 创建输出目录
        output_path = Path(output_dir)
        output_path.mkdir(parents=True, exist_ok=True)

        # 导出为 CSV
        parser.to_csv(oids, str(output_path / f"{output_name}.csv"))

        print(f"从 {mib_name} 解析了 {len(oids)} 个 OID")
        print(f"输出: {output_path / mib_name}.csv")

    return data