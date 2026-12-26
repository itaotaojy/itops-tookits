// Package appinit 负责应用启动初始化：数据目录、数据库、项目根目录、Python 解释器解析。
package appinit

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"it-ops-tookits/internal/logging"
	"it-ops-tookits/internal/store"
)

// Core 是启动后的核心依赖集合。
type Core struct {
	Store     *store.Store
	DataDir   string // 数据目录（默认 %APPDATA%\com.whst-t.mib-parser，沿用旧客户端以便直开旧库）
	DBPath    string // 数据库文件路径
	RootDir   string // 项目根目录（含 python/ 脚本目录）
	PythonDir string // Python 脚本目录（RootDir/python）
	LogsDir   string // 软件自身运行日志目录（DataDir/logs）

	logCleanup func() // 退出时关闭日志写入器（nil 表示日志未初始化）
}

// Options 启动选项。
type Options struct {
	DataDir string // 留空用默认
	RootDir string // 留空自动探测
}

// DefaultDataDir 返回旧客户端同一数据目录，保证旧库可被直接打开。
func DefaultDataDir() string {
	if v := os.Getenv("ITOPS_DATA_DIR"); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "com.whst-t.mib-parser")
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".it-ops-tookits")
}

// Init 初始化数据目录、打开数据库、探测项目根目录。
func Init(opts Options) (*Core, error) {
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}

	// 软件自身日志（itops.log / crash.log）：初始化失败不阻断核心功能。
	logsDir := filepath.Join(dataDir, "logs")
	logCleanup, logErr := logging.Init(logsDir)
	if logErr != nil {
		fmt.Fprintln(os.Stderr, "初始化日志失败:", logErr)
	}

	dbPath := filepath.Join(dataDir, "mib_parser.db")
	st, err := store.Open(dbPath)
	if err != nil {
		if logCleanup != nil {
			logCleanup()
		}
		return nil, err
	}
	root := opts.RootDir
	if root == "" {
		root = os.Getenv("ITOPS_ROOT")
	}
	if root == "" {
		root = DetectProjectRoot()
	}
	pyDir := ""
	if root != "" {
		pyDir = filepath.Join(root, "python")
	}
	slog.Info("应用启动", "data_dir", dataDir, "root", root)
	return &Core{
		Store: st, DataDir: dataDir, DBPath: dbPath, RootDir: root, PythonDir: pyDir,
		LogsDir: logsDir, logCleanup: logCleanup,
	}, nil
}

// Close 关闭持有的资源。
func (c *Core) Close() {
	if c == nil {
		return
	}
	if c.Store != nil {
		_ = c.Store.Close()
	}
	if c.logCleanup != nil {
		c.logCleanup()
		c.logCleanup = nil
	}
}

// DetectProjectRoot 从可执行文件目录与当前工作目录逐级向上查找含 python/mib_service.py 的目录。
func DetectProjectRoot() string {
	var starts []string
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, start := range starts {
		dir := start
		for i := 0; i < 8; i++ {
			if isFile(filepath.Join(dir, "python", "mib_service.py")) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// ResolvePython 解析 Python 解释器路径，顺序：
// 设置页 python_path → 环境变量 ITOPS_PYTHON → 项目根 .venv → PATH 的 python/python3 → Windows 的 py -3 启动器。
// 每个候选都会实际执行一次版本检查（需要 Python 3.11+，新增脚本依赖标准库 tomllib）；
// Windows 上 PATH 里的 WindowsApps\python.exe 是应用商店占位别名（执行返回 9009），会被自动跳过。
func ResolvePython(st *store.Store, rootDir string) (string, error) {
	configured := ""
	if st != nil {
		configured, _ = st.GetSetting("python_path")
	}
	return ResolvePythonPath(configured, rootDir)
}

// ResolvePythonPath 不触碰数据库：配置路径由调用方在主线程取好后传入，
// 便于后台 goroutine 安全执行探测（R1：后台协程不读 Store/UI 状态）。
func ResolvePythonPath(configured, rootDir string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if fileExists(configured) || lookPathExists(configured) {
			if pythonRunnable(configured) {
				return configured, nil
			}
			return "", fmt.Errorf("设置页配置的 Python 路径不可用（无法执行或版本低于 3.11，可能是应用商店占位别名）: %s", configured)
		}
		return "", fmt.Errorf("设置页配置的 Python 路径不存在: %s", configured)
	}
	if p := strings.TrimSpace(os.Getenv("ITOPS_PYTHON")); p != "" {
		if pythonRunnable(p) {
			return p, nil
		}
	}
	if rootDir != "" {
		candidates := []string{filepath.Join(rootDir, ".venv", "Scripts", "python.exe"), filepath.Join(rootDir, ".venv", "bin", "python3")}
		for _, c := range candidates {
			if fileExists(c) && pythonRunnable(c) {
				return c, nil
			}
		}
	}
	for _, name := range []string{"python", "python3"} {
		if p, err := exec.LookPath(name); err == nil && pythonRunnable(p) {
			return p, nil
		}
	}
	if p := pythonFromPyLauncher(); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("未找到可用的 Python 解释器（需要 Python 3.11+）：请安装 Python，或在「设置 → Python 运行环境」填写 python.exe 的完整路径")
}

// pythonVersionCheck 用于探测解释器是否真的可执行且版本 >= 3.11（tomllib 所需）。
const pythonVersionCheck = "import sys; raise SystemExit(0 if sys.version_info >= (3, 11) else 3)"

// pythonRunnable 实际执行一次版本检查来判断解释器可用（排除 Windows 应用商店占位别名 9009）。
func pythonRunnable(p string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, p, "-c", pythonVersionCheck).Run()
	return err == nil
}

// pythonFromPyLauncher 在 Windows 上通过 py 启动器找到真实解释器路径（py -3 -c "import sys;print(sys.executable)"）。
func pythonFromPyLauncher() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "py", "-3", "-c", "import sys; print(sys.executable)").Output()
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(out))
	if p != "" && fileExists(p) && pythonRunnable(p) {
		return p
	}
	return ""
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func lookPathExists(p string) bool {
	_, err := exec.LookPath(p)
	return err == nil
}

// ScriptPath 返回 python 目录下某脚本的完整路径。
func (c *Core) ScriptPath(name string) string {
	if c.PythonDir == "" {
		return ""
	}
	return filepath.Join(c.PythonDir, name)
}
