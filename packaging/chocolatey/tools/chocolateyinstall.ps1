$ErrorActionPreference = 'Stop'

$toolsDir = "$(Split-Path -Parent $MyInvocation.MyCommand.Definition)"

$packageArgs = @{
  packageName    = $env:ChocolateyPackageName
  fileFullPath   = (Join-Path $toolsDir 'clash-node-probe.exe')
  url64bit       = 'https://github.com/Jax-Lifu/clash-node-probe/releases/download/v1.0.3/clash-node-probe-windows-amd64.exe'
  checksum64     = '0f40694ef21751256d733fce03747e838c97bc7e83aab75b2fdc729242083e7f'
  checksumType64 = 'sha256'
}

Get-ChocolateyWebFile @packageArgs
