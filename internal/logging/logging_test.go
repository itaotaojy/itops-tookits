package logging

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestInitWritesAppLog 初始化后 slog 记录写入当天 itops.log，且包含消息与字段。
func TestInitWritesAppLog(t *testing.T) {
	dir := t.TempDir()
	cleanup, err := Init(dir)
	if err != nil {
		t.Fatalf("Init 失败: %v", err)
	}
	defer cleanup()

	slog.Info("init-test-marker", "k", "v")

	data, err := os.ReadFile(filepath.Join(dir, AppLogName))
	if err != nil {
		t.Fatalf("读取应用日志失败: %v", err)
	}
	out := string(data)
	if !strings.Contains(out, "init-test-marker") || !strings.Contains(out, "k=v") {
		t.Fatalf("日志文件缺少记录或字段: %q", out)
	}
}

// TestCleanupExpiredArchives 只删除超过保留天数的归档应用日志，保留当天日志与近期归档。
func TestCleanupExpiredArchives(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	old := filepath.Join(dir, AppLogName+".2026-01-01")
	recent := filepath.Join(dir, AppLogName+".2026-12-20")
	active := filepath.Join(dir, AppLogName)
	for _, f := range []string{old, recent, active} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, now.Add(-4*24*time.Hour), now.Add(-4*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(recent, now.Add(-24*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	removed := cleanupExpired(dir, AppLogRetentionDays, now)
	if removed != 1 {
		t.Errorf("removed = %d，期望删除 1 个过期归档", removed)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("过期归档日志未被删除")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Error("近期归档日志被误删")
	}
	if _, err := os.Stat(active); err != nil {
		t.Error("当天正在写入的 itops.log 被误删")
	}
}

// TestSetLevel 合法级别切换返回 true，非法级别返回 false。
func TestSetLevel(t *testing.T) {
	dir := t.TempDir()
	cleanup, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	if !SetLevel("warn") {
		t.Error("切换到 warn 应返回 true")
	}
	if SetLevel("bogus-level") {
		t.Error("非法级别应返回 false")
	}
}
