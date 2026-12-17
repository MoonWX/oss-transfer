# Validate real installer functions in an isolated filesystem. No service
# registration or native service control call is allowed in this fixture.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$source = Join-Path $PSScriptRoot '../../deploy/native/Install.ps1'
$tokens=$null; $errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($source,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw ($errors | Out-String) }
$names = @('Get-InstallText','Get-RecordedVersion','Assert-DirectoryPath','Assert-RegularFile','Read-InstallationRoot',
 'Write-UTF8','Get-UninstallTargets','Remove-InstalledFile','Remove-EmptyInstallationDirectory','Remove-InstallationData',
 'Remove-InstallationBackups','Invoke-Uninstall')
foreach ($def in $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -in $names},$true)) {
    . ([ScriptBlock]::Create($def.Extent.Text))
}
function Check-Result($Value,$Message) { if (-not $Value) { throw $Message } }
function Require-Failure([ScriptBlock]$Action,$Reason) {
    try { & $Action } catch { if ($_.Exception.Message -match $Reason) { return }; throw }
    throw "Expected rejection: $Reason"
}
function Get-CimInstance { $script:stubServices }
function Get-Service { throw 'Refused to stop a running test service' }
function Stop-Service { throw 'Unexpected Stop-Service call' }
function sc.exe { throw 'Unexpected service deletion' }
function New-FakeInstall([string]$Kind) {
    $dir=Join-Path $RootDir $Kind
    foreach ($part in @('bin','config','data','data/logs','data/runtime','backups')) {
        [IO.Directory]::CreateDirectory((Join-Path $dir $part)) | Out-Null
    }
    $data=Join-Path $dir 'data'
    $config=Join-Path $dir 'config/service.json'
    $service='oss-transfer-'+$Kind
    Write-UTF8 $config (@{serviceName=$service;dataDirectory=$data} | ConvertTo-Json)
    Write-UTF8 (Join-Path $dir 'bin/install.json') (@{role=$Kind;serviceName=$service;config=$config;
        version='4.1.50';dataDir=$data;rootDir=$RootDir;cliPath=$cli;backupDir=$backups} | ConvertTo-Json)
    foreach ($path in @("bin/oss-transfer-$Kind.exe","data/$Kind.db","data/$Kind.db.key",'data/logs/service.log','data/runtime/ready.request','data/cli-local-auth.json')) {
        Write-UTF8 (Join-Path $dir $path) 'owned'
    }
    $backupPath=Join-Path $backups ($service+'-20260909T012345Z-'+('a'*32))
    [IO.Directory]::CreateDirectory($backupPath) | Out-Null
    Write-UTF8 (Join-Path $backupPath 'database.key') 'private'
}
$lab=Join-Path ([IO.Path]::GetTempPath()) ('oss-uninstall-'+[Guid]::NewGuid().ToString('N'))
$old=@{ProgramData=$env:ProgramData;ProgramFiles=$env:ProgramFiles;APPDATA=$env:APPDATA}
try {
    [IO.Directory]::CreateDirectory($lab) | Out-Null
    $lab=(Resolve-Path -LiteralPath $lab).Path
    $env:ProgramData=Join-Path $lab 'windows'
    $env:ProgramFiles=Join-Path $lab 'apps'
    $env:APPDATA=Join-Path $lab 'profile'
    $sessions=Join-Path $env:APPDATA 'oss-transfer-cli'
    [IO.Directory]::CreateDirectory($sessions) | Out-Null
    Write-UTF8 (Join-Path $sessions 'config.json') 'config'
    Write-UTF8 (Join-Path $sessions 'foreign.json') 'unrelated'
    $RootDir=Join-Path $lab 'root with spaces'
    $backups=Join-Path $lab 'shared backups'
    $cli=Join-Path $lab 'oss-transfer-cli.exe'
    Write-UTF8 $cli 'cli'
    Write-UTF8 ($cli+'.local-auth.json') 'token'
    $Role='agent'; $ServiceName=''; $InstallDir=''; $Lang='en'; $rootExplicit=$true
    $script:stubServices=@()
    $Yes=$true; $DryRun=$true; $KeepData=$false
    New-FakeInstall 'agent'
    New-FakeInstall 'master'
    $agentKey=Join-Path $RootDir 'agent/data/agent.db.key'
    $program=Join-Path $RootDir 'agent/bin/oss-transfer-agent.exe'
    $other=Join-Path $RootDir 'agent/data/logs/customer.csv'
    Write-UTF8 $other 'keep'
    Invoke-Uninstall
    Check-Result ((Test-Path -LiteralPath $program) -and (Test-Path -LiteralPath $agentKey)) 'Preview removed a file'
    $DryRun=$false
    $script:stubServices=@([PSCustomObject]@{Name='oss-transfer-agent';StartName='LocalSystem';PathName='wrong.exe'})
    Require-Failure { Invoke-Uninstall } 'does not belong'
    $script:stubServices[0].PathName='"'+$program+'" --config "'+(Join-Path $RootDir 'agent/config/service.json')+'"'
    Require-Failure { Invoke-Uninstall } 'Refused to stop'
    Check-Result ((Test-Path -LiteralPath $program) -and (Test-Path -LiteralPath $agentKey)) 'Failed stop removed a file'
    $script:stubServices=@()
    $KeepData=$true
    Invoke-Uninstall
    Check-Result ((Test-Path -LiteralPath $agentKey) -and (-not (Test-Path -LiteralPath $program))) 'KeepData did not preserve the key'
    Check-Result ((Get-Content -LiteralPath (Join-Path $RootDir 'agent/config/installed-version') -Raw) -eq '4.1.50') 'Retained state lost the version guard'
    New-FakeInstall 'agent'
    $KeepData=$false
    Invoke-Uninstall
    Check-Result ((Test-Path -LiteralPath $cli) -and (Test-Path -LiteralPath $other) -and (-not (Test-Path -LiteralPath $agentKey))) 'Agent purge crossed a boundary'
    Check-Result (@(Get-ChildItem -LiteralPath $backups).Count -eq 1) 'Removed another backup'
    $Role='master'
    Invoke-Uninstall
    Check-Result ((Test-Path -LiteralPath $other) -and (-not (Test-Path -LiteralPath $cli)) -and (-not (Test-Path -LiteralPath $backups))) 'Last role left CLI or backups'
    Check-Result ((Test-Path -LiteralPath (Join-Path $sessions 'foreign.json')) -and (-not (Test-Path -LiteralPath (Join-Path $sessions 'config.json')))) 'Session cleanup affected other files'
    Invoke-Uninstall
    Write-Host 'Windows uninstall fixture passed.'
} finally {
    foreach ($key in $old.Keys) { [Environment]::SetEnvironmentVariable($key,$old[$key],'Process') }
    if (Test-Path -LiteralPath $lab) { Remove-Item -LiteralPath $lab -Recurse -Force }
}
