$ErrorActionPreference = 'Stop'

$toolsDir = "$(Split-Path -Parent $MyInvocation.MyCommand.Definition)"

$packageArgs = @{
  packageName    = $env:ChocolateyPackageName
  fileFullPath   = (Join-Path $toolsDir 'clash-node-probe.exe')
  url64bit       = 'https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.1.0/clash-node-probe-windows-amd64.exe'
  checksum64     = '568d35696cb6c33401dab80f42e75f0d6b9faa25d1e0d6499fe3d8d64203b8c5'
  checksumType64 = 'sha256'
}

Get-ChocolateyWebFile @packageArgs
