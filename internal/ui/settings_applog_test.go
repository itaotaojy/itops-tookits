package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"it-ops-tookits/internal/logging"
)

// TestSelectedAppLogText 选区片段按 rune 偏移切分并保留中文，多行用换行拼接。
func TestSelectedAppLogText(t *testing.T) {
	parts := []ui.SelectedText{
		{ID: 1, Text: "中文abc", Start: 0, End: 2},
		{ID: 2, Text: "第二行日志", Start: 1, End: 5},
	}
	if got, want := selectedAppLogText(parts), "中文\n二行日志"; got != want {
		t.Fatalf("selectedAppLogText = %q，期望 %q", got, want)
	}
	if got := selectedAppLogText(nil); got != "" {
		t.Fatalf("空选区 = %q，期望空字符串", got)
	}
	// 越界偏移应安全裁剪
	parts = []ui.SelectedText{{ID: 3, Text: "短", Start: -3, End: 99}}
	if got := selectedAppLogText(parts); got != "短" {
		t.Fatalf("越界选区 = %q，期望 短", got)
	}
}

// TestAppLogCardPreview 设置页「软件运行日志」卡片渲染 itops.log 末尾内容，
// 拖动选择后自动复制到剪贴板。
func TestAppLogCardPreview(t *testing.T) {
	app, tt, _ := newTestApp(t)
	logDir := app.logsDir()
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	logBody := "2026/12/22 10:00:00 INFO first log line\n2026/12/22 10:00:01 INFO second log line\n"
	if err := os.WriteFile(filepath.Join(logDir, logging.AppLogName), []byte(logBody), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("点击设置失败: %v", err)
	}
	tt.Frame()
	// 日志卡片在设置页下方，先把外层滚动条定位到底部使其进入视口（离屏元素在离屏时不测量尺寸）。
	app.settingsScroll.Y = app.settingsScroll.MaxY
	tt.Frame()

	for _, want := range []string{"软件运行日志", "打开日志目录", "刷新日志", "first log line", "second log line"} {
		if !tt.HasText(want) {
			t.Errorf("日志卡片缺少文本 %q；实际: %v", want, tt.Texts())
		}
	}

	r1, ok := tt.Find("2026/12/22 10:00:00 INFO first log line")
	if !ok {
		t.Fatalf("未找到第一行日志文本：%v", tt.Texts())
	}
	r2, ok := tt.Find("2026/12/22 10:00:01 INFO second log line")
	if !ok {
		t.Fatalf("未找到第二行日志文本：%v", tt.Texts())
	}

	// 从第一行行首拖到第二行行首：应选中第一行及换行
	tt.Press(r1.X+1, r1.Y+r1.H/2)
	tt.Move(r2.X+1, r2.Y+r2.H/2)
	tt.Release(r2.X+1, r2.Y+r2.H/2)
	tt.Frame()

	got := tt.Clipboard()
	if !strings.HasPrefix(got, "2026/12/22 10:00:00 INFO first log line") {
		t.Fatalf("自动复制内容 = %q，期望以第一行日志开头", got)
	}
	if !tt.HasText("已复制") {
		t.Fatalf("缺少已复制提示：%v", tt.Texts())
	}

	// 刷新日志：清空后重新读取，预览仍在
	app.appLogLines = nil
	if err := tt.Click("刷新日志"); err != nil {
		t.Fatalf("点击刷新日志失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("second log line") {
		t.Errorf("刷新后日志预览未重载；实际: %v", tt.Texts())
	}
}
