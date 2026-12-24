# Downloads the two outside parts of the Windows app from their makers.
$ErrorActionPreference = 'Stop'
$win = Join-Path $PSScriptRoot 'win'; New-Item -ItemType Directory -Force "$win\adb" | Out-Null
$tmp = Join-Path $env:TEMP 'reflect-parts'; New-Item -ItemType Directory -Force $tmp | Out-Null
Invoke-WebRequest https://www.wintun.net/builds/wintun-0.14.1.zip -OutFile "$tmp\wintun.zip"
Expand-Archive -Force "$tmp\wintun.zip" $tmp
Copy-Item "$tmp\wintun\bin\amd64\wintun.dll" $win
Copy-Item "$tmp\wintun\LICENSE.txt" "$win\wintun-LICENSE.txt"
Invoke-WebRequest https://dl.google.com/android/repository/platform-tools-latest-windows.zip -OutFile "$tmp\pt.zip"
Expand-Archive -Force "$tmp\pt.zip" $tmp
Copy-Item "$tmp\platform-tools\adb.exe", "$tmp\platform-tools\AdbWinApi.dll", "$tmp\platform-tools\AdbWinUsbApi.dll", "$tmp\platform-tools\NOTICE.txt" "$win\adb"
# Refuse anything not signed by its maker.
foreach ($f in @{ "$win\wintun.dll" = 'WireGuard'; "$win\adb\adb.exe" = 'Google' }.GetEnumerator()) {
  $s = Get-AuthenticodeSignature $f.Key
  if ($s.Status -ne 'Valid' -or $s.SignerCertificate.Subject -notmatch $f.Value) { throw "$($f.Key): signature $($s.Status) $($s.SignerCertificate.Subject)" }
}
