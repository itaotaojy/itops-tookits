<#
.SYNOPSIS
  IT Ops Toolkit 一键打包脚本（Go + MyGo）：go vet/test -> 交叉编译多平台 -> 收集 dist -> 压缩 zip。

.USAGE
  .\package.ps1                  # 默认：go vet + 单测 + 构建 Windows x64 / Linux amd64 / Linux arm64 + 分别打 zip
  .\package.ps1 -SkipTests       # 跳过 vet/单测（只构建打包）
  .\package.ps1 -SkipBuild       # 跳过构建，复用 build\ 与 examples\ping-batch\bin\ 现有产物打包
  .\package.ps1 -NoZip           # 只整理 dist 目录，不生成 zip
  .\package.ps1 -NoOpen          # 结束后不自动打开 dist 文件夹
  .\package.ps1 -DryRun          # 只打印将要执行的命令与收集项
  .\package.ps1 -Help            # 显示中文帮助
  package.bat [参数]              # 双击或命令行入口（优先 pwsh，退回到 Windows PowerShell）

.NOTES
  - 脚本以 UTF-8 with BOM 保存，Windows PowerShell 5.1 与 PowerShell 7 均可正确读取中文。
  - Go 工具链查找顺序：$env:GOEXE -> $env:GOROOT\bin\go.exe -> D:\code_de\go\bin\go.exe -> PATH 的 go。
  - 未设置 GOPATH / GOPROXY / GOTOOLCHAIN 时补本机默认值：D:\code\go、GOPROXY=off（离线，依赖已在本地模块缓存）、GOTOOLCHAIN=auto。
  - CGO_ENABLED=0：依赖均为纯 Go（modernc sqlite / purego），交叉编译无需 C 工具链。
  - 每平台产物：主程序（GUI）+ syslog-recv（无头命令行接收验证器）+ ping-batch 示例插件。
  - 版本号读取自 mygo.json。
#>
[CmdletBinding()]
param(
  [switch]$SkipBuild,
  [switch]$SkipTests,
  [switch]$NoZip,
  [switch]$NoOpen,
  [switch]$DryRun,
  [switch]$Help
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'   # Compress-Archive 提速

function Info { param($m) Write-Host "[*] $m" -ForegroundColor Cyan }
function Ok   { param($m) Write-Host "[+] $m" -ForegroundColor Green }
function Warn { param($m) Write-Host "[!] $m" -ForegroundColor Yellow }
function Fail { param($m) Write-Host "[x] $m" -ForegroundColor Red; exit 1 }

# ---------------------------------------------------------------- 帮助
if ($Help) {
  Write-Host @'
IT Ops Toolkit 打包脚本

用法：
  .\package.ps1                构建 + 校验 + 收集 dist + 生成各平台 zip
  .\package.bat                同上（批处理入口，优先使用 pwsh）

选项：
  -SkipTests     跳过 go vet 与 go test ./...
  -SkipBuild     跳过构建，复用 build\ 与 examples\ping-batch\bin\ 现有产物
  -NoZip         只整理 dist 目录，不生成压缩包
  -NoOpen        结束后不自动打开 dist 文件夹
  -DryRun        只打印将执行的命令与收集项，不实际构建/写文件
  -Help          显示本帮助

构建目标（GOOS/GOARCH）：
  windows/amd64  -> it-ops-tookits.exe（GUI）+ syslog-recv.exe + ping-batch.exe
  linux/amd64    -> it-ops-tookits-linux-amd64 + syslog-recv-linux-amd64 + ping-batch-linux-amd64
  linux/arm64    -> it-ops-tookits-linux-arm64 + syslog-recv-linux-arm64 + ping-batch-linux-arm64

产物：
  build\<主程序> / build\<CLI> / examples\ping-batch\bin\<插件>
  dist\it-ops-tookits\                          Windows 发布目录
  dist\it-ops-tookits-linux-amd64\              Linux amd64 发布目录
  dist\it-ops-tookits-linux-arm64\              Linux arm64 发布目录
  dist\it-ops-tookits-v<版本>-<平台>.zip        各平台压缩包
'@ | Write-Host
  exit 0
}

$Root = $PSScriptRoot
Set-Location -LiteralPath $Root
$sw = [Diagnostics.Stopwatch]::StartNew()

# ---------------------------------------------------------------- 0. Go 工具链与环境
function Resolve-GoExe {
  if ($env:GOEXE -and (Test-Path -LiteralPath $env:GOEXE)) { return $env:GOEXE }
  if (-not $env:GOROOT -and (Test-Path -LiteralPath 'D:\code_de\go\bin\go.exe')) {
    $env:GOROOT = 'D:\code_de\go'
  }
  if ($env:GOROOT) {
    $cand = Join-Path $env:GOROOT 'bin\go.exe'
    if (Test-Path -LiteralPath $cand) { return $cand }
  }
  $cmd = Get-Command go -ErrorAction SilentlyContinue
  if ($cmd) {
    if ($cmd.Path) { return $cmd.Path }
    return $cmd.Definition
  }
  Fail '找不到 go 可执行文件：请设置 GOROOT / GOEXE，或将 go 加入 PATH'
}

$GoExe = Resolve-GoExe
if (-not $env:GOPATH -and (Test-Path -LiteralPath 'D:\code\go')) { $env:GOPATH = 'D:\code\go' }
if (-not $env:GOPROXY) { $env:GOPROXY = 'off' }
if (-not $env:GOTOOLCHAIN) { $env:GOTOOLCHAIN = 'auto' }
Info "Go: $GoExe"

# 执行 go 命令（输出直通终端；失败即终止脚本）
function Invoke-Go {
  param([string[]]$GoArgs, [string]$What)
  $cmdText = "go " + ($GoArgs -join ' ')
  if ($DryRun) { Info "[DryRun] $cmdText"; return }
  Info $cmdText
  $eap = $ErrorActionPreference
  $ErrorActionPreference = 'Continue'   # go 的编译错误写 stderr，不让其抛异常
  & $GoExe @GoArgs
  $ec = $LASTEXITCODE
  $ErrorActionPreference = $eap
  if ($ec -ne 0) { Fail "$What 失败 (exit $ec)" }
}

# 递归拷贝目录（按目录名排除；跳过空目录）
function Copy-Tree {
  param(
    [Parameter(Mandatory = $true)][string]$From,
    [Parameter(Mandatory = $true)][string]$To,
    [string[]]$ExcludeDirs = @()
  )
  if (-not (Test-Path -LiteralPath $From)) { return }
  New-Item -ItemType Directory -Force -Path $To | Out-Null
  Get-ChildItem -LiteralPath $From -Force | ForEach-Object {
    if ($_.PSIsContainer) {
      if ($ExcludeDirs -contains $_.Name) { return }
      Copy-Tree -From $_.FullName -To (Join-Path $To $_.Name) -ExcludeDirs $ExcludeDirs
    } else {
      Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $To $_.Name) -Force
    }
  }
}

# ---------------------------------------------------------------- 1. 版本与目标矩阵
$metaPath = Join-Path $Root 'mygo.json'
if (-not (Test-Path -LiteralPath $metaPath)) { Fail '找不到 mygo.json，无法读取版本号' }
$meta = Get-Content -LiteralPath $metaPath -Raw | ConvertFrom-Json
$Version = [string]$meta.version
if (-not $Version) { Fail 'mygo.json 里找不到 version 字段' }

$BuildDir = Join-Path $Root 'build'
$DistDir  = Join-Path $Root 'dist'

# 构建/打包目标矩阵。GuiApp/CLIApp/PluginApp 为 main 包路径。
$Targets = @(
  [ordered]@{
    Key='windows-x64'; GOOS='windows'; GOARCH='amd64'
    Gui='it-ops-tookits.exe'; Cli='syslog-recv.exe'; Plugin='ping-batch.exe'
    Stage='dist\it-ops-tookits'
    Zip="it-ops-tookits-v$Version-windows-x64.zip"
    GuiLdflags='-s -w -H windowsgui'
  },
  [ordered]@{
    Key='linux-amd64'; GOOS='linux'; GOARCH='amd64'
    Gui='it-ops-tookits-linux-amd64'; Cli='syslog-recv-linux-amd64'; Plugin='ping-batch-linux-amd64'
    Stage='dist\it-ops-tookits-linux-amd64'
    Zip="it-ops-tookits-v$Version-linux-amd64.zip"
    GuiLdflags='-s -w'
  },
  [ordered]@{
    Key='linux-arm64'; GOOS='linux'; GOARCH='arm64'
    Gui='it-ops-tookits-linux-arm64'; Cli='syslog-recv-linux-arm64'; Plugin='ping-batch-linux-arm64'
    Stage='dist\it-ops-tookits-linux-arm64'
    Zip="it-ops-tookits-v$Version-linux-arm64.zip"
    GuiLdflags='-s -w'
  }
)
Ok "Version: v$Version  目标: $($Targets.Key -join ', ')"

# 必要源目录检查（缺了直接报错，避免打出一个跑不起来的包）
foreach ($need in @('python\mib_service.py', 'python\ipmi_parse.py', 'python\ipmi_mock.py', 'examples\ping-batch\plugin.yaml')) {
  if (-not (Test-Path -LiteralPath (Join-Path $Root $need))) { Fail "缺少必要文件：$need" }
}

# 各目标产物完整路径
function Target-Gui($t)   { Join-Path $BuildDir $t.Gui }
function Target-Cli($t)   { Join-Path $BuildDir $t.Cli }
function Target-Plugin($t){ Join-Path $Root ("examples\ping-batch\bin\" + $t.Plugin) }

# ---------------------------------------------------------------- 2. 校验与构建
if ($SkipBuild) {
  Warn '跳过构建 (-SkipBuild)，复用 build\ 与 examples\ping-batch\bin\ 现有产物'
} else {
  if ($SkipTests) {
    Warn '跳过 go vet / go test (-SkipTests)'
  } else {
    Invoke-Go -GoArgs @('vet', './...') -What 'go vet'
    Invoke-Go -GoArgs @('test', './...') -What 'go test'
  }
  if (-not $DryRun) {
    New-Item -ItemType Directory -Force -Path $BuildDir | Out-Null
    New-Item -ItemType Directory -Force -Path (Join-Path $Root 'examples\ping-batch\bin') | Out-Null
  }
  $oldCgo = $env:CGO_ENABLED
  $oldGoos = $env:GOOS
  $oldGoarch = $env:GOARCH
  $env:CGO_ENABLED = '0'   # 依赖均为纯 Go，无需 C 工具链
  try {
    foreach ($t in $Targets) {
      $env:GOOS = $t.GOOS
      $env:GOARCH = $t.GOARCH
      Info "== 构建 $($t.Key) ($($t.GOOS)/$($t.GOARCH)) =="
      # 主程序 GUI
      Invoke-Go -GoArgs @('build', '-trimpath', '-ldflags', $t.GuiLdflags, '-o', (Target-Gui $t), './cmd/toolbox') -What "构建主程序($($t.Key))"
      # 无头 CLI 接收验证器
      Invoke-Go -GoArgs @('build', '-trimpath', '-ldflags', '-s -w', '-o', (Target-Cli $t), './cmd/syslog-recv') -What "构建 CLI($($t.Key))"
      # 示例插件
      Invoke-Go -GoArgs @('build', '-trimpath', '-ldflags', '-s -w', '-o', (Target-Plugin $t), './cmd/demo-ping') -What "构建示例插件($($t.Key))"
    }
  } finally {
    $env:CGO_ENABLED = $oldCgo
    $env:GOOS = $oldGoos
    $env:GOARCH = $oldGoarch
  }
  Ok '构建完成'
}

if (-not $DryRun) {
  foreach ($t in $Targets) {
    foreach ($p in @((Target-Gui $t), (Target-Cli $t), (Target-Plugin $t))) {
      if (-not (Test-Path -LiteralPath $p)) { Fail "找不到产物：$p（去掉 -SkipBuild 重新构建）" }
    }
  }
}

# ---------------------------------------------------------------- 3. 收集产物到各发布目录
function Stage-Target($t) {
  $stage = Join-Path $Root $t.Stage
  if ($DryRun) {
    Info "DryRun: 将收集 $($t.Gui) + $($t.Cli) + examples\ping-batch($($t.Plugin)) + python\ + docs\ + README.md + plugins\ 到 $stage"
    return
  }
  # 目标目录被占用（例如正在运行包里的 exe）时给出可读提示
  if (Test-Path -LiteralPath $stage) {
    try {
      Remove-Item -LiteralPath $stage -Recurse -Force
    } catch {
      Fail "无法清理 $stage（可能程序正在运行，或目录被资源管理器/杀毒软件占用），请关闭后重试。$($_.Exception.Message)"
    }
  }
  New-Item -ItemType Directory -Force -Path $stage | Out-Null

  # 3.1 主程序（GUI）
  Copy-Item -LiteralPath (Target-Gui $t) -Destination (Join-Path $stage $t.Gui)
  # 3.2 无头 CLI 接收验证器
  Copy-Item -LiteralPath (Target-Cli $t) -Destination (Join-Path $stage $t.Cli)

  # 3.3 Python 后台脚本（排除测试、缓存、虚拟环境）
  Copy-Tree -From (Join-Path $Root 'python') -To (Join-Path $stage 'python') -ExcludeDirs @('tests', '__pycache__', '.venv', '.pytest_cache')

  # 3.4 示例插件：plugin.yaml + 仅当前平台的插件二进制（不带其它架构的 bin）
  $pluginDir = Join-Path $stage 'examples\ping-batch'
  $pluginBin = Join-Path $pluginDir 'bin'
  New-Item -ItemType Directory -Force -Path $pluginBin | Out-Null
  Copy-Item -LiteralPath (Join-Path $Root 'examples\ping-batch\plugin.yaml') -Destination (Join-Path $pluginDir 'plugin.yaml')
  Copy-Item -LiteralPath (Target-Plugin $t) -Destination (Join-Path $pluginBin $t.Plugin)

  # 3.5 文档 / 图标 / README（图标仅 Windows 携带）
  Copy-Tree -From (Join-Path $Root 'docs') -To (Join-Path $stage 'docs')
  if ($t.GOOS -eq 'windows' -and (Test-Path -LiteralPath (Join-Path $Root 'assets\icon.ico'))) {
    New-Item -ItemType Directory -Force -Path (Join-Path $stage 'assets') | Out-Null
    Copy-Item -LiteralPath (Join-Path $Root 'assets\icon.ico') -Destination (Join-Path $stage 'assets\icon.ico')
  }
  $readme = Join-Path $Root 'README.md'
  if (Test-Path -LiteralPath $readme) { Copy-Item -LiteralPath $readme -Destination $stage }

  # 3.6 运行时插件目录（空目录 + 说明）
  $stagePlugins = Join-Path $stage 'plugins'
  New-Item -ItemType Directory -Force -Path $stagePlugins | Out-Null
  $note = "此目录为 IT Ops Toolkit 的运行时插件目录，请勿手工编辑其中的 plugins.lock.yaml。`r`n安装插件：在程序「设置 -> 插件管理」输入插件源目录（含 plugin.yaml，例如 examples\ping-batch），点击「安装并启用」。`r`n插件开发说明见 docs\plugin-development.md。`r`n"
  [IO.File]::WriteAllText((Join-Path $stagePlugins 'README.txt'), $note, (New-Object System.Text.UTF8Encoding($false)))

  Ok "产物已收集：$stage"
}

foreach ($t in $Targets) { Stage-Target $t }

# ---------------------------------------------------------------- 4. 打压缩包
foreach ($t in $Targets) {
  $zipPath = Join-Path $DistDir $t.Zip
  $stage = Join-Path $Root $t.Stage
  if ($NoZip) {
    Warn "跳过打压缩包 (-NoZip)：$($t.Key)"
    continue
  }
  if ($DryRun) {
    Info "DryRun: 将生成 $zipPath"
    continue
  }
  if (Test-Path -LiteralPath $zipPath) {
    try {
      Remove-Item -LiteralPath $zipPath -Force
    } catch {
      Fail "无法覆盖旧压缩包 $zipPath（可能被其它程序打开），请关闭后重试。$($_.Exception.Message)"
    }
  }
  Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zipPath
  $mb = [math]::Round((Get-Item -LiteralPath $zipPath).Length / 1MB, 2)
  Ok "打包完成：$zipPath  ($mb MB)"
}

# ---------------------------------------------------------------- 5. 收尾
$sw.Stop()
Ok ("总耗时 {0:mm\:ss}s" -f $sw.Elapsed)
Write-Host ''
Write-Host 'Summary:' -ForegroundColor White
Write-Host "  版本: v$Version"
foreach ($t in $Targets) {
  if (-not $DryRun) {
    $gui = Get-Item -LiteralPath (Target-Gui $t)
    $cli = Get-Item -LiteralPath (Target-Cli $t)
    Write-Host ("  {0,-12} 主程序 {1} ({2} MB)  CLI {3} ({4} MB)" -f $t.Key, $t.Gui, [math]::Round($gui.Length/1MB,2), $t.Cli, [math]::Round($cli.Length/1MB,2))
  } else {
    Write-Host "  $($t.Key)"
  }
}
if (-not $NoZip -and -not $DryRun) {
  foreach ($t in $Targets) { Write-Host "  压缩包: $(Join-Path $DistDir $t.Zip)" }
}
Write-Host '  运行   : Windows 双击 it-ops-tookits.exe；Linux 服务器无头验证用 syslog-recv（python\ 与 plugins\ 需与其同目录）'
if (-not $NoOpen -and -not $DryRun -and $env:OS -eq 'Windows_NT') {
  Start-Process explorer.exe -ArgumentList $DistDir
}
