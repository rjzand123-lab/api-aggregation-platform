param([string]$Launcher='D:\Linux\linux.cmd')
Set-Location (Join-Path $PSScriptRoot '../..')
$root=Join-Path ([IO.Path]::GetTempPath()) ('aiapigo-unit-'+[Guid]::NewGuid().ToString('N'))
$ErrorActionPreference='Stop'
$src=Join-Path $root 'batch'
Write-Output "Unit snapshot input $root"
$fixtures=git ls-files -- 'testdata/*' 'internal/app/testdata/*' 'internal/httpsrv/testdata/*' 'internal/app/adminaudit.go' 'internal/install/schema_gen.go' 'internal/install/gen_schema.py' 'internal/httpsrv/admin*.go' 'scripts/rollback-p*.sql' 'user/*.html' 'yqapi/*.html' 'static/js/*.js' 'static/css/*.css' 'index.html' 'pricing.html' 'go.mod'
foreach ($rel in $fixtures) { $dest=Join-Path $src $rel; [IO.Directory]::CreateDirectory((Split-Path -Parent $dest)) | Out-Null; Copy-Item -LiteralPath $rel -Destination $dest }
$env:GOOS='linux';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
$packages=go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...
if($LASTEXITCODE){throw 'packages'}
go test -c -ldflags '-s -w' -o "$src\" $packages
if($LASTEXITCODE){throw 'compile'}
foreach($pkg in $packages){$folder=$pkg.Substring(8);$name=Split-Path -Leaf $folder;[IO.Directory]::CreateDirectory("$src\$folder") | Out-Null;Copy-Item -LiteralPath "$src\$name.test" -Destination "$src\$folder\linux.test"; Remove-Item -LiteralPath "$src\$name.test"}

& $Launcher --snapshot --ram 1024 --src $src -f "$PSScriptRoot\units.sh"
$rc=$LASTEXITCODE
Write-Output "VM exit $rc"
exit $rc
