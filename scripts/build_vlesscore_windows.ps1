$ErrorActionPreference = "Stop"

$RootDir = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$CoreDir = Join-Path $RootDir "core"
$OutDir = if ($args.Count -ge 1) { $args[0] } else { Join-Path $CoreDir "prebuilt\windows-x64" }
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
$OutDir = (Resolve-Path $OutDir).Path

$OutDll = Join-Path $OutDir "vlesscore.dll"
$OutDef = Join-Path $OutDir "vlesscore.def"
$OutLib = Join-Path $OutDir "vlesscore.lib"

Write-Host "==> Building vlesscore.dll for Windows x86_64..."
Push-Location $CoreDir
try {
    $env:CGO_ENABLED = "1"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $env:CGO_CFLAGS = "-O2"

    & go build -trimpath -buildmode=c-shared -ldflags="-checklinkname=0 -s -w" -o $OutDll ./bridge
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }
} finally {
    Pop-Location
}

$GeneratedHeader = Join-Path $OutDir "vlesscore.h"
if (Test-Path $GeneratedHeader) {
    Remove-Item -Force $GeneratedHeader
}

$DefContent = @"
LIBRARY vlesscore.dll
EXPORTS
    vless_core_init
    vless_core_create
    vless_core_validate_config
    vless_core_parse_link
    vless_core_build_link
    vless_core_apply_config
    vless_core_set_dns_servers
    vless_core_connect
    vless_core_set_event_callback
    vless_core_read
    vless_core_write
    vless_core_shutdown
    vless_core_close
    vless_core_destroy
    vless_core_probe
    vless_core_get_stats
    vless_core_get_logs
    vless_core_get_last_error
    vless_core_get_version
"@
Set-Content -Path $OutDef -Value $DefContent -Encoding ASCII

Write-Host "==> Generating MSVC import library vlesscore.lib..."
$LibExe = Get-Command lib.exe -ErrorAction SilentlyContinue
if (-not $LibExe) {
    $VsWhere = "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe"
    if (Test-Path $VsWhere) {
        $VsPath = & $VsWhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
        if ($VsPath) {
            $Found = Get-ChildItem -Path "$VsPath\VC\Tools\MSVC" -Filter "lib.exe" -Recurse |
                Where-Object { $_.FullName -match "Hostx64\\x64" } |
                Select-Object -First 1
            if ($Found) {
                $LibExe = $Found
            }
        }
    }
}

if ($LibExe) {
    & $LibExe.FullName "/def:$OutDef" "/out:$OutLib" "/machine:x64" "/nologo"
    if ($LASTEXITCODE -ne 0) {
        throw "lib.exe failed with exit code $LASTEXITCODE"
    }
} else {
    $DllTool = Get-Command dlltool -ErrorAction SilentlyContinue
    if (-not $DllTool) {
        throw "Neither MSVC lib.exe nor MinGW dlltool found to produce $OutLib"
    }
    & $DllTool.FullName -d $OutDef -l $OutLib -m i386:x86-64
    if ($LASTEXITCODE -ne 0) {
        throw "dlltool failed with exit code $LASTEXITCODE"
    }
}

Write-Host "Windows artifacts ready:"
Get-ChildItem $OutDir
