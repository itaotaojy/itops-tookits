// Package proc 是通用子进程引擎：spawn、stdout 逐行读取、NDJSON 解码、
// 取消（Windows 下 taskkill /T /F 杀进程树）、stderr 尾部收集、GBK→UTF-8 解码。
//
// 契约对应（见设计文档 §0.2）：
//
//	C1 宿主 spawn python <脚本> --config-json <tmp> --ndjson
//	C3 Python 侧逐行 emit NDJSON 并 flush
//	C6 宿主停止 = taskkill /T /F /PID <pid>
//	C8 单条数据失败不中断批次（bad_line 事件）
package proc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Event 一条已解析的 JSON 事件（保留数字为 float64，与 encoding/json 默认一致）。
type Event = map[string]any

// Options 子进程启动参数。
type Options struct {
	Program   string
	Args      []string
	Dir       string
	Env       []string // 追加到 os.Environ() 之后
	TailLines int      // stderr 尾部保留行数（默认 200）
}

// Proc 一个已启动的子进程句柄。
type Proc struct {
	cmd     *exec.Cmd
	pid     int
	opts    Options
	stdin   io.WriteCloser
	writeMu sync.Mutex

	readers sync.WaitGroup

	mu        sync.Mutex
	stderr    []string
	killed    bool
	exited    bool
	exit      int
	waitErr   error
	done      chan struct{}
	closeOnce sync.Once
}

// Start 启动子进程。stdout 逐行交给 onEvent（JSON 解析失败的行转成 bad_line 事件，不中断）。
// ctx 取消时自动杀进程树。
func Start(ctx context.Context, opts Options, onEvent func(Event)) (*Proc, error) {
	if strings.TrimSpace(opts.Program) == "" {
		return nil, errors.New("子进程程序路径为空")
	}
	cmd := exec.Command(opts.Program, opts.Args...)
	cmd.Dir = opts.Dir
	if len(opts.Env) > 0 {
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdout 管道失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stderr 管道失败: %w", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdin 管道失败: %w", err)
	}
	configureCmd(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动子进程失败: %w", err)
	}
	tail := opts.TailLines
	if tail <= 0 {
		tail = 200
	}
	p := &Proc{cmd: cmd, pid: cmd.Process.Pid, opts: opts, stdin: stdin, done: make(chan struct{})}

	p.readers.Add(2)
	go func() {
		defer p.readers.Done()
		p.readStdout(stdout, onEvent)
	}()
	go func() {
		defer p.readers.Done()
		p.readStderr(stderr, tail)
	}()
	// ctx 取消 → 杀进程树；进程正常退出 → 退出监听。
	go func() {
		select {
		case <-ctx.Done():
			_ = p.Stop()
		case <-p.done:
		}
	}()
	return p, nil
}

func (p *Proc) readStdout(r io.Reader, onEvent func(Event)) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			s := decodeLine(line)
			if strings.TrimSpace(s) != "" {
				ev := Event{}
				if jerr := json.Unmarshal([]byte(s), &ev); jerr != nil {
					ev = Event{"event": "bad_line", "raw": s}
				}
				if onEvent != nil {
					onEvent(ev)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *Proc) readStderr(r io.Reader, tail int) {
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			s := decodeLine(line)
			if strings.TrimSpace(s) != "" {
				p.mu.Lock()
				p.stderr = append(p.stderr, s)
				if len(p.stderr) > tail {
					p.stderr = p.stderr[len(p.stderr)-tail:]
				}
				p.mu.Unlock()
			}
		}
		if err != nil {
			return
		}
	}
}

// Wait 等待进程结束并回收资源。必须在读取完全部事件后调用（或在其后读取 StderrTail）。
func (p *Proc) Wait() error {
	p.readers.Wait()
	err := p.cmd.Wait()
	p.closeOnce.Do(func() { close(p.done) })
	p.mu.Lock()
	p.exited = true
	p.waitErr = err
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			p.exit = ee.ExitCode()
		} else {
			p.exit = -1
		}
	} else {
		p.exit = 0
	}
	p.mu.Unlock()
	return err
}

// Stop 强杀进程树（Windows: taskkill /T /F；其他平台 kill 进程组）。可重复调用。
func (p *Proc) Stop() error {
	p.mu.Lock()
	if p.exited || p.killed {
		p.mu.Unlock()
		return nil
	}
	p.killed = true
	p.mu.Unlock()
	return killTree(p.pid)
}

// SendJSON 向子进程 stdin 写入一行 JSON（插件 stdio-jsonrpc 协议用）。
func (p *Proc) SendJSON(v any) error {
	if p.stdin == nil {
		return errors.New("子进程 stdin 不可用")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

// CloseStdin 关闭子进程 stdin（通知插件退出）。
func (p *Proc) CloseStdin() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
}

// PID 返回子进程 PID。
func (p *Proc) PID() int { return p.pid }

// Killed 返回是否被 Stop 杀过（用于区分「取消」与「自然失败」）。
func (p *Proc) Killed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.killed
}

// ExitCode 返回退出码（-1 表示未知/被信号终止）。
func (p *Proc) ExitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exit
}

// StderrTail 返回 stderr 末尾若干行（拼接为文本）。
func (p *Proc) StderrTail() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.stderr, "\n")
}

// TailText 截取文本末尾最多 max 字节（用于错误信息里的 stderr 摘要）。
func TailText(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	// 避免截断在多字节 UTF-8 中间
	cut := len(s) - max
	for cut < len(s) && (s[cut]&0xC0) == 0x80 {
		cut++
	}
	return s[cut:]
}
