$ErrorActionPreference = 'Stop'

try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
}

$Repo = if ($env:REPO) { $env:REPO.Trim('/') } else { 'Jax-Lifu/clash-node-probe' }
$Version = if ($env:VERSION) { $env:VERSION.Trim() } else { '' }
$InstallDir = if ($env:INSTALL_DIR) { $env:INSTALL_DIR.Trim() } else { Join-Path $env:LOCALAPPDATA 'clash-node-probe' }
$BinaryName = 'clash-node-probe.exe'

$archRaw = $null
try {
    $archRaw = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
} catch {
    $archRaw = $env:PROCESSOR_ARCHITECTURE
}
if ([string]::IsNullOrWhiteSpace($archRaw)) {
    $archRaw = $env:PROCESSOR_ARCHITECTURE
}

switch ($archRaw.ToUpperInvariant()) {
    'ARM64' { $arch = 'arm64' }
    'AMD64' { $arch = 'amd64' }
    'X64'   { $arch = 'amd64' }
    default { throw "Unsupported Windows architecture: $archRaw" }
}

if ([string]::IsNullOrWhiteSpace($Version)) {
    Write-Host "Resolving latest version for $Repo..."
    $apiUrl = "https://api.github.com/repos/$Repo/releases/latest"
    $headers = @{
        'User-Agent' = 'clash-node-probe-installer'
        'Accept'     = 'application/vnd.github+json'
    }
    $release = Invoke-RestMethod -Uri $apiUrl -Headers $headers
    $Version = [string]$release.tag_name
    if ([string]::IsNullOrWhiteSpace($Version)) {
        throw "Failed to resolve latest release tag for $Repo"
    }
}

$assetName = "clash-node-probe-windows-$arch.exe"
$baseUrl = "https://github.com/$Repo/releases/download/$Version"
$binUrl = "$baseUrl/$assetName"
$sumsUrl = "$baseUrl/SHA256SUMS.txt"

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("clash-node-probe-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

try {
    $tmpBin = Join-Path $tmpDir $assetName
    $tmpSums = Join-Path $tmpDir 'SHA256SUMS.txt'

    Write-Host "Downloading $assetName ($Version)..."
    Invoke-WebRequest -Uri $binUrl -OutFile $tmpBin -UseBasicParsing
    Invoke-WebRequest -Uri $sumsUrl -OutFile $tmpSums -UseBasicParsing

    $expectedSum = $null
    foreach ($line in (Get-Content -Path $tmpSums)) {
        $trimmed = $line.Trim()
        if ([string]::IsNullOrWhiteSpace($trimmed)) {
            continue
        }
        $parts = $trimmed -split '\s+', 2
        if ($parts.Length -ge 2) {
            $sum = $parts[0].Trim().ToLowerInvariant()
            $file = $parts[1].Trim().TrimStart('*')
            $base = [System.IO.Path]::GetFileName($file)
            if ($file -eq $assetName -or $base -eq $assetName) {
                $expectedSum = $sum
                break
            }
        }
    }

    if ([string]::IsNullOrWhiteSpace($expectedSum)) {
        throw "Checksum entry for $assetName not found in SHA256SUMS.txt"
    }

    $actualSum = (Get-FileHash -Path $tmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualSum -ne $expectedSum) {
        throw "SHA256 mismatch for $assetName (expected $expectedSum, got $actualSum)"
    }
    Write-Host "SHA256 verified: $actualSum"

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $targetPath = Join-Path $InstallDir $BinaryName
    Move-Item -Path $tmpBin -Destination $targetPath -Force

    $normalizedInstallDir = $InstallDir.TrimEnd('\')
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $pathEntries = @()
    if (-not [string]::IsNullOrWhiteSpace($userPath)) {
        $pathEntries = $userPath -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
    }
    $alreadyInUserPath = $false
    foreach ($entry in $pathEntries) {
        if ($entry.TrimEnd('\') -ieq $normalizedInstallDir) {
            $alreadyInUserPath = $true
            break
        }
    }
    if (-not $alreadyInUserPath) {
        $newUserPath = if ([string]::IsNullOrWhiteSpace($userPath)) {
            $InstallDir
        } else {
            "$($userPath.TrimEnd(';'));$InstallDir"
        }
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
        Write-Host "Added $InstallDir to user PATH (open a new terminal to take effect globally)."
    }

    $sessionEntries = ($env:PATH -split ';') | ForEach-Object { $_.TrimEnd('\') }
    if ($sessionEntries -notcontains $normalizedInstallDir) {
        $env:PATH = "$InstallDir;$env:PATH"
    }

    Write-Host "Installed to $targetPath"
    & $targetPath --version
} finally {
    if (Test-Path -Path $tmpDir) {
        Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
