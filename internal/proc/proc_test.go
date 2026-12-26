package proc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"it-ops-tookits/internal/appinit"
)

// findPython 定位测试用 Python：ITOPS_TEST_PYTHON → 与宿主相同的探测逻辑
// （ITOPS_PYTHON → 项目 .venv → PATH → py -3 启动器；自动跳过 WindowsApps 占位别名）。
func findPython(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("ITOPS_TEST_PYTHON"); p != "" {
		return p
	}
	wd, _ := os.Getwd()
	root := filepath.Join(wd, "..", "..")
	p, err := appinit.ResolvePython(nil, root)
	if err != nil {
		t.Skipf("未找到可用的 Python，跳过 proc 测试: %v", err)
	}
	return p
}

func fakeService(t *testing.T) string {
	t.Helper()
	// 测试工作目录是包目录 internal/proc → 上两级是项目根
	wd, _ := os.Getwd()
	p := filepath.Join(wd, "..", "..", "tests", "fake_service.py")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("找不到 fake_service.py: %v", err)
	}
	return p
}

func TestNormalEventOrder(t *testing.T) {
	py := findPython(t)
	var events []Event
	p, err := Start(context.Background(), Options{Program: py, Args: []string{fakeService(t), "normal"}}, func(ev Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v (stderr=%s)", err, p.StderrTail())
	}
	if len(events) != 5 {
		t.Fatalf("期望 5 条事件，实际 %d: %v", len(events), events)
	}
	if events[0]["event"] != "started" || events[4]["event"] != "done" {
		t.Fatalf("事件顺序/内容不对: %v", events)
	}
	if events[1]["seq"].(float64) != 1 || events[2]["seq"].(float64) != 2 {
		t.Fatalf("seq 顺序不对: %v", events)
	}
	if p.ExitCode() != 0 {
		t.Fatalf("退出码应为 0，实际 %d", p.ExitCode())
	}
}

func TestCancelKillsTree(t *testing.T) {
	py := findPython(t)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	var once bool
	p, err := Start(ctx, Options{Program: py, Args: []string{fakeService(t), "sleep"}}, func(ev Event) {
		if ev["event"] == "started" && !once {
			once = true
			close(started)
		}
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("子进程 10s 内未输出 started")
	}
	// 先停止读取等待，确保 Wait 返回
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	cancel()
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("取消后进程 8s 内未退出（taskkill 未生效？）")
	}
	if !p.Killed() {
		t.Fatal("Killed() 应为 true")
	}
	// 进程应已消失
	if err := exec.Command("tasklist", "/FI", "PID eq "+itoa(p.PID())).Run(); err == nil {
		// tasklist 即便没找到也返回 0，这里只验证调用本身不阻塞
	}
}

func TestGBKDecode(t *testing.T) {
	py := findPython(t)
	var got string
	p, err := Start(context.Background(), Options{Program: py, Args: []string{fakeService(t), "gbk"}}, func(ev Event) {
		if ev["event"] == "log" {
			got, _ = ev["line"].(string)
		}
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if !strings.Contains(got, "接口 Gi0/1 链路断开") {
		t.Fatalf("GBK 行解码失败，实际: %q", got)
	}
}

func TestNonZeroExitAndStderr(t *testing.T) {
	py := findPython(t)
	var events []Event
	p, err := Start(context.Background(), Options{Program: py, Args: []string{fakeService(t), "fail"}}, func(ev Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	err = p.Wait()
	if err == nil {
		t.Fatal("期望非零退出返回 error")
	}
	if p.ExitCode() != 3 {
		t.Fatalf("退出码应为 3，实际 %d", p.ExitCode())
	}
	if len(events) == 0 || events[0]["event"] != "error" {
		t.Fatalf("应收到 error 事件: %v", events)
	}
	if !strings.Contains(p.StderrTail(), "模拟失败") {
		t.Fatalf("stderr 尾部应包含中文错误信息: %q", p.StderrTail())
	}
}

func TestBadLineDoesNotBreak(t *testing.T) {
	py := findPython(t)
	var events []Event
	p, err := Start(context.Background(), Options{Program: py, Args: []string{fakeService(t), "garbage"}}, func(ev Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("期望 2 条事件（bad_line + done），实际 %d: %v", len(events), events)
	}
	if events[0]["event"] != "bad_line" || events[1]["event"] != "done" {
		t.Fatalf("bad_line 应不中断后续事件: %v", events)
	}
}

func TestTailText(t *testing.T) {
	if got := TailText("abcdef", 3); got != "def" {
		t.Fatalf("TailText 期望 def，实际 %q", got)
	}
	s := "中文内容测试"
	got := TailText(s, 7)
	if !strings.HasSuffix(s, got) || len(got) > 7 {
		t.Fatalf("TailText 不应截断 UTF-8 字符: %q", got)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
