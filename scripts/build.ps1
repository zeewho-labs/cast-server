# Windows 构建脚本（PowerShell 5.1+ / PowerShell 7）。
#
#   .\scripts\build.ps1              # 校验 + 构建 Windows app
#   .\scripts\build.ps1 -Task check  # 只跑 vet + test
#   .\scripts\build.ps1 -Task loopback
#   .\scripts\build.ps1 -Task probe  # 探默认网关找真实车机
#   .\scripts\build.ps1 -Task nsis   # 额外产出 NSIS 安装包（需要装 nsis）
param(
    [ValidateSet('all', 'check', 'native', 'loopback', 'probe', 'nsis')]
    [string]$Task = 'all'
)

$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
$root = (Get-Location).Path

function Invoke-Check {
    Write-Host '==> go vet ./...'
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet 失败' }
    Write-Host '==> go test ./...'
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw 'go test 失败' }
}

function Assert-Wails {
    if (-not (Get-Command wails -ErrorAction SilentlyContinue)) {
        throw '未找到 wails CLI，请先执行：go install github.com/wailsapp/wails/v2/cmd/wails@latest'
    }
}

function Invoke-Build {
    param([switch]$WithInstaller)
    Assert-Wails
    if ($WithInstaller) {
        Write-Host '==> wails build -platform windows/amd64 -nsis'
        wails build -platform windows/amd64 -clean -nsis
    }
    else {
        Write-Host '==> wails build -platform windows/amd64'
        wails build -platform windows/amd64 -clean
    }
    if ($LASTEXITCODE -ne 0) { throw 'wails build 失败' }
    Write-Host "产物目录：$root\build\bin"
    Get-ChildItem "$root\build\bin"
}

function Invoke-Loopback {
    $duration = if ($env:LOOPBACK_DURATION) { $env:LOOPBACK_DURATION } else { '5s' }
    $level = if ($env:LOOPBACK_LEVEL) { $env:LOOPBACK_LEVEL } else { 'info' }
    Write-Host '==> loopback 自测'
    Write-Host '提示：Windows 首次运行会弹防火墙授权，必须允许「专用网络」，否则真机连不进来。'
    go run ./cmd/loopback -duration $duration -level $level
}

function Invoke-Probe {
    Write-Host '==> 网关探针（探不到车机时退出码为 1，属正常情况）'
    Write-Host '提示：首次运行会弹防火墙授权，必须允许「专用网络」。'
    go run ./cmd/probe
}

switch ($Task) {
    'check' { Invoke-Check }
    'native' { Invoke-Build }
    'nsis' { Invoke-Build -WithInstaller }
    'loopback' { Invoke-Loopback }
    'probe' { Invoke-Probe }
    'all' { Invoke-Check; Invoke-Build }
}
