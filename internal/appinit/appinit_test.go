package appinit

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"it-ops-tookits/internal/store"
)

// projectRoot 测试工作目录是包目录 internal/appinit → 上两级为项目根。
func projectRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wd, "..", "..")
}

// TestResolvePythonPrefersProjectVenv 项目根存在 .venv 时应优先选中它（且真实可执行、版本 >= 3.11）。
func TestResolvePythonPrefersProjectVenv(t *testing.T) {
	root := projectRoot(t)
	venv := filepath.Join(root, ".venv", "Scripts", "python.exe")
	if runtime.GOOS != "windows" {
		venv = filepath.Join(root, ".venv", "bin", "python3")
	}
	if _, err := os.Stat(venv); err != nil {
		t.Skipf("项目根没有 .venv，跳过: %v", err)
	}
	t.Setenv("ITOPS_PYTHON", "")
	got, err := ResolvePython(nil, root)
	if err != nil {
		t.Fatalf("ResolvePython 失败: %v", err)
	}
	if !strings.EqualFold(got, venv) {
		t.Fatalf("应优先使用项目 .venv：期望 %s，实际 %s", venv, got)
	}
}

// TestResolvePythonRejectsUnusableConfiguredPath 设置页配置的路径不可执行时应返回可读错误，
// 而不是把 9009 占位别名真正拿去跑脚本。
func TestResolvePythonRejectsUnusableConfiguredPath(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	dir := t.TempDir()
	var fake string
	if runtime.GOOS == "windows" {
		fake = filepath.Join(dir, "fake-python.cmd")
		if err := os.WriteFile(fake, []byte("@exit /b 9009\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		fake = filepath.Join(dir, "fake-python")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting("python_path", fake); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolvePython(st, ""); err == nil || !strings.Contains(err.Error(), "不可用") {
		t.Fatalf("不可执行的 python_path 应报「不可用」，得到: %v", err)
	}

	// 不存在的路径保持原提示
	if err := st.SetSetting("python_path", filepath.Join(dir, "no-such-python.exe")); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolvePython(st, ""); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在的 python_path 应报「不存在」，得到: %v", err)
	}
}

// TestEnvOverrideWinsOverVenv ITOPS_PYTHON 指向可用解释器时应优先于项目 .venv。
func TestEnvOverrideWinsOverVenv(t *testing.T) {
	root := projectRoot(t)
	real, err := ResolvePython(nil, root)
	if err != nil {
		t.Skipf("本机找不到可用 Python，跳过: %v", err)
	}
	t.Setenv("ITOPS_PYTHON", real)
	got, err := ResolvePython(nil, root)
	if err != nil || got != real {
		t.Fatalf("ITOPS_PYTHON 应生效：期望 %s，实际 %s（err=%v）", real, got, err)
	}
}

// TestPythonRunnableRejectsMissing pythonRunnable 对不存在的程序返回 false。
func TestPythonRunnableRejectsMissing(t *testing.T) {
	if pythonRunnable(filepath.Join(t.TempDir(), "definitely-not-python.exe")) {
		t.Fatal("不存在的程序不应判定为可用")
	}
}
