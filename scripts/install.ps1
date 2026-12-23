param(
    [switch]$Startup,
    [switch]$Launch
)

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
$cliDest = Join-Path $installDir 'triagedeck.exe'
$trayDest = Join-Path $installDir 'triagedeck-tray.exe'
$wasTrayRunning = $false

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
    $trayBinary = Get-ChildItem -LiteralPath $tempDir -Filter 'triagedeck-tray.exe' -File -Recurse |
        Select-Object -First 1

    if (($Startup -or $Launch) -and $null -eq $trayBinary) {
        throw "Release $($release.tag_name) does not contain triagedeck-tray.exe required for -Startup or -Launch."
    }

    if ($null -ne $trayBinary) {
        $runningTray = @(Get-Process -Name 'triagedeck-tray' -ErrorAction SilentlyContinue)
        if ($runningTray.Count -gt 0) {
            $wasTrayRunning = $true
            $runningTray | Stop-Process -Force -ErrorAction SilentlyContinue
            $runningTray | Wait-Process -Timeout 5 -ErrorAction SilentlyContinue
        }
    }

    Copy-Item -LiteralPath $binary.FullName -Destination $cliDest -Force
    $installedFiles = @('triagedeck.exe')
    if ($null -ne $trayBinary) {
        Copy-Item -LiteralPath $trayBinary.FullName -Destination $trayDest -Force
        $installedFiles += 'triagedeck-tray.exe'
    }

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $pathEntries = @($userPath -split ';' | Where-Object { $_ })
    if (-not ($pathEntries | Where-Object { $_.TrimEnd('\') -ieq $installDir.TrimEnd('\') })) {
        $newUserPath = if ([string]::IsNullOrWhiteSpace($userPath)) { $installDir } else { "$userPath;$installDir" }
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
    }
    if (-not ($env:Path -split ';' | Where-Object { $_.TrimEnd('\') -ieq $installDir.TrimEnd('\') })) {
        $env:Path = "$installDir;$env:Path"
    }

    Write-Output "TriageDeck $($release.tag_name) installed to $installDir ($($installedFiles -join ', '))"

    if ($null -ne $trayBinary) {
        try {
            $startMenuPrograms = [Environment]::GetFolderPath('Programs')
            if (-not [string]::IsNullOrWhiteSpace($startMenuPrograms)) {
                $shortcutPath = Join-Path $startMenuPrograms 'TriageDeck.lnk'
                $wsh = New-Object -ComObject WScript.Shell
                $shortcut = $wsh.CreateShortcut($shortcutPath)
                $shortcut.TargetPath = $trayDest
                $shortcut.WorkingDirectory = $installDir
                $shortcut.IconLocation = "$trayDest,0"
                $shortcut.Description = 'TriageDeck Personal Command Center'
                $shortcut.Save()
                Write-Output "Created Start Menu shortcut: $shortcutPath"
            }
        } catch {
            Write-Warning "Could not create Start Menu shortcut: $($_.Exception.Message)"
        }
    }

    if ($Startup -and $null -ne $trayBinary) {
        $runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
        if (-not (Test-Path -LiteralPath $runKey)) {
            New-Item -Path $runKey -Force | Out-Null
        }
        $startupValue = if ($trayDest -match '\s') { "`"$trayDest`"" } else { $trayDest }
        Set-ItemProperty -Path $runKey -Name 'TriageDeck' -Value $startupValue
        Write-Output "Enabled Start on Windows Login: $startupValue"
    }

    if (($Launch -or $wasTrayRunning) -and $null -ne $trayBinary) {
        Start-Process -FilePath $trayDest -WorkingDirectory $installDir | Out-Null
        Write-Output "Launched TriageDeck system tray app (check the taskbar overflow '^' if the icon is hidden)."
    }
} finally {
    if (Test-Path -LiteralPath $tempDir) {
        Remove-Item -LiteralPath $tempDir -Recurse -Force
    }
}
