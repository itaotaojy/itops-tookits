// Package plugin 实现 IT Ops Toolkit 的插件系统：
// plugin.yaml 清单校验 + stdio NDJSON JSON-RPC 运行时 + 本地目录安装/启停/卸载 + lock 文件。
//
// 协议 v1（与 deploy-toolkit-go/internal/plugin 同思路，裁剪为工具型插件）：
//
//	宿主→插件  {"jsonrpc":"2.0","id":1,"method":"descriptor"}
//	          {"jsonrpc":"2.0","id":2,"method":"invoke","params":{"action":"run","args":{...}}}
//	          {"jsonrpc":"2.0","method":"stop","params":{"action":"run"}}
//	插件→宿主  {"jsonrpc":"2.0","id":1,"result":{...descriptor...}}
//	          {"jsonrpc":"2.0","method":"log","params":{"level":"info","line":"..."}}
//	          {"jsonrpc":"2.0","method":"table","params":{"cols":[...],"rows":[[...]]}}
//	          {"jsonrpc":"2.0","method":"progress","params":{"cur":1,"total":10}}
//	          {"jsonrpc":"2.0","id":2,"result":{"ok":true}}   或   {"jsonrpc":"2.0","id":2,"error":{"message":"..."}}
package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// 常量：协议版本与权限白名单。
const (
	APIVersion      = "itops.plugin/v1"
	KindTool        = "tool"
	RuntimeStdioRPC = "stdio-jsonrpc"
	ProtocolVersion = 1
)

// AllowedPermissions 权限白名单。
var AllowedPermissions = map[string]bool{
	"exec": true, "network": true, "fs-read": true, "fs-write": true,
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}$`)
var semverRe = regexp.MustCompile(`^\d+\.\d+\.\d+([\-+].+)?$`)

// Manifest 是 plugin.yaml 的结构。
type Manifest struct {
	APIVersion      string            `yaml:"apiVersion" json:"apiVersion"`
	Kind            string            `yaml:"kind" json:"kind"`
	Name            string            `yaml:"name" json:"name"`
	Version         string            `yaml:"version" json:"version"`
	Description     string            `yaml:"description" json:"description"`
	Entrypoint      map[string]string `yaml:"entrypoint" json:"entrypoint"`
	Runtime         string            `yaml:"runtime" json:"runtime"`
	ProtocolVersion int               `yaml:"protocolVersion" json:"protocolVersion"`
	Permissions     []string          `yaml:"permissions" json:"permissions"`
}

// PlatformKey 返回当前平台的入口键（如 windows-amd64）。
func PlatformKey() string { return runtime.GOOS + "-" + runtime.GOARCH }

// LoadManifest 读取并校验插件目录下的 plugin.yaml。
func LoadManifest(dir string) (*Manifest, error) {
	p := filepath.Join(dir, "plugin.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("读取 plugin.yaml 失败: %w", err)
	}
	var m Manifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("解析 plugin.yaml 失败: %w", err)
	}
	if err := Validate(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate 校验清单字段（name 正则、semver、runtime、entrypoint、permissions）。
func Validate(m *Manifest) error {
	if m.APIVersion != APIVersion {
		return fmt.Errorf("apiVersion 必须为 %q（实际 %q）", APIVersion, m.APIVersion)
	}
	if m.Kind != KindTool {
		return fmt.Errorf("kind 必须为 %q（实际 %q）", KindTool, m.Kind)
	}
	if !nameRe.MatchString(m.Name) {
		return fmt.Errorf("name 非法（需匹配 ^[a-z][a-z0-9-]{1,38}$）: %q", m.Name)
	}
	if !semverRe.MatchString(m.Version) {
		return fmt.Errorf("version 非法（需 semver，如 0.1.0）: %q", m.Version)
	}
	if len([]rune(m.Description)) > 120 {
		return fmt.Errorf("description 超过 120 字")
	}
	if m.Runtime != "" && m.Runtime != RuntimeStdioRPC {
		return fmt.Errorf("runtime 仅支持 %q（实际 %q）", RuntimeStdioRPC, m.Runtime)
	}
	if m.ProtocolVersion == 0 {
		m.ProtocolVersion = ProtocolVersion
	}
	if m.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("protocolVersion 仅支持 %d（实际 %d）", ProtocolVersion, m.ProtocolVersion)
	}
	if len(m.Entrypoint) == 0 {
		return fmt.Errorf("缺少 entrypoint")
	}
	for k, v := range m.Entrypoint {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("entrypoint[%s] 为空", k)
		}
		// 禁止路径穿越 / 绝对路径（兼容判断 Windows 盘符与 / 开头）
		if filepath.IsAbs(v) || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "\\") ||
			strings.Contains(v, ":") || strings.Contains(v, "..") {
			return fmt.Errorf("entrypoint[%s] 必须是插件目录内的相对路径: %q", k, v)
		}
	}
	hasPlatform := false
	for k := range m.Entrypoint {
		if k == PlatformKey() {
			hasPlatform = true
			break
		}
	}
	if !hasPlatform {
		return fmt.Errorf("entrypoint 缺少当前平台键 %q", PlatformKey())
	}
	for _, p := range m.Permissions {
		if !AllowedPermissions[p] {
			return fmt.Errorf("未知权限 %q（允许: exec/network/fs-read/fs-write）", p)
		}
	}
	return nil
}

// EntrypointFor 返回当前平台的可执行文件绝对路径。
func (m *Manifest) EntrypointFor(dir string) (string, error) {
	rel, ok := m.Entrypoint[PlatformKey()]
	if !ok {
		return "", fmt.Errorf("清单没有平台 %s 的 entrypoint", PlatformKey())
	}
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if _, err := os.Stat(abs); err != nil {
		return "", fmt.Errorf("插件入口不存在: %s", abs)
	}
	return abs, nil
}
