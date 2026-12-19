# Windows 专用启动器：系统 PATH 里没有 node 时，自动找到 dsh 自带或正在使用的运行环境。
# 只负责找到 Node 并执行 dsh-session-header.mjs；不修改 PATH、不安装依赖、不联网下载其他东西。
# -Site 传本站地址，安装脚本据此自动识别客户实际使用的 profile 与线路名。
param(
  [string]$ScriptUrl = '',
  [string]$MjsPath = '',
  [string]$NodePath = '',
  [string]$Site = ''
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
# Electron 只有带这个变量才会以 Node 方式执行脚本；普通 Node 会忽略它。
$env:ELECTRON_RUN_AS_NODE = '1'

function Quote-NativeArg([string]$Value) {
  if ($Value -notmatch '[\s"]') { return $Value }
  return '"' + $Value.Replace('"', '\"') + '"'
}

function Invoke-Node([string]$Exe, [string[]]$Arguments, [int]$TimeoutMs = 0) {
  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $Exe
  $psi.UseShellExecute = $false
  $psi.CreateNoWindow = $true
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $psi.StandardOutputEncoding = New-Object System.Text.UTF8Encoding($false)
  $psi.StandardErrorEncoding = New-Object System.Text.UTF8Encoding($false)
  $psi.Arguments = (($Arguments | ForEach-Object { Quote-NativeArg $_ }) -join ' ')
  $p = [System.Diagnostics.Process]::Start($psi)
  $stdout = $p.StandardOutput.ReadToEndAsync()
  $stderr = $p.StandardError.ReadToEndAsync()
  if ($TimeoutMs -gt 0 -and -not $p.WaitForExit($TimeoutMs)) {
    try { $p.Kill() } catch { }
    try { $p.WaitForExit(3000) | Out-Null } catch { }
    throw "程序没有在限定时间内响应"
  }
  $p.WaitForExit()
  return @{ Code = $p.ExitCode; Out = $stdout.Result; Err = $stderr.Result }
}

$candidates = New-Object System.Collections.Generic.List[string]
function Add-Candidate([string]$Path) {
  if (-not $Path) { return }
  try {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { return }
    $full = [System.IO.Path]::GetFullPath($Path)
    if (-not $candidates.Contains($full)) { [void]$candidates.Add($full) }
  } catch { }
}

function Add-Relative([string]$Base, [string]$Leaf) {
  if ($Base) { Add-Candidate (Join-Path $Base $Leaf) }
}

if ($NodePath) { Add-Candidate $NodePath }
Add-Candidate $env:DSH_NODE_EXECUTABLE
$cmd = Get-Command node.exe -ErrorAction SilentlyContinue
if ($cmd) { Add-Candidate $cmd.Source }

$programFiles = @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:LOCALAPPDATA) | Where-Object { $_ }
foreach ($root in $programFiles) {
  Add-Candidate (Join-Path $root 'nodejs\node.exe')
  Add-Candidate (Join-Path $root 'Programs\nodejs\node.exe')
}
if ($env:NVM_SYMLINK) { Add-Candidate (Join-Path $env:NVM_SYMLINK 'node.exe') }
if ($env:VOLTA_HOME) { Add-Candidate (Join-Path $env:VOLTA_HOME 'bin\node.exe') }
Add-Relative $env:LOCALAPPDATA 'Volta\bin\node.exe'
Add-Relative $env:USERPROFILE '.volta\bin\node.exe'
Add-Relative $env:USERPROFILE 'scoop\apps\nodejs\current\node.exe'
Add-Candidate 'C:\ProgramData\chocolatey\bin\node.exe'

$nvmRoots = @($env:NVM_HOME)
if ($env:APPDATA) { $nvmRoots += Join-Path $env:APPDATA 'nvm' }
$nvmRoots = $nvmRoots | Where-Object { $_ } | Select-Object -Unique
foreach ($root in $nvmRoots) {
  Add-Candidate (Join-Path $root 'node.exe')
  if (Test-Path -LiteralPath $root -PathType Container) {
    Get-ChildItem -LiteralPath $root -Directory -Filter 'v*' -ErrorAction SilentlyContinue |
      Sort-Object Name -Descending | ForEach-Object { Add-Candidate (Join-Path $_.FullName 'node.exe') }
  }
}
$fnmRoots = @()
if ($env:LOCALAPPDATA) { $fnmRoots += Join-Path $env:LOCALAPPDATA 'fnm\node-versions' }
if ($env:APPDATA) { $fnmRoots += Join-Path $env:APPDATA 'fnm\node-versions' }
foreach ($root in $fnmRoots) {
  if (Test-Path -LiteralPath $root -PathType Container) {
    Get-ChildItem -Path (Join-Path $root '*\installation\node.exe') -ErrorAction SilentlyContinue |
      ForEach-Object { Add-Candidate $_.FullName }
  }
}

# 桌面版 dsh 可能是 Electron，exe 名字不一定叫 node；正在运行的进程最可靠。
try {
  Get-CimInstance Win32_Process -ErrorAction SilentlyContinue |
    Where-Object {
      $_.ExecutablePath -and $_.Name -match '^(node|dsh|deepseek|electron)'
    } | ForEach-Object { Add-Candidate $_.ExecutablePath }
} catch { }

function Select-WorkingNode {
  foreach ($exe in $candidates) {
    try {
      # 能显示版本不代表能执行本脚本：旧版 Node 可能不支持 ESM 或 replaceAll。
      $probe = Invoke-Node -Exe $exe -Arguments @('-e', 'const v=Number(process.versions.node.split(".")[0]); process.exit(v>=18?0:1)') -TimeoutMs 10000
      if ($probe.Code -eq 0) { return $exe }
    } catch { }
  }
  return $null
}

$working = Select-WorkingNode
if (-not $working) {
  # 常见目录只在前面的路径都不可用时搜索，避免每次安装都扫盘。
  $searchRoots = @($env:LOCALAPPDATA, $env:ProgramFiles, ${env:ProgramFiles(x86)})
  if ($env:LOCALAPPDATA) { $searchRoots += Join-Path $env:LOCALAPPDATA 'Programs' }
  foreach ($dir in $searchRoots | Where-Object { $_ } | Select-Object -Unique) {
    Get-ChildItem -Path (Join-Path $dir '*dsh*'), (Join-Path $dir '*deepseek*') -Directory -ErrorAction SilentlyContinue |
      ForEach-Object {
        Get-ChildItem -LiteralPath $_.FullName -Recurse -Depth 2 -Filter '*.exe' -ErrorAction SilentlyContinue |
          Where-Object { $_.Name -match 'dsh|deepseek|harness' -and $_.Name -notmatch 'uninstall|update|setup|crashpad|elevate' } |
          ForEach-Object { Add-Candidate $_.FullName }
      }
  }
  $working = Select-WorkingNode
}

$mjs = $MjsPath
if (-not $mjs) {
  if ($ScriptUrl -notmatch '^https://') { throw 'ScriptUrl 必须是 https 地址；已下载源码审阅时可改用 -MjsPath。' }
  if (-not $env:TEMP) { throw 'TEMP 环境变量不可用，请先用 -MjsPath 指定已下载的安装脚本。' }
  try { [System.Net.ServicePointManager]::SecurityProtocol = [System.Net.ServicePointManager]::SecurityProtocol -bor [System.Net.SecurityProtocolType]::Tls12 } catch { }
  $mjs = Join-Path $env:TEMP 'dsh-session-header.mjs'
  Invoke-WebRequest -Uri $ScriptUrl -OutFile $mjs -UseBasicParsing
}
if (-not (Test-Path -LiteralPath $mjs -PathType Leaf)) { throw "找不到安装脚本：$mjs" }
$mjs = [System.IO.Path]::GetFullPath($mjs)

if (-not $working) {
  Write-Host '没有找到可用的 Node 运行环境。'
  Write-Host '如果你知道 dsh 使用的 node.exe 或 dsh 主程序路径，请在命令末尾加上：'
  Write-Host '  -NodePath "完整程序路径"'
  exit 1
}

Write-Host "使用运行环境：$working"
try {
  $nodeArgs = @($mjs)
  if ($Site) { $nodeArgs += @('--site', $Site) }
  $result = Invoke-Node -Exe $working -Arguments $nodeArgs -TimeoutMs 120000
} catch {
  Write-Host "安装没有完成：$($_.Exception.Message)"
  exit 1
}
if ($result.Out) { [Console]::Out.Write($result.Out) }
if ($result.Err) { [Console]::Error.Write($result.Err) }
exit $result.Code
