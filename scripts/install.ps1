$ErrorActionPreference = 'Stop'

$repo = 'joshknutson/TriageDeck'
$apiHeaders = @{
    Accept = 'application/vnd.github+json'
    'User-Agent' = 'TriageDeck-installer'
}

try {
    $release = Invoke-RestMethod -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers $apiHeaders -TimeoutSec 30
} catch {
    throw "Unable to fetch the latest TriageDeck release: $($_.Exception.Message)"
}

if ([string]::IsNullOrWhiteSpace($release.tag_name)) {
    throw 'The latest TriageDeck release did not include a tag name.'
}

$architecture = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw "Unsupported Windows architecture: $($_)" }
}
$version = $release.tag_name -replace '^v', ''
$assetName = "triagedeck_${version}_windows_${architecture}.zip"
$asset = $release.assets | Where-Object { $_.name -eq $assetName } | Select-Object -First 1
if ($null -eq $asset) {
    throw "Release $($release.tag_name) does not contain the expected asset $assetName."
}

$tempDir = Join-Path ([IO.Path]::GetTempPath()) ("triagedeck-" + [guid]::NewGuid().ToString('N'))
$installDir = Join-Path $HOME '.local\bin'
try {
    New-Item -ItemType Directory -Path $tempDir | Out-Null
    New-Item -ItemType Directory -Path $installDir -Force | Out-Null
    $archive = Join-Path $tempDir $assetName
    Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $archive -TimeoutSec 120
    Expand-Archive -LiteralPath $archive -DestinationPath $tempDir -Force

    $binary = Get-ChildItem -LiteralPath $tempDir -Filter 'triagedeck.exe' -File -Recurse |
        Select-Object -First 1
    if ($null -eq $binary) {
        throw "The downloaded archive does not contain triagedeck.exe."
    }
    Copy-Item -LiteralPath $binary.FullName -Destination (Join-Path $installDir 'triagedeck.exe') -Force

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $pathEntries = @($userPath -split ';' | Where-Object { $_ })
    if (-not ($pathEntries | Where-Object { $_.TrimEnd('\') -ieq $installDir.TrimEnd('\') })) {
        $newUserPath = if ([string]::IsNullOrWhiteSpace($userPath)) { $installDir } else { "$userPath;$installDir" }
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
    }
    if (-not ($env:Path -split ';' | Where-Object { $_.TrimEnd('\') -ieq $installDir.TrimEnd('\') })) {
        $env:Path = "$installDir;$env:Path"
    }
    Write-Output "TriageDeck $($release.tag_name) installed to $(Join-Path $installDir 'triagedeck.exe')"
} finally {
    if (Test-Path -LiteralPath $tempDir) {
        Remove-Item -LiteralPath $tempDir -Recurse -Force
    }
}
