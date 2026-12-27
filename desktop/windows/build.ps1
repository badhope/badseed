# 构建 Badseed Desktop（Windows x64 单 EXE）。在仓库根目录或本目录运行均可。
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

$Version = (Get-Content VERSION -Raw).Trim()
$Commit = 'local'
try { $Commit = (git rev-parse --short HEAD).Trim() } catch { }
$BuiltAt = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')

New-Item -ItemType Directory -Force -Path dist, cmd\badseed-desktop | Out-Null

$Rsrc = Get-Command rsrc -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source
if (-not $Rsrc) {
  $candidate = Join-Path (go env GOPATH) 'bin\rsrc.exe'
  if (Test-Path $candidate) { $Rsrc = $candidate }
}
if (-not $Rsrc) {
  Write-Host '[desktop] 未找到 rsrc，安装 github.com/akavel/rsrc@v0.10.2 ...'
  go install github.com/akavel/rsrc@v0.10.2
  $Rsrc = Join-Path (go env GOPATH) 'bin\rsrc.exe'
}

& $Rsrc -arch amd64 -manifest assets/app.manifest -ico assets/badseed.ico -o cmd\badseed-desktop\rsrc_windows_amd64.syso

Write-Host '[desktop] 运行平台无关单元测试...'
go test ./internal/desktop -count=1

Write-Host "[desktop] 构建 dist\BadseedDesktop-windows-amd64.exe（v$Version / $Commit）..."
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go build -trimpath -ldflags "-s -w -H=windowsgui -X badseed.local/desktop/internal/buildinfo.Version=$Version -X badseed.local/desktop/internal/buildinfo.Commit=$Commit -X badseed.local/desktop/internal/buildinfo.BuiltAt=$BuiltAt" -o dist\BadseedDesktop-windows-amd64.exe ./cmd/badseed-desktop

$hash = (Get-FileHash dist\BadseedDesktop-windows-amd64.exe -Algorithm SHA256).Hash.ToLower()
"$hash  BadseedDesktop-windows-amd64.exe" | Set-Content -Encoding ASCII -NoNewline dist\BadseedDesktop-windows-amd64.exe.sha256
Get-Item dist\BadseedDesktop-windows-amd64.exe | Select-Object FullName, Length, LastWriteTime
Get-Content dist\BadseedDesktop-windows-amd64.exe.sha256
