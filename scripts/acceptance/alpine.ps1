param([string]$ApkDirectory,[string]$Launcher='D:\Linux\linux.cmd')
$ErrorActionPreference='Stop'
Set-Location (Join-Path $PSScriptRoot '../..')
$root=Join-Path ([IO.Path]::GetTempPath()) ('aiapigo-vm-'+[Guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory("$root\apks") | Out-Null
Write-Output "Snapshot input $root"
New-Item -ItemType File -Path "$root\snapshot-only" | Out-Null
if ($ApkDirectory) { Get-ChildItem -LiteralPath $ApkDirectory -File -Filter '*.apk' | Copy-Item -Destination "$root\apks" }
[IO.Directory]::CreateDirectory("$root\site\bin") | Out-Null
$zip=[IO.Compression.ZipFile]::OpenRead((Join-Path (go env GOROOT) 'lib\time\zoneinfo.zip'));try{[IO.Compression.ZipFileExtensions]::ExtractToFile($zip.GetEntry('Asia/Shanghai'),"$root\Shanghai",$true)}finally{$zip.Dispose()}
Copy-Item bin\aiapigo "$root\site\bin\aiapigo"
Copy-Item run.sh "$root\site"
$env:GOOS='linux';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
go test -c -ldflags '-s -w' -o "$root\app.test" ./internal/app
if($LASTEXITCODE){throw "app"}
go test -c -ldflags '-s -w' -o "$root\http.test" ./internal/httpsrv
if($LASTEXITCODE){throw "http"}
[IO.Directory]::CreateDirectory("$root\scripts") | Out-Null
Copy-Item -LiteralPath 'scripts/backup-mysql.sh','scripts/verify-backup.sh','scripts/restore-mysql.sh','scripts/backup-keys.sh' -Destination "$root\scripts"

Copy-Item 'scripts/test-plugin-examples.sh' "$root\examples.sh"
foreach($name in @('notifier-webhook','exporter-jsonl')){go build -trimpath -ldflags '-s -w' -o "$root\$name" "./examples/plugins/$name"; if($LASTEXITCODE){throw "example"}}
go build -trimpath -ldflags '-s -w' -o "$root\check" aiapigo/sdk/go/cmd/check; if($LASTEXITCODE){throw "sdk"}

go test -tags acceptance -c -ldflags '-s -w' -o "$root\probes.test" ./tests/acceptance
if($LASTEXITCODE){throw "probes"}
& $Launcher --snapshot --ram 1024 --src $root -f "$PSScriptRoot\alpine.sh"
$rc=$LASTEXITCODE
Write-Output "VM exit $rc"
exit $rc
