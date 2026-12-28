# Run the installer's download preflight with HTTP fixtures; no service or disk
# outside a temporary directory is changed. Compatible with Windows PowerShell 5.1.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$installer = Join-Path $PSScriptRoot '../../deploy/native/Install.ps1'
$tokens=$null; $parseErrors=$null
$ast = [Management.Automation.Language.Parser]::ParseFile($installer,[ref]$tokens,[ref]$parseErrors)
if ($parseErrors.Count) { throw ($parseErrors | Out-String) }
$names = @('Get-AgentPlan','Resolve-InstallLanguage','Get-InstallText','Test-OlderRelease','Get-RecordedVersion','Get-MasterAccessUrl','Show-MasterAccess','Show-InstallationSummary','Show-InitialCredentials','Normalize-ReleaseVersion','Normalize-ReleaseUrl','Test-MasterPackageUrl','Test-ReleaseDownloadUrl','Invoke-SourceRequest','Get-PublicIPCountry','Get-SourceMetadata','Resolve-DownloadSource','Get-RegularZipEntry','Read-ZipEntryText','Get-ZipEntryHash','New-ArchiveManifest','Add-InstallerAsset','New-GitHubPackage','Test-LocalReleaseFile','Find-LocalPackageDirectory','New-LocalPackage','Fetch','Prepare-MasterPackages','Assert-BackupSpace','Maintain-Backups','Commit-Start','Write-UTF8','Assert-DirectoryPath','Assert-RegularFile','Read-PublishedMasterOrigin','Read-InstallationRoot','Resolve-LocalAgentRoot','Protect-File','Protect-Directory','Resolve-BackupDirectory','Prepare-BackupDirectory','New-TemporaryBackup','Remove-TemporaryBackup','Finish-TemporaryBackup')
$names += @('Remove-InstalledFile','Assert-RequestedRelease','New-LocalAgentCheck','Get-LocalAgentMembership')
foreach ($definition in $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -in $names},$true)) {
    . ([ScriptBlock]::Create($definition.Extent.Text))
}
$work = Join-Path ([IO.Path]::GetTempPath()) ('oss-source-test-'+[Guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($work) | Out-Null
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$script:responses = @{}
$script:requests = [Collections.Generic.List[object]]::new()
function Invoke-WebRequest {
    param($Uri,$UseBasicParsing,$TimeoutSec,$Headers,$OutFile,$PassThru)
    $script:requests.Add(@{Url=[string]$Uri; Timeout=$TimeoutSec})
    if (-not $script:responses.ContainsKey([string]$Uri)) { throw [Net.WebException]::new('Fixture connection failure.') }
    $fixture = $script:responses[[string]$Uri]
    if ($fixture -is [ScriptBlock]) { return & $fixture $OutFile }
    if ($OutFile) { [IO.File]::WriteAllBytes($OutFile,$fixture) }
    return [PSCustomObject]@{ Content=$fixture; BaseResponse=[PSCustomObject]@{ResponseUri=[Uri]$Uri} }
}
function Assert($Condition,[string]$Message) { if (-not $Condition) { throw $Message } }
function Reject([ScriptBlock]$Action,[string]$Expected) {
    try { & $Action } catch { if ($_.Exception.Message -notlike "*$Expected*") { throw }; return }
    throw "Expected rejection: $Expected"
}
function Invoke-AgentInstallFixture([string]$Scenario) {
    $transaction = @($ast.FindAll({param($node)
        $node -is [Management.Automation.Language.TryStatementAst] -and $node.CatchClauses.Count -eq 1 -and
        $node.Body.Extent.Text.Contains("`$manifest = Fetch 'manifest.tsv'")
    },$true))
    Assert ($transaction.Count -eq 1) 'Installation transaction is ambiguous.'
    $start = @($transaction[0].Body.Statements | Where-Object { $_.Extent.Text -eq 'foreach ($path in $directories) { Protect-Directory $path }' })
    Assert ($start.Count -eq 1) 'Installation mutation boundary is ambiguous.'
    $transactionText = 'try {' + $transaction[0].Extent.Text.Substring($start[0].Extent.EndOffset - $transaction[0].Extent.StartOffset)
    $selection = @($ast.FindAll({param($node)
        ($node -is [Management.Automation.Language.AssignmentStatementAst] -and $node.Left.Extent.Text -eq '$enrollmentRequested') -or
        ($node -is [Management.Automation.Language.IfStatementAst] -and $node.Extent.Text.StartsWith('if ($enrollmentRequested -and'))
    },$true) | Sort-Object { $_.Extent.StartOffset })
    Assert ($selection.Count -eq 2) 'Enrollment selection is ambiguous.'
    $outer = @($ast.FindAll({param($node)
        $node -is [Management.Automation.Language.TryStatementAst] -and $node.Finally -and
        $node.Finally.Extent.Text.Contains('if ($sourceWork)')
    },$true))
    Assert ($outer.Count -eq 1) 'Installer cleanup is ambiguous.'
    $fixtureRoot = Join-Path $work ('agent-transaction-'+$Scenario)
    [IO.Directory]::CreateDirectory($fixtureRoot) | Out-Null
    $fixtureScript = Join-Path $fixtureRoot 'transaction.ps1'
    $fixturePrelude = @'
param($FixtureRoot,$Scenario)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$Lang='zh'; $Role='agent'; $version='4.1.23'; $WithAgent=$false; $Uninstall=$false
$RootDir=$FixtureRoot; $base=Join-Path $RootDir 'agent'
$InstallDir=Join-Path $base 'bin'; $ConfigDir=Join-Path $base 'config'; $DataDir=Join-Path $base 'data'
$BackupDir=Join-Path $base 'backups'; $work=Join-Path $FixtureRoot 'work'; $sourceWork=$null
foreach($path in @($InstallDir,$ConfigDir,$DataDir,$BackupDir,$work)){ [IO.Directory]::CreateDirectory($path)|Out-Null }
$binary=Join-Path $InstallDir 'oss-transfer-agent.exe'; $candidate=Join-Path $work 'candidate.exe'
$CliPath=Join-Path $InstallDir 'oss-transfer-cli.exe'; $cliCandidate=Join-Path $work 'cli.exe'
$config=Join-Path $ConfigDir 'service.json'; $metadata=Join-Path $InstallDir 'install.json'; $database=Join-Path $DataDir 'agent.db'
[IO.File]::WriteAllText($binary,'old-binary'); [IO.File]::WriteAllText($candidate,'new-binary')
[IO.File]::WriteAllText($CliPath,'old-cli'); [IO.File]::WriteAllText($cliCandidate,'new-cli')
[IO.File]::WriteAllText($config,'{"dataDirectory":"retained"}'); [IO.File]::WriteAllText($metadata,'old-metadata')
[IO.File]::WriteAllText($database,'old-identity|retained-task')
$existing=-not $Scenario.StartsWith('adopt-'); $AdoptConfig=if($existing){''}else{$config}; $autoAdopt=-not $existing
$retainedVersion=Join-Path $ConfigDir 'installed-version'
if ($autoAdopt) { [IO.File]::WriteAllText($retainedVersion,$version) }
$freshConfig=Join-Path $work 'fresh.json'; Copy-Item $config $freshConfig
$ServiceName='FixtureAgent'; $service=$true; $hadBinary=$true; $hadCli=$true; $hadCliSidecars=$false; $hadDataCLIConnections=$false
$cliChanged=$false; $changed=$false; $installationSucceeded=$false; $agentMaintenanceStarted=$false; $script:agentWaitingForMaster=$false; $enrollmentAttempted=$false
$enrollmentJoined=$false; $script:enrollmentOutput=''
$enrollmentPlan=if($Scenario -like '*-switch-*'){'switch'}else{''}
$switchStarted=$false; $switchToken=''
$backup=$null; $hadDatabaseBackup=$false; $wasRunning=$false; $oldService=$null; $script:logFile=Join-Path $DataDir 'service.log'
$script:events=[Collections.Generic.List[string]]::new(); $script:readyCalls=0
$MasterUrl=if($Scenario -eq 'missing-master'){''}else{'http://master.invalid:1688'}
$env:TRANSFER_JOIN_TOKEN=if($Scenario.StartsWith('ordinary-')){''}else{'fixture-invitation'}
function Get-InstallText($English,$Chinese){if($Lang -eq 'zh'){return $Chinese};return $English}
function Write-UTF8($Path,$Text){[IO.File]::WriteAllText($Path,$Text,[Text.UTF8Encoding]::new($false))}
function New-TemporaryBackup { $path=Join-Path $BackupDir 'attempt';[IO.Directory]::CreateDirectory($path)|Out-Null;return $path }
function Service-Record { return [PSCustomObject]@{StartName='LocalSystem';State='Running';PathName='old-service';StartMode='Auto';ExitCode=0;ServiceSpecificExitCode=0} }
function Get-Service {param($Name,$ErrorAction);return [PSCustomObject]@{Name=$Name} }
function Stop-OwnedService { $script:events.Add('stop') }
function Start-Service {param($Name);$script:events.Add('start') }
function Invoke-CimMethod {param($InputObject,$MethodName,$Arguments);return [PSCustomObject]@{ReturnValue=0} }
function Backup-CLIConnections {}
function Restore-CLIConnections {}
function Prepare-Start {}
function Publish-MasterPackages {}
function Show-InstallationSummary { $script:events.Add('success') }
function Show-InitialCredentials {}
function Finish-TemporaryBackup { $script:events.Add('finish') }
function Wait-Ready {
    $script:readyCalls++
    if($Scenario -like '*ready-failure' -and $script:readyCalls -eq 1){throw 'fixture startup failure'}
}
function Invoke-Native($Executable,[string[]]$Arguments) {
    if($Arguments -contains '--upgrade-maintenance') {
        $action=$Arguments[[Array]::IndexOf($Arguments,'--upgrade-maintenance')+1]
        $script:events.Add('maintenance-'+$action)
        if($Scenario -eq 'ordinary-401'){throw 'fixture maintenance HTTP 401'}
        if($Scenario -like 'ordinary-end-failure*' -and $action -eq 'end'){throw 'private end failure'}
    } elseif($Arguments -contains '--backup-state') {
        $script:events.Add('backup')
        $target=$Arguments[[Array]::IndexOf($Arguments,'--backup-state')+1]
        [IO.Directory]::CreateDirectory($target)|Out-Null; Copy-Item $database (Join-Path $target 'agent.db')
    } elseif($Arguments -contains '--restore-state') {
        $script:events.Add('restore')
        $source=$Arguments[[Array]::IndexOf($Arguments,'--restore-state')+1]
        Copy-Item (Join-Path $source 'agent.db') $database -Force
    } elseif($Arguments -contains '--switch-master') {
        $script:events.Add('switch')
        if($env:OSS_TRANSFER_JOIN_TOKEN -cne 'fixture-invitation'){throw 'Switch credential missing.'}
        Move-Item -LiteralPath $database -Destination ($database+'.previous')
        [IO.File]::WriteAllText($database,'new-cluster')
        return ($database+'.previous')
    } elseif($Arguments -contains '--rollback-master-switch') {
        $script:events.Add('undo-switch')
        if($env:OSS_TRANSFER_JOIN_TOKEN -cne 'fixture-invitation'){throw 'Rollback credential missing.'}
        Move-Item -LiteralPath $database -Destination ($database+'.incoming')
        Move-Item -LiteralPath ($database+'.previous') -Destination $database
    } elseif($Arguments -contains '--enroll-only') {
        $script:events.Add('enroll')
        if($env:OSS_TRANSFER_JOIN_TOKEN -cne 'fixture-invitation'){throw 'Join credential was not forwarded.'}
        [IO.File]::WriteAllText($database,'pending-identity|retained-task')
        if($Scenario -like '*enroll-failure'){throw 'fixture enrollment response lost'}
        if($Scenario -like '*enroll-rejected'){throw 'fixture enrollment rejected'}
        [IO.File]::WriteAllText($database,'new-identity|retained-task')
    } else { throw ('Unexpected binary call: '+($Arguments -join ' ')) }
}
# The installer keeps the Agent's explanation of a failed join.
function Invoke-Enrollment($Executable,[string[]]$Arguments) {
    $script:enrollmentOutput=if($Scenario -like '*enroll-rejected'){'enroll Agent: HTTP 403: Invalid or expired Agent invitation'}else{''}
    Invoke-Native $Executable $Arguments
}
$failure=''
try {
'@
    $fixtureSuffix = @'
} catch { $failure=$_.Exception.Message }
Write-Output ([PSCustomObject]@{
    failure=$failure;events=@($script:events);database=[IO.File]::ReadAllText($database)
    binary=[IO.File]::ReadAllText($binary);config=[IO.File]::ReadAllText($config);cli=[IO.File]::ReadAllText($CliPath)
    tokenPresent=([bool]$env:TRANSFER_JOIN_TOKEN -or [bool]$env:OSS_TRANSFER_JOIN_TOKEN)
    versionRetained=(Test-Path -LiteralPath $retainedVersion)
    backupPresent=($backup -and (Test-Path (Join-Path $backup 'database/agent.db')))
} | ConvertTo-Json -Compress)
'@
    $finishAgent=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Finish-AgentMaintenance'},$true)
    $fixtureSource=$fixturePrelude+"`n"+$finishAgent.Extent.Text+"`ntry {`n"+($selection.Extent.Text -join "`n")+"`n"+$transactionText+"`n} finally "+$outer[0].Finally.Extent.Text+"`n"+$fixtureSuffix
    [IO.File]::WriteAllText($fixtureScript,$fixtureSource,[Text.UTF8Encoding]::new($true))
    # Run the installer's actual mutation/catch/finally blocks in a child script.
    # Only Windows service calls and native binary behavior are substituted.
    $lines=@(& $fixtureScript $fixtureRoot $Scenario 3>&1 6>&1)
    $result=($lines[-1] | ConvertFrom-Json)
    # Warnings and host output before the summary, for the advice shown.
    $shown=@($lines | Select-Object -First ($lines.Count-1) | ForEach-Object { [string]$_ })
    $result | Add-Member -NotePropertyName output -NotePropertyValue ($shown -join "`n")
    Assert (-not $result.tokenPresent) 'Join token survived installer cleanup.'
    return $result
}

$Lang = 'en'
$script:checks = 0
$script:agentWaitingForMaster = $false
function Check([string]$Name,[ScriptBlock]$Action) {
    $script:responses = @{}; $script:requests.Clear()
    & $Action
    $script:checks++
    Write-Host "PASS $Name"
}
function Hash-Bytes([byte[]]$Bytes) {
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($sha.ComputeHash($Bytes))).Replace('-','').ToLowerInvariant() } finally { $sha.Dispose() }
}
$utf8 = [Text.UTF8Encoding]::new($false)
$githubAPI = 'https://api.github.com/repos/MoonWX/oss-transfer/releases/latest'
$jdoss = 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer'
$internal = 'https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer'
$githubURL = 'https://github.com/MoonWX/oss-transfer/releases/download/v4.1.5/oss-transfer-windows-amd64.zip'
$traceURL = 'https://www.cloudflare.com/cdn-cgi/trace'
$countryURL = 'https://ipinfo.io/country'
$fullCommit = 'a' * 40
$jdManifest = "format`toss-transfer-go-v1`nversion`t4.1.5`ncommit`t$fullCommit`n"
function GitHub-JSON([string]$Hash = ('b' * 64),[long]$Size = 123) {
    return (@{tag_name='v4.1.5';draft=$false;assets=@(@{name='oss-transfer-windows-amd64.zip';browser_download_url=$githubURL;digest="sha256:$Hash";size=$Size})} | ConvertTo-Json -Depth 6 -Compress)
}
function Add-JDOSS {
    $script:responses["$jdoss/latest/manifest.tsv"]=$jdManifest
    $script:responses["$jdoss/v4.1.5/manifest.tsv"]=$jdManifest
}
function New-TestArchive([string]$Fault='') {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $path = Join-Path $work ([Guid]::NewGuid().ToString('N')+'.zip')
    $files = @{}
    foreach ($role in @('master','agent','cli')) { $files["oss-transfer-$role.exe"]=$utf8.GetBytes("fixture-$role") }
    $platform = if ($Fault -eq 'platform') {'windows/arm64'} else {'windows/amd64'}
    $commit = if ($Fault -eq 'commit') {'short'} else {$fullCommit}
    $files['VERSION']=$utf8.GetBytes("Version: 4.1.5`nCommit: aaaaaaa`nFullCommit: $commit`nBuildTime: 2026-10-15T00:00:00Z`nPlatform: $platform`n")
    $sums = @($files.Keys | Sort-Object | ForEach-Object { (Hash-Bytes $files[$_])+'  '+$_ })
    if ($Fault -eq 'checksum-duplicate') { $sums += $sums[0] }
    $files['SHA256SUMS']=$utf8.GetBytes(($sums -join "`n")+"`n")
    if ($Fault -eq 'binary') { $files['oss-transfer-agent.exe']=$utf8.GetBytes('altered') }
    $archive = [IO.Compression.ZipFile]::Open($path,[IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($name in $files.Keys) {
            if ($Fault -eq 'missing' -and $name -eq 'oss-transfer-cli.exe') { continue }
            $entry = $archive.CreateEntry("oss-transfer-windows-amd64/$name")
            if ($Fault -eq 'symlink' -and $name -eq 'VERSION') { $entry.ExternalAttributes = (0xA000 -shl 16) }
            $stream = $entry.Open()
            try { $stream.Write($files[$name],0,$files[$name].Length) } finally { $stream.Dispose() }
        }
        if ($Fault -eq 'duplicate') {
            $entry = $archive.CreateEntry('oss-transfer-windows-amd64/VERSION')
            $stream = $entry.Open()
            try { $stream.Write($files['VERSION'],0,$files['VERSION'].Length) } finally { $stream.Dispose() }
        }
    } finally { $archive.Dispose() }
    $bytes=[IO.File]::ReadAllBytes($path)
    $script:responses[$githubURL]=$bytes
    $script:responses[$githubAPI]=GitHub-JSON (Hash-Bytes $bytes) $bytes.Length
    foreach ($path in @('install.sh','deploy/native/install.sh','deploy/native/Install.ps1')) {
        $script:responses["https://raw.githubusercontent.com/MoonWX/oss-transfer/$fullCommit/$path"]=$utf8.GetBytes('Pinned installer '+$path)
    }
    return Resolve-DownloadSource 'github' 'latest' 'amd64'
}
try {
    Check 'installer language honors explicit choice, inherited choice and locale' {
        Assert ((Resolve-InstallLanguage 'en' 'zh' 'zh-CN') -eq 'en') 'Explicit English was ignored.'
        Assert ((Resolve-InstallLanguage '' 'zh' 'en-US') -eq 'zh') 'Inherited Chinese was ignored.'
        Assert ((Resolve-InstallLanguage '' '' 'zh-TW') -eq 'zh') 'Chinese locale was not recognized.'
        Assert ((Resolve-InstallLanguage '' 'invalid' 'ja-JP') -eq 'en') 'Unknown language did not fall back to English.'
        $Lang = 'zh'
        Assert ((Get-InstallText 'Installation successful' '安装成功') -ceq '安装成功') 'Chinese completion text was lost.'
    }
    Check 'console address uses the actual port and replaces wildcard bindings' {
        Assert ((Get-MasterAccessUrl '0.0.0.0:18088' '10.1.2.3') -ceq 'http://10.1.2.3:18088') 'Wildcard IPv4 used the wrong address or port.'
        Assert ((Get-MasterAccessUrl '[::]:18089' '2001:db8::1') -ceq 'http://[2001:db8::1]:18089') 'IPv6 console URL is invalid.'
        Assert ((Get-MasterAccessUrl ':18090' '') -ceq 'http://localhost:18090') 'Missing local address did not preserve the listen port.'
        Assert ((Get-MasterAccessUrl '127.0.0.1:18091' '10.1.2.3') -ceq 'http://127.0.0.1:18091') 'Loopback-only binding was advertised remotely.'
        Assert ((Get-MasterAccessUrl '10.9.8.7:18092' '10.1.2.3') -ceq 'http://10.9.8.7:18092') 'An explicit listener address was replaced.'
    }
    Check 'Chinese completion reads the saved configuration and only this launch credentials' {
        $Lang = 'zh'; $Role = 'master'; $version = '4.1.22'; $ServiceName = 'TestMaster'
        $InstallDir = Join-Path $work 'master/bin'; $DataDir = Join-Path $work 'master/data'
        $config = Join-Path $work 'summary-config.json'; $CliPath = Join-Path $work 'cli.exe'
        [IO.File]::WriteAllText($config,'{"listen":"0.0.0.0:18088"}',[Text.UTF8Encoding]::new($false))
        function Get-LocalAccessAddress { return '10.1.2.3' }
        $script:logFile = Join-Path $work 'summary-service.log'
        [IO.File]::WriteAllText($script:logFile,"Initial password: old-password`nready`nInitial password: new-password`n",[Text.UTF8Encoding]::new($false))
        $script:startupLogLines = 2
        $summary = Show-InstallationSummary 6>&1 | Out-String
        Assert ($summary.Contains('安装成功：master 4.1.22') -and $summary.Contains('访问地址：http://10.1.2.3:18088')) 'Completion missed the actual configured address.'
        Assert ($summary.Contains('限制来源 IP')) 'Wildcard listener omitted the access warning.'
        Assert ($summary.Contains('数据目录：') -and $summary.Contains('配置文件：') -and $summary.Contains('日志：')) 'Completion paths were not localized.'
        $credentials = Show-InitialCredentials 6>&1 | Out-String
        Assert ($credentials.Contains('初始管理员：admin') -and $credentials.Contains('初始密码：new-password')) 'This launch credentials were not localized.'
        Assert (-not $credentials.Contains('old-password')) 'Previous credentials were exposed.'
        $script:startupLogLines = 3
        Assert ([string]::IsNullOrWhiteSpace((Show-InitialCredentials 6>&1 | Out-String))) 'Reinstall repeated a previous initial password.'
        $Lang = 'en'
        Assert ((Show-InstallationSummary 6>&1 | Out-String).Contains('Web console: http://10.1.2.3:18088')) 'English summary lost the console URL.'
        [IO.File]::WriteAllText($config,'{}',[Text.UTF8Encoding]::new($false))
        Assert ((Show-MasterAccess 6>&1 | Out-String).Contains('http://10.1.2.3:1685')) 'Older configuration without listen did not use the backend default.'
        [IO.File]::WriteAllText($config,'{"listen":"[::]:18088"}',[Text.UTF8Encoding]::new($false))
        Assert ((Show-MasterAccess 6>&1 | Out-String).Contains('Restrict access')) 'IPv6 wildcard listener omitted the access warning.'
        [IO.File]::WriteAllText($config,'{"listen":"[::1]:18088"}',[Text.UTF8Encoding]::new($false))
        Assert (-not (Show-MasterAccess 6>&1 | Out-String).Contains('Restrict access')) 'Loopback listener advertised exposure on all interfaces.'
    }
    Check 'local Agent credential check bypasses proxies and rejects redirects' {
        foreach ($origin in @('http://127.0.0.1:1685','http://[::1]:1685')) {
            $request = New-LocalAgentCheck $origin
            Assert ($null -eq $request.Proxy -and -not $request.AllowAutoRedirect) 'Local membership check may leak the Agent token.'
            Assert ($request.RequestUri.AbsoluteUri -ceq ($origin+'/api/auth/current')) 'Local membership check changed the published Master address.'
        }
        function New-LocalAgentCheck {
            $request = [PSCustomObject]@{ Headers=@{} }
            $request | Add-Member ScriptMethod GetResponse {
                $response = [PSCustomObject]@{ StatusCode=302 }
                $response | Add-Member ScriptMethod Dispose {}
                return $response
            }
            return $request
        }
        Reject { Get-LocalAgentMembership 'http://127.0.0.1:1685' 'fixture' } 'Unexpected status'
    }
    Check 'combined installation prints Master credentials once even when the Agent step fails' {
        $combined = @($ast.FindAll({param($node)
            $node -is [Management.Automation.Language.IfStatementAst] -and $node.Extent.Text.StartsWith("if (`$installationSucceeded -and `$Role -eq 'master' -and `$WithAgent)")
        },$true))
        $initial = @($ast.FindAll({param($node)
            $node -is [Management.Automation.Language.IfStatementAst] -and $node.Extent.Text.StartsWith("if (-not (`$Role -eq 'master' -and `$WithAgent))")
        },$true))
        Assert ($combined.Count -eq 1 -and $initial.Count -eq 1) 'Installation summary paths are ambiguous.'
        $Lang='en'; $Role='master'; $WithAgent=$true; $installationSucceeded=$true
        $RootDir=Join-Path $work 'combined-root'; $rootExplicit=$true
        $InstallDir=Join-Path $RootDir 'master/bin'; $DataDir=Join-Path $RootDir 'master/data'
        $ServiceName='TestMaster'; $CliPath=Join-Path $work 'cli.exe'; $StartupTimeout=120; $arch='amd64'; $PackageDir=$work
        $config=Join-Path $work 'combined-config.json'
        [IO.File]::WriteAllText($config,'{"listen":"127.0.0.1:18088"}',[Text.UTF8Encoding]::new($false))
        $masterLog=Join-Path $work 'combined-master.log'
        [IO.File]::WriteAllText($masterLog,"Initial password: previous-secret`nInitial password: this-launch-secret`n",[Text.UTF8Encoding]::new($false))
        $script:logFile=$masterLog; $script:startupLogLines=1
        $fixturePath=Join-Path $work 'combined-child-scope.ps1'
        $credentialFunction=$ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Show-InitialCredentials'},$true)[0].Extent.Text
        $fixturePrelude=@'
param([string]$Role='master')
if ($Role -eq 'agent') {
    $script:logFile='agent-log'; $script:startupLogLines=999
    if ($env:OSS_TRANSFER_FIXTURE_AGENT_FAIL -eq '1') { throw 'fixture Agent startup failed' }
    return
}
$script:logFile=$masterLog; $script:startupLogLines=1
'@
        $fixtureSource=$fixturePrelude+"`n"+$credentialFunction+"`n"+$initial[0].Extent.Text+"`n"+$combined[0].Extent.Text+"`n"+
            'if ($script:logFile -cne $masterLog -or $script:startupLogLines -ne 1 -or $Role -ne "master") { throw "Master scope changed" }'
        [IO.File]::WriteAllText($fixturePath,$fixtureSource,[Text.UTF8Encoding]::new($true))
        function Get-LocalAccessAddress { return '127.0.0.1' }
        function Read-PublishedMasterOrigin { if ($scenario -eq 'prepare-failure') { throw 'fixture Agent preparation failed' }; return 'http://127.0.0.1:18088' }
        function Invoke-Native {
            Assert ($env:NO_PROXY -ceq '*') 'Local invitation used the download proxy.'
            if ($scenario -eq 'invite-failure') { throw 'fixture Agent invitation failed' }
            return '{"success":true,"data":{"inviteToken":"fixture-invitation"}}'
        }
        $savedProgramFiles=$env:ProgramFiles
        $previousNoProxy=$env:NO_PROXY
        try {
            $env:ProgramFiles=$work
            $env:NO_PROXY='mirror.example.test'
            foreach ($scenario in @('success','agent-failure','prepare-failure','invite-failure')) {
                $env:OSS_TRANSFER_FIXTURE_AGENT_FAIL=if($scenario -eq 'agent-failure'){'1'}else{'0'}
                $output = & {
                    try { & $fixturePath } catch { Write-Output ('Caught: '+$_.Exception.Message) }
                } 6>&1 | Out-String
                Assert (([regex]::Matches($output,'Initial password:')).Count -eq 1) "Credentials were repeated or lost for $scenario."
                Assert ($output.Contains('this-launch-secret') -and -not $output.Contains('previous-secret')) "Wrong launch credentials for $scenario."
                Assert ($output.Contains('Web console: http://127.0.0.1:18088')) "Master URL was lost for $scenario."
                Assert ($script:logFile -ceq $masterLog -and $script:startupLogLines -eq 1 -and $Role -eq 'master') 'Agent child script overwrote Master scope.'
                if($scenario -eq 'success') { Assert ($output.Contains('Master and local Agent installed successfully.')) "Combined installation did not finish: $output" }
                else { Assert ($output.Contains('Caught: fixture Agent')) "Expected Agent failure did not occur: $scenario." }
                Assert ($env:NO_PROXY -ceq 'mirror.example.test') 'Local invitation changed download proxy settings.'
            }
        } finally {
            $env:ProgramFiles=$savedProgramFiles
            $env:NO_PROXY=$previousNoProxy
            Remove-Item Env:OSS_TRANSFER_FIXTURE_AGENT_FAIL -ErrorAction SilentlyContinue
        }
    }
    Check 'Agent switch preflight keeps credentials private and protects pending enrollment' {
        $candidate = 'fixture.exe'
        $sourceConfig = 'fixture.json'
        $Lang = 'en'
        $MasterUrl = 'http://master.invalid:1685'
        $Yes = $true
        $SwitchMaster = $true
        function Invoke-Enrollment($Driver,$Arguments) {
            Assert ($env:OSS_TRANSFER_JOIN_TOKEN -ceq 'fixture-invitation') 'The invitation was not available to the Agent.'
            Assert ($Arguments -notcontains 'fixture-invitation' -and $Arguments -contains '--plan-enrollment') 'The invitation appeared on the command line.'
            if ($reply -eq 'failure') { $script:enrollmentOutput='HTTP 403'; throw 'failed' }
            return $reply
        }
        $originalToken = $env:TRANSFER_JOIN_TOKEN
        try {
            $env:TRANSFER_JOIN_TOKEN='fixture-invitation'
            $reply="switch`t$MasterUrl"
            Assert ((Get-AgentPlan 'check') -eq 'switch') 'A rebuilt Master at the original address was ignored.'
            Assert ($script:enrollmentOrigin -eq $MasterUrl) 'The old Master origin was lost.'
            $reply="inspect`t"
            Assert ((Get-AgentPlan 'check') -eq 'inspect') 'Missing local grant must defer to offline inspection.'
            Reject { Get-AgentPlan 'offline' } 'Invalid Agent enrollment plan'
            $reply="pending`t$MasterUrl"
            Reject { Get-AgentPlan 'check' } 'Finish the first enrollment'
            $reply="legacy`t$MasterUrl"
            Reject { Get-AgentPlan 'check' } 'Update the Master'
            $reply='failure'
            Reject { Get-AgentPlan 'check' } 'Invalid or expired'
            Assert (-not $env:OSS_TRANSFER_JOIN_TOKEN) 'An invitation leaked after failed preflight.'
        } finally {
            $env:TRANSFER_JOIN_TOKEN=$originalToken
        }
    }
    Check 'Agent switch avoids copying the old database and rolls back a failed start' {
        foreach ($mode in @('existing','adopt')) {
            $result=Invoke-AgentInstallFixture ($mode+'-switch-success')
            Assert (-not $result.failure) "Switch failed: $($result.failure)"
            Assert (($result.events -join ',') -eq 'stop,switch,start,success,finish') "Unexpected switch sequence: $($result.events)"
            Assert ($result.database -ceq 'new-cluster') 'The switch reused the old database.'
            $result=Invoke-AgentInstallFixture ($mode+'-switch-ready-failure')
            Assert ($result.failure -eq 'fixture startup failure') 'A failed first start was hidden.'
            Assert ($result.database -ceq 'old-identity|retained-task') 'Rollback did not restore the original Agent.'
            Assert ($result.events -contains 'undo-switch' -and $result.events -notcontains 'backup') 'Expected a reversible switch without copying the database.'
            Assert ($result.binary -ceq 'old-binary' -and $result.cli -ceq 'old-cli') 'Rollback did not restore programs.'
        }
    }
    Check 'Agent rejoin replaces revoked identity after backup and preserves task data' {
        foreach ($scenario in @('existing-success','adopt-success')) {
            $result=Invoke-AgentInstallFixture $scenario
            Assert (-not $result.failure) "Join failed: $($result.failure)"
            Assert (-not $result.versionRetained) 'Successful reinstall left a stale version marker.'
            Assert (($result.events -join ',') -eq 'stop,backup,enroll,start,success,finish') "Unexpected rejoin order: $($result.events)"
            Assert ($result.database -ceq 'new-identity|retained-task') 'Enrollment lost task data.'
        }
    }
    Check 'Agent rejoin retains pending or accepted identity when installation fails' {
        foreach ($scenario in @('existing-enroll-failure','adopt-enroll-failure','existing-ready-failure','adopt-ready-failure')) {
            $result=Invoke-AgentInstallFixture $scenario
            Assert ($result.failure -like 'fixture *') 'Enrollment/startup failure was hidden.'
            if ($scenario.StartsWith('adopt-')) { Assert $result.versionRetained 'Failed reinstall lost the retained version guard.' }
            Assert (-not ($result.events -contains 'restore')) 'Rollback replaced a potentially accepted identity.'
            $identity=if($scenario -like '*enroll-failure'){'pending'}else{'new'}
            Assert ($result.database -ceq "$identity-identity|retained-task") 'Rollback lost enrollment state or task data.'
            Assert ($result.binary -ceq 'old-binary' -and $result.cli -ceq 'old-cli' -and $result.config -ceq '{"dataDirectory":"retained"}') 'Original binary/configuration/CLI were not restored.'
            Assert ($result.backupPresent -and -not ($result.events -contains 'success')) 'Failed enrollment was marked successful or lost its backup.'
        }
    }
    Check 'Agent join refused by the Master is explained by its reason, not as a connection or startup error' {
        $result=Invoke-AgentInstallFixture 'existing-enroll-rejected'
        Assert ($result.failure -ceq 'fixture enrollment rejected') 'Rejected join was hidden.'
        Assert ($result.output.Contains('Master 拒绝了加入凭证') -and $result.output.Contains('重新生成加入命令')) "Rejected join was not explained: $($result.output)"
        Assert (-not $result.output.Contains('请检查 Master 连接') -and -not $result.output.Contains('Startup error')) "Rejected join was blamed on the connection or startup: $($result.output)"
        $result=Invoke-AgentInstallFixture 'existing-enroll-failure'
        Assert ($result.output.Contains('将以同一身份重试') -and -not $result.output.Contains('Master 拒绝')) "Unconfirmed join lost its retry advice: $($result.output)"
        $result=Invoke-AgentInstallFixture 'existing-ready-failure'
        Assert ($result.output.Contains('Agent 已加入集群')) "A failure after the join was blamed on the join: $($result.output)"
    }
    Check 'older releases are recognized by SemVer precedence, as on Linux and macOS' {
        foreach ($case in @(@('4.1.46','4.1.47-beta.1',$true),@('4.1.47-beta.1','4.1.47',$true),@('4.1.47-beta.2','4.1.47-beta.10',$true),@('4.1.47-beta','4.1.47-beta.1',$true),@('4.1.47-1','4.1.47-alpha',$true),@('4.1.9','4.1.10',$true),
                             @('4.1.47','4.1.47',$false),@('4.1.47','4.1.47-beta.1',$false),@('4.2.0','4.1.99',$false),@('4.1.47-rc.1','4.1.47-beta.9',$false),@('dev','4.1.47',$false),@('4.1.47',''),@('4.1.47','4.1',$false))) {
            $expected=if($case.Count -gt 2){$case[2]}else{$false}
            Assert ((Test-OlderRelease $case[0] $case[1]) -eq $expected) "Test-OlderRelease $($case[0]) $($case[1]) is not $expected."
        }
        Assert ((Get-RecordedVersion ([PSCustomObject]@{role='agent'})) -ceq '') 'A record without a version named one.'
        Assert ((Get-RecordedVersion ([PSCustomObject]@{version='4.1.47-beta.1'})) -ceq '4.1.47-beta.1') 'The recorded version was lost.'
    }
    Check 'an older release is refused before anything is downloaded or changed unless confirmed or forced' {
        $check=@($ast.FindAll({param($node)
            $node -is [Management.Automation.Language.IfStatementAst] -and $node.Extent.Text.StartsWith('if ($recordedVersion -and (Test-OlderRelease')
        },$true))
        Assert ($check.Count -eq 1) 'Downgrade check is ambiguous.'
        $guard=[ScriptBlock]::Create('param($version,$recordedVersion,$ServiceName,$Yes,$Force,$Lang) '+$check[0].Extent.Text+'; "continued"')
        $refused=$null
        try { & $guard '4.1.46' '4.1.47-beta.1' 'OSSTransferMaster' $true $false 'en' | Out-Null } catch { $refused=$_.Exception.Message }
        Assert ($refused -and $refused.Contains('last used by 4.1.47-beta.1') -and $refused.Contains('-Force')) "Noninteractive downgrade was not refused: $refused"
        Assert ((& $guard '4.1.46' '4.1.47-beta.1' 'OSSTransferMaster' $true $true 'en' 3>$null) -ceq 'continued') '-Force did not allow the downgrade.'
        Assert ((& $guard '4.1.47' '4.1.47-beta.1' 'OSSTransferMaster' $true $false 'en') -ceq 'continued') 'An upgrade was refused.'
        $download=$ast.Find({param($node) $node -is [Management.Automation.Language.AssignmentStatementAst] -and $node.Left.Extent.Text -eq '$filename'},$true)
        Assert ($check[0].Extent.StartOffset -lt $download.Extent.StartOffset) 'The downgrade check runs after the download starts.'
    }
    Check 'Agent accepts a waiting record only on ordinary in-place upgrades' {
        $wait=$ast.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Wait-Ready'},$true)
        . ([ScriptBlock]::Create($wait.Extent.Text))
        function Service-Record { return [PSCustomObject]@{ProcessId=812;State='Running'} }
        function Start-Sleep { param($Seconds) throw 'Probe did not finish in one attempt.' }
        function Test-StartupRecord {
            $script:probes.Add($args[2])
            Assert (($args -join ' ') -ceq "--config agent.json $($args[2]) --expect-pid 812 --expect-launch-id $script:launchId") 'The startup probe was not bound to this PID and launch.'
            if ($args[2] -eq '--check-ready') { $global:LASTEXITCODE=1 }
            else { $global:LASTEXITCODE=0 }
        }
        $binary='Test-StartupRecord'; $config='agent.json'; $StartupTimeout=10; $ServiceName='test'
        $script:readyFile=Join-Path $work 'agent-waiting'
        [IO.File]::WriteAllText($script:readyFile,'fixture')
        $script:launchId='a'*64
        foreach ($case in @('upgrade','first','rejoin','master')) {
            $Role=if ($case -eq 'master') { 'master' } else { 'agent' }
            $existing=$case -ne 'first'
            $enrollmentRequested=$case -eq 'rejoin'
            $script:probes=[Collections.Generic.List[string]]::new()
            $script:agentWaitingForMaster=$false
            if ($case -eq 'upgrade') {
                Wait-Ready
                Assert ($script:agentWaitingForMaster -and ($script:probes -join ',') -ceq '--check-ready,--check-waiting-for-master') 'Existing Agent did not accept verified local startup.'
            } else {
                Reject { Wait-Ready } 'Probe did not finish'
                Assert (-not $script:agentWaitingForMaster -and ($script:probes -join ',') -ceq '--check-ready') "Unconfirmed startup accepted for $case."
            }
        }
    }
    Check 'Agent upgrades try maintenance, retain identity and restore the database on failure' {
        $result=Invoke-AgentInstallFixture 'ordinary-success'
        Assert (-not $result.failure -and ($result.events -join ',') -eq 'maintenance-begin,stop,backup,start,maintenance-end,success,finish') 'Ordinary upgrade bypassed maintenance.'
        Assert ($result.database -ceq 'old-identity|retained-task') 'Ordinary upgrade re-enrolled the Agent.'
        $result=Invoke-AgentInstallFixture 'ordinary-401'
        Assert (-not $result.failure -and ($result.events -join ',') -eq 'maintenance-begin,stop,backup,start,success,finish') 'Unavailable maintenance prevented the local upgrade or was incorrectly ended.'
        Assert ($result.database -ceq 'old-identity|retained-task' -and $result.backupPresent) 'Local upgrade lost the database or backup.'
        Assert ($result.output.Contains('其他节点可能接管任务') -and -not $result.output.Contains('fixture maintenance HTTP 401')) 'Missing or unsafe takeover advice.'
        $result=Invoke-AgentInstallFixture 'ordinary-end-failure'
        Assert (-not $result.failure -and $result.output.Contains('自动解除') -and -not $result.output.Contains('private end failure')) 'Failed maintenance release aborted the installation.'
        $result=Invoke-AgentInstallFixture 'ordinary-ready-failure'
        Assert ($result.failure -ceq 'fixture startup failure' -and $result.events -contains 'restore') 'Ordinary rollback omitted database restoration.'
        Assert ($result.database -ceq 'old-identity|retained-task') 'Ordinary rollback lost retained tasks.'
        $result=Invoke-AgentInstallFixture 'missing-master'
        Assert ($result.failure.Contains('-MasterUrl') -and $result.events.Count -eq 0) 'Join without a Master changed the installation.'
    }
    Check 'noninteractive first Master includes Agent but reinstall does not add one' {
        $selection=@($ast.FindAll({param($node)
            $node -is [Management.Automation.Language.IfStatementAst] -and
            $node.Extent.Text.StartsWith("if (`$Role -eq 'master' -and -not `$Upgrade -and -not `$AdoptConfig -and -not `$WithAgent")
        },$true))
        Assert ($selection.Count -eq 1) 'Local Agent choice is ambiguous.'
        $choice=[ScriptBlock]::Create($selection[0].Extent.Text)
        $Role='master'; $Yes=$true; $Upgrade=$false; $AdoptConfig=''; $WithAgent=$false; $WithoutAgent=$false
        . $choice
        Assert $WithAgent 'Fresh noninteractive Master omitted its default Agent.'
        $WithAgent=$false; $Upgrade=$true
        . $choice
        Assert (-not $WithAgent) 'Upgrade unexpectedly added an Agent.'
        $Upgrade=$false; $AdoptConfig='retained-config.json'
        . $choice
        Assert (-not $WithAgent) 'Data recovery unexpectedly added an Agent.'
        $AdoptConfig=''; $WithoutAgent=$true
        . $choice
        Assert (-not $WithAgent) 'Explicit Master-only selection was ignored.'
    }
    Check 'local Agent root follows the selected Master instead of another default cluster' {
        $default='C:\ProgramData\OSS Transfer'
        $legacy='C:\Program Files\OSS Transfer\master'
        Assert ((Resolve-LocalAgentRoot $default $false 'D:\cluster\master\bin' $legacy) -ceq 'D:\cluster') 'Custom Master root was ignored.'
        Assert ((Resolve-LocalAgentRoot $default $false 'D:\tools\master-bin' $legacy) -ceq 'D:\tools\oss-transfer-local-agent') 'Flat custom Master used the default cluster.'
        Assert ((Resolve-LocalAgentRoot 'E:\explicit' $true 'D:\cluster\master\bin' $legacy) -ceq 'E:\explicit') 'Explicit root was ignored.'
        Assert ((Resolve-LocalAgentRoot $default $false $legacy $legacy) -ceq $default) 'Legacy layout changed root.'
        Assert ((Resolve-LocalAgentRoot $default $false ($default+'\master\bin') $legacy) -ceq $default) 'Default layout changed root.'
    }
    Check 'local Agent uses the published Master origin including IPv6' {
        $data=Join-Path $work 'published-master'
        [IO.Directory]::CreateDirectory($data) | Out-Null
        $connection=Join-Path $data 'cli-cluster.json'
        foreach ($origin in @('http://[::1]:1698','http://127.0.0.1:1685','http://10.1.0.43:1688')) {
            [IO.File]::WriteAllText($connection,(@{role='master';masterUrl=$origin}|ConvertTo-Json))
            Assert ((Read-PublishedMasterOrigin $data) -ceq $origin) 'Installer guessed a different Master origin.'
            Assert (Test-MasterPackageUrl ($origin+'/api/agents/bootstrap/once/files') $origin) 'Published origin was rejected for package download.'
        }
        [IO.File]::WriteAllText($connection,'{"role":"agent","masterUrl":"http://127.0.0.1:1685"}')
        Reject { Read-PublishedMasterOrigin $data } 'not published correctly'
    }
    Check 'Master downloads stay inside the selected invitation' {
        $origin = 'http://10.1.0.43:1688'
        $source = $origin+'/api/agents/bootstrap/abc_DEF-123/files'
        Assert (Test-MasterPackageUrl $source $origin) 'Private Master URL was rejected.'
        Assert (Test-ReleaseDownloadUrl ($source+'/Install.ps1') $source $origin) 'Master installer download was rejected.'
        foreach ($other in @('http://10.1.0.44:1688','http://10.1.0.43:1685','https://10.1.0.43:1688','http://user:pass@10.1.0.43:1688')) {
            Assert (-not (Test-MasterPackageUrl ($other+'/api/agents/bootstrap/abc/files') $origin)) 'Another origin was trusted.'
        }
        foreach ($other in @($origin+'/other/files', $source+'?token=other', $source+'#fragment', $source+'/../other')) {
            Assert (-not (Test-MasterPackageUrl $other $origin)) 'Invalid package source was trusted.'
        }
        foreach ($target in @('https://elsewhere.example/Install.ps1', $origin+'/api/agents/bootstrap/other/files/Install.ps1', $source+'/../Install.ps1', $source+'/folder/Install.ps1')) {
            Assert (-not (Test-ReleaseDownloadUrl $target $source $origin)) 'Invitation download escaped its source.'
        }
        Assert (Test-ReleaseDownloadUrl 'https://github.com/file.zip' 'https://mirror.example/v4.1.21' '') 'Original HTTPS source stopped working.'
    }
    Check 'startup commit is atomic and failures only pause scan cleanup' {
        $script:readyFile = Join-Path $work 'ready'
        $script:launchId = 'a' * 64
        $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
        $message = Commit-Start 3>&1 | Out-String
        Assert ([string]::IsNullOrWhiteSpace($message)) 'First startup commit emitted a warning.'
        Assert $script:startupCommitted 'First startup was not marked committed.'
        $committed = $script:readyFile+'.committed'
        Assert ([IO.File]::ReadAllText($committed) -ceq ($script:launchId+"`n")) 'Startup nonce was not committed.'
        $script:launchId = 'b' * 64
        $message = Commit-Start 3>&1 | Out-String
        Assert ([string]::IsNullOrWhiteSpace($message)) 'Replacing the startup commit emitted a warning.'
        Assert $script:startupCommitted 'Replacement startup was not marked committed.'
        Assert ([IO.File]::ReadAllText($committed) -ceq ($script:launchId+"`n")) 'Previous startup commit was not replaced.'
        Assert (@(Get-ChildItem -LiteralPath $work | Where-Object { $_.Name.StartsWith('ready.committed.',[StringComparison]::Ordinal) }).Count -eq 0) 'Successful commit left temporary files.'
        $savedWarningPreference = $WarningPreference
        $savedWrite = ${function:Write-UTF8}
        function Write-UTF8([string]$Path,[string]$Text) { throw 'Injected disk write failure.' }
        try {
            $script:launchId = 'c' * 64
            $WarningPreference = 'Stop'
            $message = Commit-Start 3>&1 | Out-String
            Assert ($message -match 'service remains available') 'Commit failure did not warn.'
            Assert (-not $script:startupCommitted) 'Failed commit kept a previous success flag.'
            Assert ([IO.File]::ReadAllText($committed) -ceq (('b' * 64)+"`n")) 'Failed commit altered the old marker.'
        } finally {
            $WarningPreference = $savedWarningPreference
            Set-Item function:Write-UTF8 $savedWrite
        }
        Remove-Item -LiteralPath $committed
        [IO.Directory]::CreateDirectory($committed) | Out-Null
        $message = Commit-Start 3>&1 | Out-String
        Assert ($message -match 'service remains available') 'Non-file commit target was not rejected.'
        Assert (-not $script:startupCommitted) 'Non-file commit target was marked successful.'
        Assert (Test-Path -LiteralPath $committed -PathType Container) 'Non-file commit target was replaced.'
        Remove-Item -LiteralPath $committed
    }
    Check 'Windows PowerShell 5 commits the first startup and consecutive upgrades' {
        $commitFunctions = @('Commit-Start','Write-UTF8','Assert-DirectoryPath','Assert-RegularFile','Protect-File')
        $definitions = @($ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -in $commitFunctions},$true) | ForEach-Object { $_.Extent.Text }) -join "`n"
        $testScript = Join-Path $work 'startup-commit.ps1'
        $testBody = @'
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$script:readyFile = Join-Path $PSScriptRoot 'legacy-ready'
$committed = $script:readyFile+'.committed'
try {
    foreach ($nonce in @('a','b','c')) {
        $script:launchId = $nonce * 64
        $message = Commit-Start 3>&1 | Out-String
        if (-not [string]::IsNullOrWhiteSpace($message)) { throw ('Startup confirmation warned: '+$message) }
        if ([IO.File]::ReadAllText($committed) -cne ($script:launchId+"`n")) { throw 'Startup commit did not contain the current launch nonce.' }
        if (@(Get-ChildItem -LiteralPath $PSScriptRoot | Where-Object { $_.Name.StartsWith('legacy-ready.committed.',[StringComparison]::Ordinal) }).Count -ne 0) { throw 'Startup commit left temporary files.' }
    }
} finally { Remove-Item -LiteralPath $committed -Force -ErrorAction SilentlyContinue }
'@
        [IO.File]::WriteAllText($testScript,$definitions+"`n"+$testBody,$utf8)
        & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $testScript
        if ($LASTEXITCODE -ne 0) { throw 'Windows PowerShell startup commit regression.' }
    }
    Check 'backup maintenance uses the candidate and failures do not abort installation' {
        $candidate = Join-Path $work 'candidate.exe'
        $BackupDir = Join-Path $work 'backup directory'
        $backup = Join-Path $BackupDir 'upgrade-1'
        $config = Join-Path $work 'config directory\service.json'
        $script:maintenanceCalls = [Collections.Generic.List[object]]::new()
        $script:maintenanceFailure = $false
        $savedWarningPreference = $WarningPreference
        function Invoke-Native([string]$Executable,[string[]]$Arguments) {
            $script:maintenanceCalls.Add(@{Executable=$Executable; Arguments=$Arguments})
            if ($script:maintenanceFailure) { throw 'Native command failed (exit 7).' }
            if ($Arguments[1] -eq 'complete') { return '{"completed":"upgrade-1"}' }
            return '{"removed":[],"count":0,"freedBytes":0}'
        }
        try {
            Maintain-Backups 'complete'
            $call = $script:maintenanceCalls[0]
            Assert ($call.Executable -ceq $candidate) 'Maintenance did not use the candidate binary.'
            Assert (($call.Arguments -join '|') -ceq (@('--backup-maintenance','complete','--backup-dir',$BackupDir,'--config',$config,'--backup-entry','upgrade-1') -join '|')) 'Maintenance arguments or backup entry changed.'
            Maintain-Backups 'prune'
            Assert ($script:maintenanceCalls[1].Arguments -notcontains '--backup-entry') 'Prune was limited to one backup.'
            $script:maintenanceFailure = $true
            $WarningPreference = 'Stop'
            $maintenanceWarning = Maintain-Backups 'complete' 3>&1 | Out-String
            Assert ($maintenanceWarning -match 'Could not finish upgrade backup maintenance') 'Maintenance failure did not warn.'
            $maintenanceWarning = Maintain-Backups 'prune' 3>&1 | Out-String
            Assert ($maintenanceWarning -match 'Could not finish upgrade backup maintenance') 'Cleanup failure did not warn.'
        } finally { $WarningPreference = $savedWarningPreference; Remove-Item function:Invoke-Native }
    }
    Check 'backup space arithmetic exceeds 32-bit file sizes' {
        $BackupDir = Join-Path $work 'backups'
        Assert-BackupSpace ([long](5GB+64MB)) ([long](6GB))
        Reject { Assert-BackupSpace ([long](5GB+64MB)) ([long](2GB)) } '5184 MiB'
        Reject { Assert-BackupSpace ([long](5GB+64MB)) ([long](2GB)) } 'The service has not been stopped'
    }
    Check 'managed installation roots keep backups local without inheriting historical backup paths' {
        $customRoot = Join-Path $work 'custom-cluster-root'
        $roleBase = Join-Path $customRoot 'master'
        $directory = Join-Path $roleBase 'bin'
        $record = [PSCustomObject]@{role='master'; config=(Join-Path (Join-Path $roleBase 'config') 'service.json'); dataDir=(Join-Path $roleBase 'data'); backupDir=(Join-Path $work 'old-shared-backups')}
        Assert ((Read-InstallationRoot $record $directory) -ceq '') 'Legacy metadata acquired a new root.'
        $default = Join-Path (Join-Path $env:ProgramData 'OSS Transfer/master') 'backups'
        Assert ((Resolve-BackupDirectory '' 'master' (Read-InstallationRoot $record $directory)) -ceq $default) 'Upgrade reused a historical backup location.'
        $record | Add-Member -NotePropertyName rootDir -NotePropertyValue $customRoot
        $savedRoot = Read-InstallationRoot $record $directory
        Assert ($savedRoot -ceq $customRoot) 'Managed root was not preserved.'
        Assert ((Resolve-BackupDirectory '' 'master' $savedRoot) -ceq (Join-Path $roleBase 'backups')) 'Managed root lost its local backup directory.'
        $requested = Join-Path $work 'explicit-backups'
        Assert ((Resolve-BackupDirectory $requested 'master' $savedRoot) -ceq $requested) 'Explicit backup directory was ignored.'
        Reject { Read-InstallationRoot $record (Join-Path $work 'different-bin') } 'Recorded installation root does not match'
        $record.dataDir = Join-Path $work 'different-data'
        Reject { Read-InstallationRoot $record $directory } 'Recorded installation root does not match'
    }
    Check 'temporary backups default to this host and preflight leaves no probe' {
        $default = Join-Path (Join-Path $env:ProgramData 'OSS Transfer\master') 'backups'
        Assert ((Resolve-BackupDirectory '' 'master') -ceq $default) 'Default backup path is not local ProgramData.'
        $BackupDir = Join-Path $work 'explicit-backup-root'
        Assert ((Resolve-BackupDirectory $BackupDir 'master') -ceq $BackupDir) 'Explicit backup path changed.'
        Prepare-BackupDirectory
        Assert (Test-Path -LiteralPath $BackupDir -PathType Container) 'Backup preflight did not create the directory.'
        Assert (@(Get-ChildItem -LiteralPath $BackupDir -Force).Count -eq 0) 'Backup write probe was retained.'
        $BackupDir = Join-Path $work 'blocked-backup-root'
        Write-UTF8 $BackupDir 'keep'
        Reject { Prepare-BackupDirectory } 'Directory is a link or non-directory'
        Assert ([IO.File]::ReadAllText($BackupDir) -ceq 'keep') 'Backup preflight modified an existing non-directory.'
    }
    Check 'confirmed first installs remove only this attempt CLI and adoption backups' {
        $BackupDir = Join-Path $work 'first-install-backups'
        $ServiceName = 'OSSTransferQA'
        $script:readyFile = Join-Path $work 'first-install-ready'
        $script:launchId = 'f' * 64
        $installationSucceeded = $true
        $existing = $false
        Prepare-BackupDirectory
        $retained = Join-Path $BackupDir 'old-incomplete'
        Protect-Directory $retained
        Write-UTF8 (Join-Path $retained 'database') 'old rollback data'
        foreach ($files in @(@('cli.exe'),@('database','database.key','service.json','cli.exe'))) {
            $backup = New-TemporaryBackup
            foreach ($file in $files) { Write-UTF8 (Join-Path $backup $file) 'this attempt' }
            Finish-TemporaryBackup
            Assert $script:startupCommitted 'Successful installation did not commit its startup.'
            Assert (-not (Test-Path -LiteralPath $backup)) 'Successful first installation kept its temporary backup.'
            Assert ([IO.File]::ReadAllText((Join-Path $retained 'database')) -ceq 'old rollback data') 'Another rollback backup was removed.'
        }
        $backup = $retained
        $message = Remove-TemporaryBackup 3>&1 | Out-String
        Assert ($message -match 'does not belong') 'Deletion accepted a backup from another attempt.'
        Assert (Test-Path -LiteralPath $retained) 'Deletion changed an unowned backup.'
    }
    Check 'failed startup confirmation retains the backup without completion or pruning' {
        $BackupDir = Join-Path $work 'unconfirmed-backups'
        $ServiceName = 'OSSTransferQA'
        $script:readyFile = Join-Path $work 'unconfirmed-ready'
        $script:launchId = 'a' * 64
        $installationSucceeded = $true
        $existing = $true
        Prepare-BackupDirectory
        $backup = New-TemporaryBackup
        Write-UTF8 (Join-Path $backup 'database') 'recoverable data'
        Write-UTF8 (Join-Path $backup 'database.key') 'recoverable fixture key'
        $script:finishActions = [Collections.Generic.List[string]]::new()
        $savedMaintenance = ${function:Maintain-Backups}
        $savedWrite = ${function:Write-UTF8}
        function Maintain-Backups([string]$Action) { $script:finishActions.Add($Action) }
        function Write-UTF8([string]$Path,[string]$Text) { throw 'Injected startup confirmation failure.' }
        try {
            $message = Finish-TemporaryBackup 3>&1 | Out-String
            Assert (-not $script:startupCommitted) 'Failed startup confirmation was accepted.'
            Assert ($script:finishActions.Count -eq 0) 'Unconfirmed installation completed or pruned a backup.'
            Assert ($message.Contains($backup)) 'Retained backup location was not reported.'
            Assert ([IO.File]::ReadAllText((Join-Path $backup 'database')) -ceq 'recoverable data') 'Unconfirmed installation lost its backup.'
            Assert ([IO.File]::ReadAllText((Join-Path $backup 'database.key')) -ceq 'recoverable fixture key') 'Unconfirmed installation lost its database key.'
            $installationSucceeded = $false
            $message = Finish-TemporaryBackup 3>&1 | Out-String
            Assert ([string]::IsNullOrWhiteSpace($message)) 'Failed installation attempted startup confirmation.'
            Assert ($script:finishActions.Count -eq 0) 'Failed installation cleaned up its rollback backup.'
        } finally { Set-Item function:Write-UTF8 $savedWrite; Set-Item function:Maintain-Backups $savedMaintenance }
    }
    Check 'upgrade cleanup requires a successful completion marker' {
        $BackupDir = Join-Path $work 'upgrade-finish-backups'
        $ServiceName = 'OSSTransferQA'
        $script:readyFile = Join-Path $work 'upgrade-finish-ready'
        $script:launchId = 'b' * 64
        $installationSucceeded = $true
        $existing = $true
        $candidate = Join-Path $work 'candidate.exe'
        $config = Join-Path $work 'service.json'
        Prepare-BackupDirectory
        $backup = New-TemporaryBackup
        Write-UTF8 (Join-Path $backup 'database') 'rollback database'
        $script:finishActions = [Collections.Generic.List[string]]::new()
        $script:completeFails = $true
        function Invoke-Native([string]$Executable,[string[]]$Arguments) {
            $script:finishActions.Add($Arguments[1])
            if ($Arguments[1] -eq 'complete') {
                if ($script:completeFails) { throw 'Injected completion marker failure.' }
                return '{"completed":"current-attempt"}'
            }
            Remove-Item -LiteralPath $backup -Recurse -Force
            return '{"removed":["current-attempt"],"count":1,"freedBytes":17}'
        }
        try {
            $message = Finish-TemporaryBackup 3>&1 | Out-String
            Assert $script:startupCommitted 'Healthy startup did not commit.'
            Assert (($script:finishActions -join ',') -ceq 'complete') 'Failed completion was followed by cleanup.'
            Assert ($message.Contains($backup)) 'Failed completion did not report the retained backup.'
            Assert (Test-Path -LiteralPath $backup) 'Failed completion removed rollback data.'
            $script:completeFails = $false
            $script:finishActions.Clear()
            $script:agentWaitingForMaster = $true
            try {
                $message = Finish-TemporaryBackup 3>&1 | Out-String
                Assert (($script:finishActions -join ',') -ceq 'complete' -and (Test-Path -LiteralPath $backup)) 'Offline upgrade removed its rollback backup.'
            } finally { $script:agentWaitingForMaster = $false }
            $script:finishActions.Clear()
            Finish-TemporaryBackup
            Assert (($script:finishActions -join ',') -ceq 'complete,prune') 'Confirmed upgrade did not complete then remove its temporary backup.'
            Assert (-not (Test-Path -LiteralPath $backup)) 'Confirmed upgrade kept its temporary backup.'
        } finally { Remove-Item function:Invoke-Native }
    }
    Check 'Windows PowerShell 5 accepts native progress and rejects nonzero exits' {
        $definition = $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Invoke-Native'},$true)[0].Extent.Text
        $testScript = Join-Path $work 'native-stderr.ps1'
        $testBody = @'
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$global:LASTEXITCODE = 73
$result = Invoke-Native $env:ComSpec @('/d','/c','echo backup-progress 1>&2 & echo payload & exit /b 0')
if ($result.Trim() -ne 'payload') { throw 'Native stdout was not preserved.' }
$rejected = $false
try { Invoke-Native $env:ComSpec @('/d','/c','echo actual-failure 1>&2 & exit /b 7') } catch {
    if ($_.Exception.Message -notlike '*exit 7*') { throw }
    $rejected = $true
}
if (-not $rejected) { throw 'Native failure was accepted.' }
$result = Invoke-Native $env:ComSpec @('/d','/c','echo recovered & exit /b 0')
if ($result.Trim() -ne 'recovered') { throw 'Native success inherited a previous failure.' }
if ($ErrorActionPreference -ne 'Stop') { throw 'Caller error preference was changed.' }
'@
        [IO.File]::WriteAllText($testScript,$definition+"`n"+$testBody,$utf8)
        & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $testScript
        if ($LASTEXITCODE -ne 0) { throw 'Windows PowerShell native stderr regression.' }
    }
    Check 'old official release URLs follow the renamed prefix' {
        $legacy = 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/osstransfer'
        Assert ((Normalize-ReleaseUrl "$legacy/latest/") -ceq "$jdoss/latest") 'Legacy latest URL was not migrated.'
        Assert ((Normalize-ReleaseUrl "$legacy/v4.1.7") -ceq "$jdoss/v4.1.7") 'Pinned version was not preserved.'
        foreach ($url in @("$jdoss/v4.1.7", "$legacy-custom/v4.1.7", 'https://mirror.example/osstransfer/v4.1.7')) {
            Assert ((Normalize-ReleaseUrl $url) -ceq $url) 'Custom or current URL was changed.'
        }
    }
    Check 'version validation' {
        Assert ((Normalize-ReleaseVersion '4.1.5') -ceq 'v4.1.5') 'Version normalization failed.'
        Assert-RequestedRelease 'latest' '4.1.56' ''
        Assert-RequestedRelease 'v4.1.57' '4.1.57' $work
        Reject { Assert-RequestedRelease 'v4.1.57' '4.1.56' $work } 'Local release files are version 4.1.56'
        Reject { Assert-RequestedRelease 'v4.1.57' '4.1.56' '' } 'download source returned version 4.1.56'
        foreach ($invalid in @('main','../v4.1.5','v4.1.5?x','V4.1.5',"v4.1.5`n")) { Reject { Normalize-ReleaseVersion $invalid } 'Version must' }
    }
    Check 'CN public IP selects OSS and pins latest' {
        $script:responses[$traceURL]="ip=203.0.113.1`nloc=CN`n"; Add-JDOSS
        $result=Resolve-DownloadSource 'auto' 'latest' 'amd64'
        Assert ($result.Source -ceq 'jdoss' -and $result.ReleaseUrl -ceq "$jdoss/v4.1.5") 'China source was not pinned.'
        Assert ($script:requests[0].Url -ceq "$internal/latest/manifest.tsv" -and $script:requests[0].Timeout -eq 2) 'Internal endpoint was not tried first and briefly.'
        Assert ($script:requests[1].Url -ceq $traceURL -and $script:requests[1].Timeout -eq 3) 'Geolocation timeout differs.'
    }
    Check 'auto prefers a reachable internal endpoint without a location lookup' {
        $script:responses["$internal/latest/manifest.tsv"]=$jdManifest
        $script:responses["$internal/v4.1.5/manifest.tsv"]=$jdManifest
        $script:responses[$traceURL]="loc=US`n"; $script:responses[$githubAPI]=GitHub-JSON; Add-JDOSS
        $result=Resolve-DownloadSource 'auto' 'latest' 'amd64'
        Assert ($result.Source -ceq 'jdoss-internal' -and $result.ReleaseUrl -ceq "$internal/v4.1.5") 'Reachable internal endpoint was not selected.'
        Assert (@($script:requests | Where-Object { -not $_.Url.StartsWith($internal) }).Count -eq 0) 'Internal selection contacted another host.'
        Assert ($script:requests[0].Timeout -eq 2) 'Internal probe was not brief.'
    }
    Check 'auto needs the requested version on the internal endpoint' {
        $script:responses["$internal/latest/manifest.tsv"]=$jdManifest
        $script:responses[$traceURL]="loc=CN`n"
        $script:responses["$jdoss/v4.1.5/manifest.tsv"]=$jdManifest
        $result=Resolve-DownloadSource 'auto' 'v4.1.5' 'amd64'
        Assert ($result.Source -ceq 'jdoss' -and $result.ReleaseUrl -ceq "$jdoss/v4.1.5") 'A missing internal version was not skipped.'
        Assert ($script:requests[0].Url -ceq "$internal/v4.1.5/manifest.tsv") 'Internal probe ignored the requested version.'
    }
    Check 'a failing internal endpoint falls back to the public mirror' {
        $script:internalCalls = 0
        $script:responses["$internal/latest/manifest.tsv"]={
            $script:internalCalls++
            if ($script:internalCalls -gt 1) { throw [Net.WebException]::new('Fixture connection failure.') }
            [PSCustomObject]@{Content=$jdManifest;BaseResponse=[PSCustomObject]@{ResponseUri=[Uri]"$internal/latest/manifest.tsv"}}
        }
        Add-JDOSS
        $result=Resolve-DownloadSource 'auto' 'latest' 'amd64'
        Assert ($result.Source -ceq 'jdoss' -and $result.ReleaseUrl -ceq "$jdoss/v4.1.5") 'Internal failure did not fall back to the public mirror.'
        Assert (@($script:requests | Where-Object { $_.Url -ceq $githubAPI -or $_.Url -ceq $traceURL }).Count -eq 0) 'Internal fallback looked elsewhere.'
    }
    Check 'internal source uses only the internal endpoint' {
        $script:responses["$internal/latest/manifest.tsv"]=$jdManifest
        $script:responses["$internal/v4.1.5/manifest.tsv"]=$jdManifest
        $result=Resolve-DownloadSource 'jdoss-internal' 'latest' 'amd64'
        Assert ($result.Source -ceq 'jdoss-internal' -and $result.ReleaseUrl -ceq "$internal/v4.1.5") 'Internal source was not pinned.'
        Assert (@($script:requests | Where-Object { -not $_.Url.StartsWith($internal) }).Count -eq 0) 'Internal source contacted another host.'
    }
    Check 'non-CN public IP selects GitHub' {
        $script:responses[$traceURL]="loc=JP`n"; $script:responses[$githubAPI]=GitHub-JSON
        Assert ((Resolve-DownloadSource 'auto' 'latest' 'amd64').Source -ceq 'github') 'Wrong source outside China.'
    }
    Check 'country lookup fallback is bounded and strict' {
        $script:responses[$traceURL]="loc=cn`n"; $script:responses[$countryURL]="CN`n"; Add-JDOSS
        Assert ((Resolve-DownloadSource 'auto' 'latest' 'amd64').Source -ceq 'jdoss') 'Country fallback failed.'
        Assert ($script:requests[1].Url -ceq $traceURL -and $script:requests[1].Timeout -eq 3 -and $script:requests[2].Url -ceq $countryURL -and $script:requests[2].Timeout -eq 3) 'Geolocation lookup exceeded timeout.'
    }
    Check 'unknown public-IP location defaults to GitHub' {
        $script:responses[$countryURL]='CN extra'; $script:responses[$githubAPI]=GitHub-JSON
        Assert ((Resolve-DownloadSource 'auto' 'latest' 'amd64').Source -ceq 'github') 'Unknown location did not default to GitHub.'
    }
    Check 'unknown trace country tries the secondary provider' {
        $script:responses[$traceURL]='loc=XX'; $script:responses[$countryURL]='CN'; Add-JDOSS
        Assert ((Resolve-DownloadSource 'auto' 'latest' 'amd64').Source -ceq 'jdoss') 'Unknown trace country skipped the secondary lookup.'
    }
    Check 'GitHub metadata types must match the API schema' {
        $script:responses[$githubAPI]=(GitHub-JSON).Replace('"draft":false','"draft":"false"')
        Reject { Resolve-DownloadSource 'github' 'latest' 'amd64' } 'release identity'
    }
    Check 'explicit source does not geolocate or fallback' {
        $script:responses[$githubAPI]=GitHub-JSON
        Resolve-DownloadSource 'github' 'latest' 'amd64' | Out-Null
        Assert ($script:requests.Count -eq 1 -and $script:requests[0].Url -ceq $githubAPI) 'Explicit source caused a location request.'
        $script:responses=@{}
        Reject { Resolve-DownloadSource 'github' 'latest' 'amd64' } 'Could not download'
        Assert ($script:requests.Count -eq 2) 'Explicit source fell back.'
    }
    Check 'only initial metadata network failure permits auto fallback' {
        $script:responses[$traceURL]='loc=US'; Add-JDOSS
        Assert ((Resolve-DownloadSource 'auto' 'latest' 'amd64').Source -ceq 'jdoss') 'Auto source failed to fallback.'
    }
    Check 'malformed metadata cannot switch sources' {
        $script:responses[$traceURL]='loc=US'; $script:responses[$githubAPI]='{}'; Add-JDOSS
        Reject { Resolve-DownloadSource 'auto' 'latest' 'amd64' } 'tag_name'
        Assert (@($script:requests | Where-Object {$_.Url.StartsWith($jdoss)}).Count -eq 0) 'Malformed response caused mirror fallback.'
    }
    Check 'changing latest manifest refuses without fallback' {
        $script:responses[$traceURL]='loc=CN'; Add-JDOSS
        $script:responses["$jdoss/v4.1.5/manifest.tsv"]=$jdManifest+'unexpected'
        Reject { Resolve-DownloadSource 'auto' 'latest' 'amd64' } 'manifests differ'
        Assert (@($script:requests | Where-Object {$_.Url -ceq $githubAPI}).Count -eq 0) 'Publication mismatch caused fallback.'
    }
    Check 'archive URL cannot leave the fixed repository and tag' {
        $script:responses[$githubAPI]=(GitHub-JSON).Replace('MoonWX/oss-transfer/releases/download','elsewhere/repository/releases/download')
        Reject { Resolve-DownloadSource 'github' 'latest' 'amd64' } 'archive URL'
    }
    Check 'GitHub requires an API checksum' {
        $script:responses[$githubAPI]=(GitHub-JSON).Replace('sha256:','')
        Reject { Resolve-DownloadSource 'github' 'latest' 'amd64' } 'checksum'
    }
    Check 'explicit version uses the matching tag endpoint' {
        $endpoint='https://api.github.com/repos/MoonWX/oss-transfer/releases/tags/v4.1.5'
        $script:responses[$endpoint]=GitHub-JSON
        $release=Resolve-DownloadSource 'github' 'v4.1.5' 'amd64'
        Assert ($release.Version -ceq 'v4.1.5' -and $script:requests.Count -eq 1) 'Explicit version was resolved more than once.'
    }
    Check 'duplicate GitHub platform assets refuse' {
        $metadata=(GitHub-JSON) | ConvertFrom-Json
        $metadata.assets=@($metadata.assets[0],$metadata.assets[0])
        $script:responses[$githubAPI]=$metadata | ConvertTo-Json -Depth 6 -Compress
        Reject { Resolve-DownloadSource 'github' 'latest' 'amd64' } 'duplicate GitHub platform archive'
    }
    Check 'insecure metadata redirect refuses without mirror fallback' {
        $script:responses[$traceURL]='loc=US'
        $script:responses[$githubAPI]={ [PSCustomObject]@{Content=(GitHub-JSON);BaseResponse=[PSCustomObject]@{ResponseUri=[Uri]'http://example.test/release'}} }
        Add-JDOSS
        Reject { Resolve-DownloadSource 'auto' 'latest' 'amd64' } 'insecure URL'
        Assert (@($script:requests | Where-Object {$_.Url.StartsWith($jdoss)}).Count -eq 0) 'Insecure redirect caused fallback.'
    }
    Check 'missing pinned OSS manifest refuses without mirror fallback' {
        $script:responses[$traceURL]='loc=CN'
        $script:responses["$jdoss/latest/manifest.tsv"]=$jdManifest
        $script:responses[$githubAPI]=GitHub-JSON
        Reject { Resolve-DownloadSource 'auto' 'latest' 'amd64' } 'verify the versioned release manifest'
        Assert (@($script:requests | Where-Object {$_.Url -ceq $githubAPI}).Count -eq 0) 'Pinned download failure caused fallback.'
    }
    Check 'archive validates and generates the existing installer manifest' {
        $release=New-TestArchive
        $package=Join-Path $work 'valid-package'
        New-GitHubPackage $release $package
        $manifest=Get-Content -LiteralPath (Join-Path $package 'manifest.tsv')
        Assert (@($manifest | Where-Object { $_.StartsWith("file`t"+"windows`t"+"amd64`t") }).Count -eq 3) 'Package roles missing.'
        Assert (@($manifest | Where-Object { $_ -ceq "commit`t$fullCommit" }).Count -eq 1) 'Manifest commit missing.'
        Assert (@($manifest | Where-Object { $_.StartsWith("asset`t") }).Count -eq 3) 'Pinned Agent installer assets missing.'
        Assert (@(Get-ChildItem -LiteralPath $package).Count -eq 5) 'Preflight added unexpected files.'
    }
    Check 'copied archive without manifest builds an offline package without requests' {
        $release=New-TestArchive
        $source=Join-Path $work 'offline-source'
        [IO.Directory]::CreateDirectory($source) | Out-Null
        [IO.File]::WriteAllBytes((Join-Path $source $release.Name),$script:responses[$githubURL])
        $installerCopy=Join-Path $work 'running-Install.ps1'
        [IO.File]::WriteAllText($installerCopy,'running installer')
        Assert ((Find-LocalPackageDirectory $source 'amd64') -eq $source) 'Copied archive was not detected.'
        Assert (-not (Find-LocalPackageDirectory '' 'amd64')) 'A piped installer must not use local files.'
        $script:requests.Clear()
        $package=Join-Path $work 'offline-package'
        New-LocalPackage $source 'amd64' $package $installerCopy
        Assert ($script:requests.Count -eq 0) 'Offline package made a network request.'
        $manifest=Get-Content -LiteralPath (Join-Path $package 'manifest.tsv')
        Assert (@($manifest | Where-Object { $_.StartsWith("file`t"+"windows`t"+"amd64`t") }).Count -eq 3) 'Offline package roles missing.'
        Assert (@($manifest | Where-Object { $_ -ceq "version`t4.1.5" }).Count -eq 1) 'Offline package version missing.'
        Assert (@($manifest | Where-Object { $_.StartsWith("archive`t"+"windows`t"+"amd64`t"+$release.Name+"`t"+$release.Hash) }).Count -eq 1) 'Offline archive row missing.'
        Assert (@($manifest | Where-Object { $_.StartsWith("asset`t"+"Install.ps1`t") }).Count -eq 1) 'Running installer was not recorded.'
        Reject { New-LocalPackage (Join-Path $work 'valid-package-missing') 'amd64' (Join-Path $work 'offline-empty') '' } 'manifest.tsv'
    }
    Check 'outer checksum mismatch refuses before ZIP parsing' {
        $release=New-TestArchive; $release.Hash='0'*64
        Reject { New-GitHubPackage $release (Join-Path $work 'bad-outer') } 'Archive checksum mismatch'
    }
    Check 'Master caches supplied platforms and rejects altered installers or archives' {
        $release=New-TestArchive
        $PackageDir=Join-Path $work 'cache-source'
        New-GitHubPackage $release $PackageDir
        $foreign=Join-Path $PackageDir 'oss-transfer-linux-arm64.tar.gz'
        [IO.File]::WriteAllText($foreign,'other-platform-archive')
        $foreignHash=(Get-FileHash -LiteralPath $foreign -Algorithm SHA256).Hash.ToLowerInvariant()
        $foreignSize=(Get-Item -LiteralPath $foreign).Length
        Add-Content -LiteralPath (Join-Path $PackageDir 'manifest.tsv') -Value "archive`tlinux`tarm64`toss-transfer-linux-arm64.tar.gz`t$foreignHash`t$foreignSize"
        $Role='master'; $manifest=Join-Path $PackageDir 'manifest.tsv'; $rows=@(Get-Content -LiteralPath $manifest)
        $archiveName='oss-transfer-windows-amd64.zip'; $archivePath=Join-Path $PackageDir $archiveName
        Prepare-MasterPackages
        Assert (Test-Path -LiteralPath (Join-Path $script:masterPackageStage 'Install.ps1')) 'Windows installer was not cached.'
        Assert (Test-Path -LiteralPath (Join-Path $script:masterPackageStage 'oss-transfer-linux-arm64.tar.gz')) 'Another supplied platform was not cached.'
        [IO.File]::WriteAllText($foreign,'tampered')
        Reject { Prepare-MasterPackages } 'Cached archive checksum mismatch'
        [IO.File]::WriteAllText((Join-Path $PackageDir 'Install.ps1'),'tampered')
        Reject { Prepare-MasterPackages } 'Installer checksum mismatch'
    }
    foreach ($case in @(@('platform','version, commit or platform'),@('commit','version, commit or platform'),@('checksum-duplicate','Duplicate package checksum'),@('binary','binary checksum'),@('missing','must occur once'),@('symlink','regular archive member'),@('duplicate','must occur once'))) {
        Check "reject archive $($case[0])" {
            $release=New-TestArchive $case[0]
            Reject { New-GitHubPackage $release (Join-Path $work $case[0]) } $case[1]
        }
    }
    & (Join-Path $PSScriptRoot "test-uninstall.ps1")
    Write-Host "$script:checks source/preflight checks passed."
} finally { Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue }
