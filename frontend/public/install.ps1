param(
    [switch]$NoRun
)

$ErrorActionPreference = "Stop"

$Repo = "zeewho-labs/cast-server"
$Asset = "zeeho-web-windows-amd64.exe"
$Url = "https://github.com/$Repo/releases/latest/download/$Asset"
$InstallDir = Join-Path $env:LOCALAPPDATA "zeeho-cast-server"
$BinPath = Join-Path $InstallDir "zeeho-web.exe"
$TmpPath = "$BinPath.tmp"

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

Write-Host "Downloading $Asset -> $BinPath..."
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Invoke-WebRequest -Uri $Url -OutFile $TmpPath -UseBasicParsing
Move-Item -Path $TmpPath -Destination $BinPath -Force

Write-Host "Installed $BinPath"
if ($NoRun) {
    Write-Host "Run: `"$BinPath`" -http :8080"
    exit 0
}

Write-Host "Starting Cast Bridge in system tray..."
Start-Process -FilePath $BinPath -ArgumentList "-http", ":8080"
Write-Host "Running in system tray (http://127.0.0.1:8080)"
