param(
    [Parameter(Mandatory = $true)]
    [string]$ReleasePath,
    [Parameter(Mandatory = $true)]
    [string]$VlessCoreDll,
    [Parameter(Mandatory = $true)]
    [string]$OutZip
)

$ErrorActionPreference = "Stop"

if (-not (Test-Path (Join-Path $ReleasePath "Telegram.exe"))) {
    throw "Telegram.exe not found in $ReleasePath"
}
if (-not (Test-Path $VlessCoreDll)) {
    throw "vlesscore.dll not found at $VlessCoreDll"
}

$WorkDir = Join-Path $env:TEMP ("vlessgram-portable-" + [System.Guid]::NewGuid().ToString("N"))
$BundleDir = Join-Path $WorkDir "VlessGram"
New-Item -ItemType Directory -Force -Path $BundleDir | Out-Null

try {
    Copy-Item (Join-Path $ReleasePath "Telegram.exe") (Join-Path $BundleDir "Telegram.exe")
    Copy-Item $VlessCoreDll (Join-Path $BundleDir "vlesscore.dll")

    $Updater = Join-Path $ReleasePath "Updater.exe"
    if (Test-Path $Updater) {
        Copy-Item $Updater (Join-Path $BundleDir "Updater.exe")
    }

    $ModulesSrc = Join-Path $ReleasePath "modules\x64"
    if (Test-Path $ModulesSrc) {
        $ModulesDst = Join-Path $BundleDir "modules\x64"
        New-Item -ItemType Directory -Force -Path $ModulesDst | Out-Null

        $WidgetHelper = Join-Path $ModulesSrc "TelegramWidgetHelper.exe"
        if (Test-Path $WidgetHelper) {
            Copy-Item $WidgetHelper (Join-Path $ModulesDst "TelegramWidgetHelper.exe")
        }

        $D3dSrc = Join-Path $ModulesSrc "d3d\d3dcompiler_47.dll"
        if (Test-Path $D3dSrc) {
            $D3dDst = Join-Path $ModulesDst "d3d"
            New-Item -ItemType Directory -Force -Path $D3dDst | Out-Null
            Copy-Item $D3dSrc (Join-Path $D3dDst "d3dcompiler_47.dll")
        }
    }

    $ReadmeText = @"
VlessGram Desktop (Portable Windows x86_64)
=============================================
1. Keep Telegram.exe and vlesscore.dll together in the same folder.
2. Double-click Telegram.exe to run in portable mode (tdata stores next to the executable unless launched from the installer).
3. Configure VLESS in Settings -> Advanced -> Connection type -> VLESS, or open a vless:// link.
"@
    Set-Content -Path (Join-Path $BundleDir "README-PORTABLE.txt") -Value $ReadmeText -Encoding UTF8

    $OutParent = Split-Path -Parent $OutZip
    if ($OutParent) {
        New-Item -ItemType Directory -Force -Path $OutParent | Out-Null
    }
    if (Test-Path $OutZip) {
        Remove-Item -Force $OutZip
    }

    Compress-Archive -Path "$BundleDir\*" -DestinationPath $OutZip -CompressionLevel Optimal
    Write-Host "Portable ZIP ready: $OutZip"
} finally {
    if (Test-Path $WorkDir) {
        Remove-Item -Recurse -Force $WorkDir
    }
}
