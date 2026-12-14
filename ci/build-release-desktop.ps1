param(
    [Parameter(Mandatory)]
    [ValidateSet(
        'osx-x64', 'osx-arm64', 'win-x64', 'win-arm64'
    )]
    [string]$RuntimeIdentifier
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-StrictMode -Version Latest

if ($env:GITHUB_REF_NAME -cnotmatch '^v((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))$') {
    throw 'Release must run from a vMAJOR.MINOR.PATCH tag.'
}
$version = $Matches[1]
$root = Split-Path -Parent $PSScriptRoot
$backend = Join-Path $root 'backend'

if ($RuntimeIdentifier -in @('win-x64', 'win-arm64')) {
    $vcArchitecture = $RuntimeIdentifier.Substring(4)
    $hostArchitecture = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
    $vcComponent = if ($vcArchitecture -eq 'arm64') { 'ARM64' } else { 'x86.x64' }
    $vsWhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
    $vsPath = & $vsWhere -latest -products * -requires "Microsoft.VisualStudio.Component.VC.Tools.$vcComponent" -property installationPath
    if (-not $vsPath) {
        throw 'Visual Studio C++ Build Tools were not found.'
    }
    $devCmd = Join-Path $vsPath 'Common7\Tools\VsDevCmd.bat'
    $environmentLines = & cmd.exe /d /s /c "call `"$devCmd`" -no_logo -arch=$vcArchitecture -host_arch=$hostArchitecture && set"
    foreach ($line in $environmentLines) {
        $separator = $line.IndexOf('=')
        if ($separator -gt 0) {
            [Environment]::SetEnvironmentVariable($line.Substring(0, $separator), $line.Substring($separator + 1), 'Process')
        }
    }
}

# 构建信息：程序里显示的 tag、提交、构建时间
$env:MOSHIRO_TAG = $env:GITHUB_REF_NAME
$env:MOSHIRO_COMMIT = & git -C $root rev-parse --short=10 HEAD
$env:MOSHIRO_BUILT_AT = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')

function Publish-NativeBinary([string]$Project) {
    $component = Split-Path -Leaf $Project
    & dotnet publish $Project `
        -m:1 `
        -c Release `
        -r $RuntimeIdentifier `
        --self-contained true `
        -p:PublishAot=true `
        -p:Version=$version `
        -p:StripSymbols=true `
        -p:DebugType=none `
        -p:DebugSymbols=false `
        --artifacts-path (Join-Path $root ".release/build/$RuntimeIdentifier-$component") `
        -o $output
}

$output = Join-Path $root ".release/publish/$RuntimeIdentifier"
Push-Location $backend
try {
    Publish-NativeBinary 'agent/src/MoShiro.Agent'
    Publish-NativeBinary 'fleet/tools/fleet-enroll'
}
finally {
    Pop-Location
}

$destination = Join-Path $root '.release/packages'
$null = New-Item -ItemType Directory -Force -Path $destination
$platform = switch ($RuntimeIdentifier) {
    'win-x64' { 'windows-amd64' }
    'win-arm64' { 'windows-arm64' }
    'osx-x64' { 'macos-x64' }
    'osx-arm64' { 'macos-arm64' }
}
$archive = Join-Path $destination "moshiro-agent-$env:GITHUB_REF_NAME-$platform"
$files = 'moshiro-agent', 'fleet-enroll'
if ($IsWindows) {
    $files = 'moshiro-agent.exe', 'fleet-enroll.exe'
}
Copy-Item -LiteralPath "$root/LICENSE", "$backend/agent/README.md" -Destination $output
$files += 'LICENSE', 'README.md'
if ($IsWindows) {
    $paths = $files | ForEach-Object { Join-Path $output $_ }
    Compress-Archive -LiteralPath $paths -DestinationPath "$archive.zip" -CompressionLevel Optimal -Force
}
else {
    & tar -czf "$archive.tar.gz" -C $output @files
}
