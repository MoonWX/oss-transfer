# Native Go service installation. Run from an elevated PowerShell session.
# .\Install.ps1 -Uninstall [-Role master|agent] [-KeepData] [-DryRun] [-Yes]
[CmdletBinding()]
param(
    [ValidateSet('master','agent')][string]$Role,
    [ValidateSet('auto','github','jdoss','jdoss-internal')][string]$Source = 'auto',
    [ValidateSet('en','zh')][string]$Lang,
    [string]$Version = 'latest',
    [string]$ReleaseUrl,
    [string]$PackageDir,
    [string]$AdoptConfig,
    [string]$CliPath,
    [switch]$ReplaceCli,
    [string]$InstallDir,
    [string]$ConfigDir,
    [string]$DataDir,
    [string]$BackupDir,
    [string]$RootDir,
    [string]$ServiceName,
    [string]$Listen = '0.0.0.0:1685',
    [string]$MasterUrl,
    [string]$JoinUrl,
    [switch]$SwitchMaster,
    [switch]$Upgrade,
    [switch]$Uninstall,
    [switch]$KeepData,
    [switch]$DryRun,
    [switch]$WithAgent,
    [switch]$WithoutAgent,
    [switch]$Yes,
    # Install a release older than the one that last used the data.
    [switch]$Force,
    [ValidateRange(10,600)][int]$StartupTimeout = 120
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
function Resolve-InstallLanguage([string]$Requested,[string]$Inherited,[string]$Culture) {
    if ($Requested -in @('en','zh')) { return $Requested }
    if ($Inherited -in @('en','zh')) { return $Inherited }
    if ($Culture.StartsWith('zh',[StringComparison]::OrdinalIgnoreCase)) { return 'zh' }
    return 'en'
}
function Get-InstallText([string]$English,[string]$Chinese) {
    if ($Lang -eq 'zh') { return $Chinese }
    return $English
}
$Lang = Resolve-InstallLanguage $Lang $env:OSS_TRANSFER_INSTALL_LANG (Get-UICulture).Name
# Source resolution is kept separate from service operations so malformed downloads
# are rejected before an existing installation is stopped.
function Protect-Directory([string]$Path) {
    [IO.Directory]::CreateDirectory($Path) | Out-Null
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true,$false)
    foreach ($sid in @('S-1-5-18','S-1-5-32-544',$identity.User.Value)) {
        $principal = New-Object Security.Principal.SecurityIdentifier($sid)
        $rule = New-Object Security.AccessControl.FileSystemAccessRule($principal,'FullControl','ContainerInherit,ObjectInherit','None','Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}
function Normalize-ReleaseVersion([string]$Value) {
    if ($Value -ceq 'latest') { return $Value }
    if ($Value -cnotmatch '^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z') { throw 'Version must be latest or a release such as v4.1.5.' }
    return 'v' + ($Value -replace '^v','')
}
function Assert-RequestedRelease([string]$Requested,[string]$Actual,[string]$Directory) {
    if ($Requested -ceq 'latest' -or $Requested -ceq ('v'+$Actual)) { return }
    if ($Directory) {
        throw ((Get-InstallText 'Local release files are version {0}, not {1}. Check -PackageDir or -Version.' '本地安装包版本为 {0}，需要 {1}。请检查 -PackageDir 或 -Version。') -f $Actual,$Requested.Substring(1))
    }
    throw ((Get-InstallText 'The download source returned version {0}, expected {1}.' '下载源返回的版本为 {0}，需要 {1}。') -f $Actual,$Requested.Substring(1))
}
# Mirrors transfer_version_older in release-version.sh: $true when release
# $Candidate has lower Semantic Versioning precedence than $Recorded
# (4.1.41 < 4.2.0-rc.1 < 4.2.0). An unparsable version never compares.
function Test-OlderRelease([string]$Candidate,[string]$Recorded) {
    $pattern = '^([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+.*)?$'
    $left = [Regex]::Match($Candidate,$pattern)
    $right = [Regex]::Match($Recorded,$pattern)
    if (-not $left.Success -or -not $right.Success) { return $false }
    for ($i = 1; $i -le 3; $i++) {
        $x = [decimal]$left.Groups[$i].Value; $y = [decimal]$right.Groups[$i].Value
        if ($x -ne $y) { return ($x -lt $y) }
    }
    $leftPre = $left.Groups[4].Value; $rightPre = $right.Groups[4].Value
    if ($leftPre -ceq $rightPre -or -not $leftPre) { return $false }
    if (-not $rightPre) { return $true }
    $xs = $leftPre.Split('.'); $ys = $rightPre.Split('.')
    for ($i = 0; $i -lt $xs.Count -and $i -lt $ys.Count; $i++) {
        $xNumeric = $xs[$i] -match '^[0-9]+$'; $yNumeric = $ys[$i] -match '^[0-9]+$'
        if ($xNumeric -and $yNumeric) {
            if ([decimal]$xs[$i] -ne [decimal]$ys[$i]) { return ([decimal]$xs[$i] -lt [decimal]$ys[$i]) }
        } elseif ($xNumeric -ne $yNumeric) {
            return $xNumeric
        } elseif ($xs[$i] -cne $ys[$i]) {
            return ([string]::CompareOrdinal($xs[$i],$ys[$i]) -lt 0)
        }
    }
    return ($xs.Count -lt $ys.Count)
}
# The release that last used an installation's data, from its install.json;
# empty when the record does not name one.
function Get-RecordedVersion($Record) {
    if ($Record -and $Record.PSObject.Properties['version']) { return [string]$Record.version }
    return ''
}
function Normalize-ReleaseUrl([string]$Value) {
    $url = $Value.TrimEnd('/')
    $legacy = 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/osstransfer'
    if ($url -ceq $legacy -or $url.StartsWith($legacy + '/', [StringComparison]::Ordinal)) {
        return 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer' + $url.Substring($legacy.Length)
    }
    return $url
}
function Test-MasterPackageUrl([string]$Value,[string]$Origin) {
    $uri = $null; $master = $null
    if (-not [Uri]::TryCreate($Value,[UriKind]::Absolute,[ref]$uri) -or -not [Uri]::TryCreate($Origin,[UriKind]::Absolute,[ref]$master)) { return $false }
    return $uri.Scheme -in @('http','https') -and -not $uri.UserInfo -and -not $uri.Query -and -not $uri.Fragment -and
        $uri.GetLeftPart([UriPartial]::Authority) -ceq $master.GetLeftPart([UriPartial]::Authority) -and
        -not $master.UserInfo -and -not $master.Query -and -not $master.Fragment -and $master.AbsolutePath -eq '/' -and
        $uri.AbsolutePath -cmatch '^/api/agents/bootstrap/[A-Za-z0-9_-]+/files$'
}
function Test-ReleaseDownloadUrl([string]$Value,[string]$Origin,[string]$AgentMaster) {
    $uri = $null
    if (-not [Uri]::TryCreate($Value,[UriKind]::Absolute,[ref]$uri) -or $uri.UserInfo -or $uri.Query -or $uri.Fragment) { return $false }
    if (Test-MasterPackageUrl $Origin $AgentMaster) {
        # A join link may use a private HTTP address; its downloads must stay
        # under that exact invitation rather than redirecting credentials.
        $base = [Uri]($Origin.TrimEnd('/')+'/')
        return $uri.GetLeftPart([UriPartial]::Authority) -ceq $base.GetLeftPart([UriPartial]::Authority) -and
            $uri.AbsolutePath.StartsWith($base.AbsolutePath,[StringComparison]::Ordinal) -and
            $uri.AbsolutePath.Substring($base.AbsolutePath.Length) -cmatch '^[A-Za-z0-9._-]+$'
    }
    return $uri.Scheme -eq 'https' -or ($uri.Scheme -eq 'http' -and $uri.IsLoopback)
}
function Invoke-SourceRequest([string]$Url,[int]$Timeout = 20,[string]$Target) {
    $arguments = @{Uri=$Url; UseBasicParsing=$true; TimeoutSec=$Timeout; Headers=@{'User-Agent'='oss-transfer-installer'; Accept='application/vnd.github+json'}}
    if ($Target) { $arguments.OutFile=$Target; $arguments.PassThru=$true }
    try { $response = Invoke-WebRequest @arguments }
    catch { throw [Net.WebException]::new('Could not download release metadata or archive.', $_.Exception) }
    if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
    if ($finalUri.Scheme -cne 'https') { throw 'Download redirected to an insecure URL.' }
    if (-not $Target) { return [string]$response.Content }
}
function Get-PublicIPCountry {
    try {
        $trace = Invoke-SourceRequest 'https://www.cloudflare.com/cdn-cgi/trace' 3
        $locations = @($trace -split "\r?\n" | Where-Object { $_ -cmatch '^loc=[A-Z]{2}$' })
        if ($locations.Count -eq 1 -and $locations[0] -cne 'loc=XX') { return $locations[0].Substring(4) }
    } catch { }
    try {
        $country = (Invoke-SourceRequest 'https://ipinfo.io/country' 3).Trim()
        if ($country -cmatch '^[A-Z]{2}$' -and $country -cne 'XX') { return $country }
    } catch { }
    return ''
}
function Get-SourceMetadata([string]$Selected,[string]$RequestedVersion,[string]$Architecture) {
    if ($Selected -in @('jdoss','jdoss-internal')) {
        # jdoss-internal is the same bucket through JD Cloud's internal endpoint.
        $base = if ($Selected -eq 'jdoss-internal') { 'https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer' } else { 'https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer' }
        $url = "$base/$RequestedVersion"
        $manifest = Invoke-SourceRequest "$url/manifest.tsv"
        if ([Text.Encoding]::UTF8.GetByteCount($manifest) -ge 65536) { throw 'Manifest too large.' }
        $rows = @($manifest -split "\r?\n")
        if (@($rows | Where-Object { $_ -ceq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown release format.' }
        $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
        $commits = @($rows | Where-Object { $_.StartsWith("commit`t") })
        if ($versions.Count -ne 1 -or $versions[0] -cnotmatch '^version\t([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)$') { throw 'Invalid release version.' }
        $tag = 'v' + $Matches[1]
        if ($commits.Count -ne 1 -or $commits[0] -cnotmatch '^commit\t[a-f0-9]{40}$') { throw 'Invalid release commit.' }
        if ($RequestedVersion -ne 'latest' -and $tag -cne $RequestedVersion) { throw 'Requested and published release versions differ.' }
        if ($RequestedVersion -eq 'latest') {
            $url = "$base/$tag"
            # Once metadata identifies a version, a partial publication is fatal.
            try { $pinned = Invoke-SourceRequest "$url/manifest.tsv" }
            catch { throw 'Could not verify the versioned release manifest.' }
            if ($manifest -cne $pinned) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
        }
        return @{Source=$Selected; Version=$tag; ReleaseUrl=$url}
    }
    $endpoint = if ($RequestedVersion -eq 'latest') { 'latest' } else { 'tags/' + $RequestedVersion }
    $body = Invoke-SourceRequest "https://api.github.com/repos/MoonWX/oss-transfer/releases/$endpoint"
    if ([Text.Encoding]::UTF8.GetByteCount($body) -gt 1048576) { throw 'Release metadata too large.' }
    $release = $body | ConvertFrom-Json
    if ($release.tag_name -isnot [string] -or $release.tag_name -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z' -or $release.draft -isnot [bool] -or $release.draft -ne $false -or $release.assets -isnot [Array]) { throw 'Invalid GitHub release identity.' }
    if ($RequestedVersion -ne 'latest' -and $release.tag_name -cne $RequestedVersion) { throw 'Requested and published release versions differ.' }
    $name = "oss-transfer-windows-$Architecture.zip"
    $assets = @($release.assets | Where-Object { $_.name -ceq $name })
    if ($assets.Count -ne 1) { throw 'Missing or duplicate GitHub platform archive.' }
    $asset = $assets[0]
    $expectedURL = "https://github.com/MoonWX/oss-transfer/releases/download/$($release.tag_name)/$name"
    if ($asset.browser_download_url -cne $expectedURL -or $asset.digest -cnotmatch '^sha256:[a-f0-9]{64}$' -or [string]$asset.size -cnotmatch '^[1-9][0-9]{0,9}$' -or [long]$asset.size -gt 2147483647) { throw 'Invalid GitHub archive URL, checksum or size.' }
    return @{Source='github'; Version=[string]$release.tag_name; Name=$name; Url=$expectedURL; Hash=$asset.digest.Substring(7); Size=[long]$asset.size; Architecture=$Architecture}
}
function Resolve-DownloadSource([string]$Preference,[string]$RequestedVersion,[string]$Architecture) {
    $selected = $Preference
    if ($selected -eq 'auto') {
        # A host that reaches JD Cloud's internal endpoint downloads through it:
        # no public bandwidth is used and no location lookup is needed. The
        # endpoint answers at once where it is routed and not at all elsewhere.
        try {
            Invoke-SourceRequest "https://moonwx.s3-internal.cn-north-1.jdcloud-oss.com/oss-transfer/$RequestedVersion/manifest.tsv" 2 | Out-Null
            $selected = 'jdoss-internal'
        } catch {
            $selected = if ((Get-PublicIPCountry) -ceq 'CN') { 'jdoss' } else { 'github' }
        }
    }
    try { return Get-SourceMetadata $selected $RequestedVersion $Architecture }
    catch [Net.WebException] {
        if ($Preference -ne 'auto') { throw }
        # The internal endpoint and the public mirror serve the same bucket.
        $alternate = if ($selected -eq 'jdoss') { 'github' } else { 'jdoss' }
        Write-Warning ((Get-InstallText 'Could not reach {0}; trying {1}.' '无法连接 {0}，正在尝试 {1}。') -f $selected,$alternate)
        return Get-SourceMetadata $alternate $RequestedVersion $Architecture
    }
}
function Get-RegularZipEntry($Archive,[string]$Name,[long]$MaximumSize) {
    $entries = @($Archive.Entries | Where-Object { $_.FullName -ceq $Name })
    if ($entries.Count -ne 1) { throw "Archive member must occur once: $Name" }
    $entry = $entries[0]
    $kind = ($entry.ExternalAttributes -shr 16) -band 0xF000
    if ($kind -notin @(0,0x8000) -or ($entry.ExternalAttributes -band 0x10) -ne 0 -or $entry.Length -le 0 -or $entry.Length -gt $MaximumSize) { throw "Invalid regular archive member: $Name" }
    return $entry
}
function Read-ZipEntryText($Entry) {
    $stream = $Entry.Open()
    try {
        $reader = [IO.StreamReader]::new($stream,[Text.UTF8Encoding]::new($false,$true))
        try { return $reader.ReadToEnd() } finally { $reader.Dispose() }
    } finally { $stream.Dispose() }
}
function Get-ZipEntryHash($Entry) {
    $stream = $Entry.Open()
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($sha.ComputeHash($stream))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose(); $stream.Dispose() }
}
# Verify a Windows platform archive through its internal SHA256SUMS and VERSION
# and return its manifest rows. An empty expected version accepts the version
# recorded in a locally copied archive, which has no external metadata.
function New-ArchiveManifest([string]$ArchivePath,[string]$Name,[string]$Architecture,[string]$Hash,[long]$Size,[string]$ExpectedVersion) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [IO.Compression.ZipFile]::OpenRead($ArchivePath)
    try {
        $root = "oss-transfer-windows-$Architecture/"
        $versionEntry = Get-RegularZipEntry $zip ($root+'VERSION') 65535
        $sumEntry = Get-RegularZipEntry $zip ($root+'SHA256SUMS') 65535
        $checksums = @{}
        foreach ($line in ((Read-ZipEntryText $sumEntry) -split "\r?\n")) {
            if (-not $line) { continue }
            if ($line -cnotmatch '^([a-f0-9]{64}) [ *](VERSION|oss-transfer-(?:master|agent|cli)\.exe)$') { throw 'Invalid package checksum entry.' }
            if ($checksums.ContainsKey($Matches[2])) { throw 'Duplicate package checksum entry.' }
            $checksums[$Matches[2]] = $Matches[1]
        }
        if ($checksums.Count -ne 4 -or (Get-ZipEntryHash $versionEntry) -cne $checksums['VERSION']) { throw 'Package VERSION checksum mismatch.' }
        $fields = @{}
        foreach ($line in ((Read-ZipEntryText $versionEntry) -split "\r?\n")) {
            if (-not $line) { continue }
            if ($line -cnotmatch '^([A-Za-z]+): (.+)$' -or $fields.ContainsKey($Matches[1])) { throw 'Invalid package VERSION entry.' }
            $fields[$Matches[1]] = $Matches[2]
        }
        if (($ExpectedVersion -and $fields['Version'] -cne $ExpectedVersion) -or $fields['Version'] -cnotmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\z' -or $fields['Platform'] -cne "windows/$Architecture" -or $fields['FullCommit'] -cnotmatch '^[a-f0-9]{40}$' -or $fields['Commit'] -cnotmatch '^[a-f0-9]{7,40}$' -or -not $fields['FullCommit'].StartsWith($fields['Commit'],[StringComparison]::Ordinal)) { throw 'Package version, commit or platform differs from the release.' }
        $manifest = [Collections.Generic.List[string]]::new()
        $manifest.Add("format`toss-transfer-go-v1")
        $manifest.Add("version`t$($fields['Version'])")
        $manifest.Add("commit`t$($fields['FullCommit'])")
        foreach ($program in @('master','agent','cli')) {
            $member = "oss-transfer-$program.exe"
            $entry = Get-RegularZipEntry $zip ($root+$member) 2147483647
            if (-not $checksums.ContainsKey($member) -or (Get-ZipEntryHash $entry) -cne $checksums[$member]) { throw 'Package binary checksum mismatch.' }
            $manifest.Add("file`twindows`t$Architecture`t$program`toss-transfer-$program-windows-$Architecture.exe`t$($checksums[$member])`t$($entry.Length)")
        }
        $manifest.Add("archive`twindows`t$Architecture`t$Name`t$Hash`t$Size")
        return @{Rows=$manifest; Commit=$fields['FullCommit']}
    } finally { $zip.Dispose() }
}
function Add-InstallerAsset($Manifest,[string]$Path,[string]$Name) {
    $assetSize = (Get-Item -LiteralPath $Path).Length
    if ($assetSize -lt 1 -or $assetSize -gt 1048576) { throw 'Installer has an invalid size.' }
    $assetHash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    $Manifest.Add("asset`t$Name`t$assetHash`t$assetSize")
}
function New-GitHubPackage($Release,[string]$Directory) {
    [IO.Directory]::CreateDirectory($Directory) | Out-Null
    $archivePath = Join-Path $Directory $Release.Name
    Invoke-SourceRequest $Release.Url 600 $archivePath
    if ((Get-Item -LiteralPath $archivePath).Length -ne $Release.Size -or (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $Release.Hash) { throw 'Archive checksum mismatch.' }
    $archive = New-ArchiveManifest $archivePath $Release.Name $Release.Architecture $Release.Hash $Release.Size $Release.Version.Substring(1)
    $manifest = $archive.Rows
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $paths = switch ($assetName) {
            'native-install.sh' { @('deploy/native/install.sh','deploy/go/install.sh') }
            'Install.ps1' { @('deploy/native/Install.ps1','deploy/go/Install.ps1') }
            default { @('install.sh') }
        }
        $assetPath = Join-Path $Directory $assetName
        $downloaded = $false
        foreach ($path in $paths) {
            try {
                Invoke-SourceRequest "https://raw.githubusercontent.com/MoonWX/oss-transfer/$($archive.Commit)/$path" 60 $assetPath
                $downloaded = $true
                break
            } catch [Net.WebException] { }
        }
        if (-not $downloaded) { throw "Could not download the pinned installer: $assetName" }
        Add-InstallerAsset $manifest $assetPath $assetName
    }
    [IO.File]::WriteAllText((Join-Path $Directory 'manifest.tsv'),(($manifest -join "`n")+"`n"),[Text.UTF8Encoding]::new($false))
}
function Test-LocalReleaseFile([string]$Path) {
    return (Test-Path -LiteralPath $Path -PathType Leaf) -and -not ((Get-Item -LiteralPath $Path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)
}
# Offline bundles: release files beside this script, then in the current
# directory. A script piped into PowerShell has no directory and keeps downloading.
function Find-LocalPackageDirectory([string]$ScriptRoot,[string]$Architecture) {
    if (-not $ScriptRoot) { return '' }
    foreach ($directory in @($ScriptRoot,(Get-Location).ProviderPath)) {
        foreach ($name in @('manifest.tsv',"oss-transfer-windows-$Architecture.zip")) {
            if (Test-LocalReleaseFile (Join-Path $directory $name)) { return $directory }
        }
    }
    return ''
}
# Build manifest.tsv for an archive copied from a GitHub Release without any
# network access; the archive's internal checksums are still verified.
function New-LocalPackage([string]$Source,[string]$Architecture,[string]$Directory,[string]$Installer) {
    $name = "oss-transfer-windows-$Architecture.zip"
    $sourceArchive = Join-Path $Source $name
    if (-not (Test-LocalReleaseFile $sourceArchive)) {
        throw ((Get-InstallText '{0} has neither manifest.tsv nor {1}. Copy the complete release (manifest.tsv, {1}, Install.ps1) from the GitHub Release or https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/ into one directory.' '{0} 中既没有 manifest.tsv，也没有本机所需的 {1}。请从 GitHub Release 或 https://moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/latest/ 下载完整发布文件（manifest.tsv、{1}、Install.ps1）放入同一目录。') -f $Source,$name)
    }
    [IO.Directory]::CreateDirectory($Directory) | Out-Null
    $archivePath = Join-Path $Directory $name
    Copy-Item -LiteralPath $sourceArchive -Destination $archivePath
    $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    $archive = New-ArchiveManifest $archivePath $name $Architecture $hash (Get-Item -LiteralPath $archivePath).Length ''
    $manifest = $archive.Rows
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $candidate = Join-Path $Source $assetName
        if (-not (Test-LocalReleaseFile $candidate)) {
            if ($assetName -ne 'Install.ps1' -or -not $Installer -or -not (Test-LocalReleaseFile $Installer)) { continue }
            $candidate = $Installer
        }
        $assetPath = Join-Path $Directory $assetName
        Copy-Item -LiteralPath $candidate -Destination $assetPath
        Add-InstallerAsset $manifest $assetPath $assetName
    }
    [IO.File]::WriteAllText((Join-Path $Directory 'manifest.tsv'),(($manifest -join "`n")+"`n"),[Text.UTF8Encoding]::new($false))
}

function Assert-DirectoryPath([string]$Path) {
    if (-not [IO.Path]::IsPathRooted($Path) -or $Path.StartsWith('\\') -or $Path -match '[\x00-\x1f"%]' -or [IO.Path]::GetFullPath($Path).TrimEnd('\') -cne $Path -or $Path -match '^[A-Za-z]:$') { throw "Use a clean local absolute path: $Path" }
    $ancestor = $Path
    while ($ancestor) {
        if (Test-Path -LiteralPath $ancestor) {
            $item = Get-Item -LiteralPath $ancestor -Force
            if (-not $item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Directory is a link or non-directory: $ancestor" }
        }
        $ancestor = Split-Path $ancestor -Parent
    }
}
function Assert-RegularFile([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf) -or ((Get-Item -LiteralPath $Path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Expected a regular file: $Path" }
}
function Read-InstallationRoot($Record,[string]$Directory) {
    if (-not $Record.PSObject.Properties['rootDir'] -or -not $Record.rootDir) { return '' }
    $savedRoot = [string]$Record.rootDir
    $roleBase = Join-Path $savedRoot $Record.role
    if (-not $Directory.Equals((Join-Path $roleBase 'bin'),[StringComparison]::OrdinalIgnoreCase) -or
        -not ([string]$Record.config).Equals((Join-Path (Join-Path $roleBase 'config') 'service.json'),[StringComparison]::OrdinalIgnoreCase) -or
        -not $Record.PSObject.Properties['dataDir'] -or
        -not ([string]$Record.dataDir).Equals((Join-Path $roleBase 'data'),[StringComparison]::OrdinalIgnoreCase)) {
        throw 'Recorded installation root does not match its configuration and data directories.'
    }
    return $savedRoot
}
function Write-UTF8([string]$Path,[string]$Text) { [IO.File]::WriteAllText($Path,$Text,(New-Object Text.UTF8Encoding($false))) }

# Uninstall is resolved entirely from local installation records. Inspect
# every target and any shared CLI before stopping the first service.
function Get-UninstallTargets {
    $locations = @{}
    $defaultRoot = Join-Path $env:ProgramData 'OSS Transfer'
    foreach ($kind in @('master','agent')) {
        foreach ($baseDir in @($RootDir,$defaultRoot)) { $locations[(Join-Path $baseDir "$kind\bin")] = $true }
        $locations[(Join-Path $env:ProgramFiles "OSS Transfer\$kind")] = $true
    }
    if ($InstallDir) { $locations[$InstallDir] = $true }
    $services = @{}
    foreach ($svc in @(Get-CimInstance Win32_Service -ErrorAction Stop)) {
        $services[$svc.Name] = $svc
        if ($svc.PathName -match '^"([^"]+\\oss-transfer-(?:master|agent)\.exe)"(?:\s|$)') {
            $locations[(Split-Path $Matches[1] -Parent)] = $true
        }
    }
    foreach ($directory in @($locations.Keys | Sort-Object)) {
        $recordPath = Join-Path $directory 'install.json'
        if (-not (Test-Path -LiteralPath $recordPath)) { continue }
        Assert-DirectoryPath $directory
        Assert-RegularFile $recordPath
        $record = Get-Content -LiteralPath $recordPath -Raw -Encoding UTF8 | ConvertFrom-Json
        $kind = [string]$record.role
        $name = [string]$record.serviceName
        if ($kind -notin @('master','agent') -or $name -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw "Invalid installation record: $recordPath" }
        $selected = ((-not $InstallDir -or $directory -eq $InstallDir) -and
            (-not $rootExplicit -or $directory.StartsWith($RootDir+[IO.Path]::DirectorySeparatorChar,[StringComparison]::OrdinalIgnoreCase)) -and
            (-not $Role -or $Role -eq $kind) -and (-not $ServiceName -or $ServiceName -eq $name))
        if (-not $selected -and $directory -eq $InstallDir) { throw "Uninstall target does not match $recordPath" }
        $cli = if ($record.PSObject.Properties['cliPath']) { [string]$record.cliPath } else { '' }
        $data = if ($record.PSObject.Properties['dataDir']) { [string]$record.dataDir } else { '' }
        $backups = if ($record.PSObject.Properties['backupDir']) { [string]$record.backupDir } else { '' }
        $settings = [string]$record.config
        $exe = Join-Path $directory "oss-transfer-$kind.exe"
        $svc = $services[$name]
        $savedRoot = ''
        if ($selected) {
            $savedRoot = Read-InstallationRoot $record $directory
            if ([IO.Path]::GetFileName($settings) -ine 'service.json') { throw "Unexpected service configuration: $settings" }
            Assert-DirectoryPath (Split-Path $settings -Parent)
            if (Test-Path -LiteralPath $settings) {
                Assert-RegularFile $settings
                $configRecord = Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json
                if ($configRecord.serviceName -ne $name -or ($data -and $data -ne $configRecord.dataDirectory)) { throw "Configuration does not match $recordPath" }
                $data = [string]$configRecord.dataDirectory
            }
            if ($svc -and ($svc.PathName -ine ('"'+$exe+'" --config "'+$settings+'"') -or $svc.StartName -ne 'LocalSystem')) {
                throw "Service $name does not belong to $recordPath"
            }
            if ($cli) {
                if ([IO.Path]::GetFileName($cli) -ine 'oss-transfer-cli.exe') { throw "Invalid CLI location in $recordPath" }
                Assert-DirectoryPath (Split-Path $cli -Parent)
            }
            foreach ($where in @($data,$backups)) {
                if (-not $where) { continue }
                Assert-DirectoryPath $where
                if ($where -in @($env:USERPROFILE,$env:ProgramData,$env:SystemRoot,$env:ProgramFiles,$env:APPDATA,$RootDir)) { throw "Protected directory: $where" }
            }
            if ($data -and -not $KeepData) {
                $other = if ($kind -eq 'master') { 'agent' } else { 'master' }
                if (Test-Path -LiteralPath (Join-Path $data "$other.db")) { throw "Shared state directory: $data" }
                foreach ($suffix in @('.db','.db.key')) {
                    $file = Join-Path $data ($kind+$suffix)
                    if (Test-Path -LiteralPath $file) { Assert-RegularFile $file }
                }
            }
            if (Test-Path -LiteralPath $exe) { Assert-RegularFile $exe }
        }
        [PSCustomObject]@{Selected=$selected; Name=$name; Role=$kind; Record=$recordPath; Config=$settings; Data=$data;
            CLI=$cli; Binary=$exe; Backups=$backups; Root=$savedRoot; Service=$svc; Version=(Get-RecordedVersion $record)}
    }
}

function Remove-InstalledFile([string]$Path) {
    if (Test-Path -LiteralPath $Path) {
        Assert-DirectoryPath (Split-Path $Path -Parent)
        Assert-RegularFile $Path
        [IO.File]::Delete($Path)
    }
}
function Remove-EmptyInstallationDirectory([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    if (@(Get-ChildItem -LiteralPath $Path -Force).Count -eq 0) {
        [IO.Directory]::Delete($Path,$false)
    } else {
        Write-Host ((Get-InstallText 'Kept other files in {0}' '已保留 {0} 中的其他文件') -f $Path)
    }
}
function Remove-InstallationData([string]$Path,[string]$Kind,[string]$Relative = '') {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    foreach ($item in @(Get-ChildItem -LiteralPath $Path -Force)) {
        if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { continue }
        $key = $Relative+$item.Name
        if ($item.PSIsContainer) {
            if ($key -match '^(logs|runtime|runtime/updates|packages|spool|comparisons|(comparisons|runtime/updates)/[a-f0-9]{32})$') {
                Remove-InstallationData $item.FullName $Kind ($key+'/')
            }
        } elseif ($key -in @("$Kind.db","$Kind.db.key",'cli-cluster.json','cli-local-auth.json','runtime/ready','runtime/ready.request','runtime/ready.committed','runtime/updates/status.json') -or
            $key -match '^logs/service\.log(\.[0-9]+(\.gz)?)?$' -or
            $key -match '^runtime/updates/[a-f0-9]{32}/(installer\.log|helper\.log|request\.json|update-helper\.exe)$' -or
            $key -match '^spool/(\.oss-transfer-[0-9a-f]{32}-[0-9a-f]{16}\.tmp|oss-transfer-part-[0-9]+)$' -or
            $key -match '^comparisons/[a-f0-9]{32}/rows\.jsonl$' -or
            $key -match '^packages/(manifest\.tsv|install\.sh|native-install\.sh|Install\.ps1|oss-transfer-run\.sh|SHA256SUMS|oss-transfer-((master|agent|cli)-)?(linux|windows|darwin|freebsd)-(amd64|arm64|armv7|riscv64|loong64)(\.zip|\.exe|\.tar\.gz)?)$') {
            Remove-InstalledFile $item.FullName
        }
    }
    Remove-EmptyInstallationDirectory $Path
}
function Remove-InstallationBackups([string]$Path,[string]$Name) {
    if (-not $Path -or -not (Test-Path -LiteralPath $Path)) { return }
    Assert-DirectoryPath $Path
    $pattern = '^'+[Regex]::Escape($Name)+'-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{32}$'
    foreach ($backup in @(Get-ChildItem -LiteralPath $Path -Directory -Force)) {
        if ($backup.Name -notmatch $pattern -or ($backup.Attributes -band [IO.FileAttributes]::ReparsePoint)) { continue }
        foreach ($file in @(Get-ChildItem -LiteralPath $backup.FullName -File -Force)) {
            if ($file.Name -in @('database','database.key','service.json','install.json','service-record.json','binary.exe','cli.exe','cli.cluster.json','cli.local-auth.json','data-cli.cluster.json','data-cli.local-auth.json','backup.json') -and -not ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                Remove-InstalledFile $file.FullName
            }
        }
        Remove-EmptyInstallationDirectory $backup.FullName
    }
    $left = @(Get-ChildItem -LiteralPath $Path -Force)
    if ($left.Count -eq 1 -and $left[0].Name -eq '.retention.lock') { Remove-InstalledFile $left[0].FullName }
    Remove-EmptyInstallationDirectory $Path
}
function Invoke-Uninstall {
    Assert-DirectoryPath $RootDir
    if ($InstallDir) { Assert-DirectoryPath $InstallDir }
    $all = @(Get-UninstallTargets)
    $targets = @($all | Where-Object { $_.Selected })
    $remaining = @($all | Where-Object { -not $_.Selected })
    if (-not $targets.Count) {
        Write-Host (Get-InstallText 'No matching installation found.' '未找到匹配的安装。')
        return
    }
    $files = @{}
    foreach ($target in $targets) {
        Write-Host ((Get-InstallText 'Uninstall {0} ({1})' '卸载 {0}（{1}）') -f $target.Name,$target.Role)
        Write-Host "  $($target.Binary)"
        if ($target.CLI -and $target.CLI -notin @($remaining | ForEach-Object { $_.CLI })) {
            foreach ($suffix in @('','.cluster.json','.local-auth.json','.update.lock')) {
                $file = $target.CLI+$suffix
                if (Test-Path -LiteralPath $file) {
                    Assert-RegularFile $file
                    $files[$file] = $true
                    Write-Host "  $file"
                }
            }
        }
        if (-not $KeepData) {
            foreach ($other in $all) {
                if ($other.Record -eq $target.Record) { continue }
                if ($target.Config -eq $other.Config -or ($target.Data -and $target.Data -eq $other.Data)) { throw 'Configuration or data is shared by another installation.' }
            }
        }
        $action = if ($KeepData) { Get-InstallText 'Keep' '保留' } else { Get-InstallText 'Remove service files from' '清理服务文件' }
        foreach ($where in @($target.Config,$target.Data,$target.Backups)) { if ($where) { Write-Host "  $action  $where" } }
    }
    $sessions = ''
    if (-not $KeepData -and -not $remaining.Count -and $env:APPDATA) {
        $sessions = Join-Path $env:APPDATA 'oss-transfer-cli'
        if (Test-Path -LiteralPath $sessions) {
            Assert-DirectoryPath $sessions
            Write-Host ((Get-InstallText 'Remove CLI sessions and preferences in {0}' '删除 {0} 中的 CLI 会话和偏好设置') -f $sessions)
        }
    }
    if (-not $KeepData) { Write-Warning (Get-InstallText 'This deletes local databases and keys. Back them up first or use -KeepData.' '将删除本机数据库和密钥。请先备份，或使用 -KeepData 保留。') }
    if ($DryRun) { Write-Host (Get-InstallText 'Dry run. Nothing changed.' '仅预览，未做更改。'); return }
    if (-not $Yes -and (Read-Host (Get-InstallText 'Uninstall? [y/N]' '确认卸载？[y/N]')) -notmatch '^[yY]$') { return }
    foreach ($target in $targets) {
        if (-not $target.Service) { continue }
        $service = Get-Service -Name $target.Name -ErrorAction Stop
        try {
            if ($service.Status -ne 'Stopped') { Stop-Service -InputObject $service -ErrorAction Stop }
            $service.WaitForStatus('Stopped',[TimeSpan]::FromSeconds(60))
        } finally { $service.Dispose() }
    }
    foreach ($target in $targets) {
        if ($target.Service) {
            & sc.exe delete $target.Name | Out-Null
            if ($LASTEXITCODE -ne 0) { throw "Cannot remove service $($target.Name)" }
        }
    }
    foreach ($file in $files.Keys) { Remove-InstalledFile $file }
    if ($sessions -and (Test-Path -LiteralPath $sessions)) {
        foreach ($file in @(Get-ChildItem -LiteralPath $sessions -File -Force)) {
            if ($file.Name -match '^(config|[0-9a-f]{64})\.json$') { Remove-InstalledFile $file.FullName }
        }
        Remove-EmptyInstallationDirectory $sessions
    }
    foreach ($target in $targets) {
        $configDir = Split-Path $target.Config -Parent
        $marker = Join-Path $configDir 'installed-version'
        if ($KeepData) {
            if ((Test-Path -LiteralPath $target.Config) -and $target.Version -match '^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$') {
                if (Test-Path -LiteralPath $marker) { Assert-RegularFile $marker }
                Write-UTF8 $marker $target.Version
            }
        } else {
            if ($target.Data) { Remove-InstallationData $target.Data $target.Role }
            Remove-InstallationBackups $target.Backups $target.Name
            Remove-InstalledFile $target.Config
            Remove-InstalledFile $marker
            Remove-EmptyInstallationDirectory $configDir
        }
        Remove-InstalledFile $target.Binary
        Remove-InstalledFile $target.Record
        Remove-EmptyInstallationDirectory (Split-Path $target.Record -Parent)
        if ($target.Root) {
            Remove-EmptyInstallationDirectory (Join-Path $target.Root $target.Role)
        }
    }
    foreach ($baseDir in @($targets | ForEach-Object { $_.Root } | Sort-Object -Unique)) {
        if ($baseDir) { Remove-EmptyInstallationDirectory $baseDir }
    }
    Write-Host (Get-InstallText 'Uninstalled.' '卸载完成。')
}

$Version = Normalize-ReleaseVersion $Version
# PowerShell names are case-insensitive: $version later holds the manifest version.
$requestedVersion = $Version
$sourceWork = $null
try {
if ($env:OS -ne 'Windows_NT') { throw 'This installer requires Windows.' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
if (-not ([Security.Principal.WindowsPrincipal]$identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Run PowerShell as Administrator.' }
if ($ReleaseUrl -and $PackageDir) { throw 'Choose -ReleaseUrl or -PackageDir.' }
if ($ReleaseUrl) { $ReleaseUrl = Normalize-ReleaseUrl $ReleaseUrl }
if ($AdoptConfig -and $Upgrade) { throw 'Choose -AdoptConfig or -Upgrade.' }
if ($WithAgent -and $WithoutAgent) { throw 'Choose -WithAgent or -WithoutAgent.' }
if (($WithAgent -or $WithoutAgent) -and $Role -and $Role -ne 'master') { throw 'The local Agent option belongs to a Master installation.' }
$rootExplicit = $PSBoundParameters.ContainsKey('RootDir')
if (-not $RootDir) { $RootDir = Join-Path $env:ProgramData 'OSS Transfer' }
if (($KeepData -or $DryRun) -and -not $Uninstall) { throw '-KeepData and -DryRun require -Uninstall.' }
if (-not $Yes -and -not $Uninstall -and -not $Upgrade -and -not $Role -and
    @($PSBoundParameters.Keys | Where-Object { $_ -notin @('Lang','RootDir') }).Count -eq 0) {
    $choice = Read-Host (Get-InstallText '1 Install or repair / 2 Uninstall / 3 Join or switch Master [1]' '1 安装或修复 / 2 卸载 / 3 加入或切换集群 [1]')
    if ($choice -eq '2') {
        $choice = Read-Host (Get-InstallText '1 Master / 2 Agent / 3 Both' '1 主节点 / 2 执行节点 / 3 两者')
        switch ($choice) { '1' { $Role='master' } '2' { $Role='agent' } '3' { $Role='' } default { throw 'Choose 1, 2 or 3.' } }
        $choice = Read-Host (Get-InstallText '1 Keep data and keys / 2 Delete local state and keys [1]' '1 保留数据和密钥 / 2 清除本机数据和密钥 [1]')
        if ($choice -notin @('','1','2')) { throw 'Choose 1 or 2.' }
        $KeepData = $choice -ne '2'
        $Uninstall = $true
    } elseif ($choice -eq '3') {
        $secret = Read-Host (Get-InstallText 'Paste the Agent invitation link' '粘贴 Agent 邀请链接') -AsSecureString
        $JoinUrl = [Net.NetworkCredential]::new('', $secret).Password
        if (-not $JoinUrl) { throw (Get-InstallText 'No invitation entered.' '未输入邀请链接。') }
    } elseif ($choice -notin @('','1')) { throw 'Choose 1, 2 or 3.' }
}
if ($JoinUrl) {
    if ($MasterUrl -or $env:TRANSFER_JOIN_TOKEN -or ($Role -and $Role -ne 'agent') -or $Upgrade -or $Uninstall -or
        $WithAgent -or $WithoutAgent -or $JoinUrl -cnotmatch '^(https?://[^/?#@\s\\]+)/api/agents/bootstrap/([A-Za-z0-9_-]+)(?:\?(?:lang|platform|method|source)=[\w-]+(?:&(?:lang|platform|method|source)=[\w-]+)*)?$') {
        throw (Get-InstallText 'Use only the Agent invitation link from Nodes > Add node.' '请使用“执行节点 → 添加节点”中的邀请链接。')
    }
    $Role = 'agent'
    $MasterUrl = $Matches[1]
    $env:TRANSFER_JOIN_TOKEN = $Matches[2]
}
if ($SwitchMaster -and ($Role -ne 'agent' -or -not $MasterUrl -or -not $env:TRANSFER_JOIN_TOKEN -or $Upgrade -or $Force -or $Uninstall)) {
    throw (Get-InstallText 'Use -SwitchMaster with a new Agent invitation, without -Upgrade or -Force.' '请使用新 Agent 邀请切换集群，去掉 -Upgrade 和 -Force。')
}
if ($Uninstall) {
    foreach ($key in $PSBoundParameters.Keys) {
        if ($key -notin @('Uninstall','KeepData','DryRun','Role','ServiceName','RootDir','InstallDir','Yes','Lang','Verbose','Debug','ErrorAction','WarningAction')) { throw "Cannot combine -Uninstall and -$key." }
    }
    Invoke-Uninstall
    return
}
# A repeated install repairs the original installation instead of creating a
# second database under the new layout. Explicit paths still take precedence.
if (-not $Upgrade -and -not $AdoptConfig) {
    $selectedRole = if ($Role) { $Role } else { 'master' }
    $locations = if ($InstallDir) { @($InstallDir) } else {
        @((Join-Path $RootDir "$selectedRole\bin")) + $(if (-not $rootExplicit) { @((Join-Path $env:ProgramFiles "OSS Transfer\$selectedRole")) } else { @() })
    }
    foreach ($directory in $locations) {
        $recordPath = Join-Path $directory 'install.json'
        if (Test-Path -LiteralPath $recordPath -PathType Leaf) {
            if ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Installation record must not be linked.' }
            $saved = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
            if ($saved.role -ne $selectedRole) { throw 'Existing installation role differs.' }
            if ($ServiceName -and $saved.serviceName -ne $ServiceName) { throw 'Existing service name differs from -ServiceName.' }
            $InstallDir = $directory; $Upgrade = $true
            Write-Host (Get-InstallText 'Existing installation found; preserving its configuration and data.' '检测到已有安装，保留配置和数据。')
            break
        }
    }
}
$architecture = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
$arch = switch ($architecture) { 'x64' {'amd64'} 'arm64' {'arm64'} default {throw 'Unsupported CPU architecture.'} }
# A copied offline bundle beside this script (or in the current directory) is
# installed directly; nothing is downloaded. -Source forces a download.
if (-not $ReleaseUrl -and -not $PackageDir -and $Source -eq 'auto') {
    $PackageDir = Find-LocalPackageDirectory $PSScriptRoot $arch
    if ($PackageDir) {
        Write-Host ((Get-InstallText 'Using local release files (offline): {0}' '使用本地安装包目录（离线）：{0}') -f $PackageDir)
    }
}
if (-not $ReleaseUrl -and -not $PackageDir) {
    $resolved = Resolve-DownloadSource $Source $Version $arch
    Write-Host ((Get-InstallText 'Download source: {0} ({1})' '下载源：{0}（{1}）') -f $resolved.Source,$resolved.Version)
    if ($resolved.Source -eq 'github') {
        $sourceWork = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-source-'+[Guid]::NewGuid().ToString('N'))
        Protect-Directory $sourceWork
        New-GitHubPackage $resolved $sourceWork
        $PackageDir = $sourceWork
    } else { $ReleaseUrl = $resolved.ReleaseUrl }
}
if ($PackageDir -and -not (Test-Path -LiteralPath (Join-Path $PackageDir 'manifest.tsv'))) {
    if (-not (Test-Path -LiteralPath $PackageDir -PathType Container)) { throw ((Get-InstallText 'Package directory not found: {0}' '安装包目录不存在：{0}') -f $PackageDir) }
    $sourceWork = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-source-'+[Guid]::NewGuid().ToString('N'))
    Protect-Directory $sourceWork
    New-LocalPackage $PackageDir $arch $sourceWork $PSCommandPath
    Write-Host ((Get-InstallText 'No manifest.tsv found; verified {0} with its internal checksums.' '未找到 manifest.tsv，已按压缩包内置校验和验证 {0}。') -f (Join-Path $PackageDir "oss-transfer-windows-$arch.zip"))
    $PackageDir = $sourceWork
}

if ($Upgrade) {
    if (-not $InstallDir) {
        $candidates = @{}
        function Add-Installation([string]$Directory) {
            if ($rootExplicit -and -not $Directory.StartsWith($RootDir+'\',[StringComparison]::OrdinalIgnoreCase)) { return }
            $recordPath = Join-Path $Directory 'install.json'
            if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf)) { return }
            if ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { return }
            $record = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
            if ($record.role -notin @('master','agent') -or ($Role -and $record.role -ne $Role) -or ($ServiceName -and $record.serviceName -ne $ServiceName)) { return }
            $candidates[$Directory] = $record
        }
        foreach ($installedRole in @('master','agent')) {
            Add-Installation (Join-Path $RootDir "$installedRole\bin")
            if (-not $rootExplicit) { Add-Installation (Join-Path $env:ProgramFiles "OSS Transfer\$installedRole") }
        }
        foreach ($installedService in @(Get-CimInstance Win32_Service)) {
            if ($installedService.PathName -match '^"([^"]+\\oss-transfer-(?:master|agent)\.exe)"(?:\s|$)') {
                Add-Installation (Split-Path $Matches[1] -Parent)
            }
        }
        if ($candidates.Count -eq 0) { throw 'No managed installation found; use -InstallDir for an installation without a service definition.' }
        Write-Host (Get-InstallText 'Upgrade installations:' '将升级以下服务：')
        foreach ($directory in @($candidates.Keys | Sort-Object)) {
            $listedVersion = Get-RecordedVersion $candidates[$directory]
            if ($listedVersion) { Write-Host "  $($candidates[$directory].serviceName) $($listedVersion): $directory" }
            else { Write-Host "  $($candidates[$directory].serviceName): $directory" }
        }
        if (-not $Yes -and (Read-Host (Get-InstallText 'Back up and upgrade these installations? [y/N]' '备份并升级这些服务？[y/N]')) -notmatch '^[yY]$') { return }
        # Resolve latest before dispatching either role, then pass that fixed URL.
        if ($ReleaseUrl -and $ReleaseUrl.EndsWith('/latest',[StringComparison]::Ordinal)) {
            $uri = [Uri]$ReleaseUrl
            if (-not $uri.IsAbsoluteUri -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or ($uri.Scheme -ne 'https' -and -not ($uri.Scheme -eq 'http' -and $uri.IsLoopback)) -or $uri.AbsolutePath -notmatch '^/[A-Za-z0-9._~/-]+$') { throw 'Release URL must use HTTPS.' }
            $latestManifest = [IO.Path]::GetTempFileName()
            $versionManifest = [IO.Path]::GetTempFileName()
            try {
                function Fetch-VersionManifest([string]$Url,[string]$Target) {
                    $response = Invoke-WebRequest -UseBasicParsing -Uri "$Url/manifest.tsv" -OutFile $Target -PassThru -TimeoutSec 600
                    if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
                    if ($finalUri.Scheme -ne 'https' -and -not ($finalUri.Scheme -eq 'http' -and $finalUri.IsLoopback)) { throw 'Release manifest redirected to an insecure URL.' }
                    if ((Get-Item -LiteralPath $Target).Length -ge 65536) { throw 'Manifest too large.' }
                }
                Fetch-VersionManifest $ReleaseUrl $latestManifest
                $rows = @(Get-Content -LiteralPath $latestManifest)
                if (@($rows | Where-Object { $_ -eq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown release format.' }
                $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
                if ($versions.Count -ne 1) { throw 'Invalid version entry.' }
                $pinnedVersion = ($versions[0] -split "`t")[1]
                if ($pinnedVersion -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { throw 'Invalid latest release version.' }
                $ReleaseUrl = $ReleaseUrl.Substring(0,$ReleaseUrl.Length-7) + '/v' + $pinnedVersion
                Fetch-VersionManifest $ReleaseUrl $versionManifest
                if ((Get-FileHash -LiteralPath $latestManifest -Algorithm SHA256).Hash -cne (Get-FileHash -LiteralPath $versionManifest -Algorithm SHA256).Hash) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
            } finally {
                Remove-Item -LiteralPath $latestManifest,$versionManifest -Force -ErrorAction SilentlyContinue
            }
        }
        foreach ($directory in @($candidates.Keys | Sort-Object)) {
            $childArguments = @{}
            foreach ($key in $PSBoundParameters.Keys) { $childArguments[$key] = $PSBoundParameters[$key] }
            if ($ReleaseUrl) { $childArguments.ReleaseUrl = $ReleaseUrl }
            if ($PackageDir) { $childArguments.PackageDir = $PackageDir; $childArguments.Remove('ReleaseUrl') }
            $childArguments.InstallDir = $directory
            $childArguments.Yes = $true
            $childArguments.Lang = $Lang
            & $PSCommandPath @childArguments
        }
        return
    }
    $recordPath = Join-Path $InstallDir 'install.json'
    if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf) -or ((Get-Item -LiteralPath $recordPath -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'No managed installation found in the selected directory.' }
    $record = Get-Content -LiteralPath $recordPath -Raw | ConvertFrom-Json
    if ($record.role -notin @('master','agent') -or ($Role -and $Role -ne $record.role)) { throw 'Installed role differs from -Role.' }
    $savedRoot = Read-InstallationRoot $record $InstallDir
    if (-not $rootExplicit -and $savedRoot) { $RootDir = $savedRoot }
    $Role = $record.role
    if (-not $ServiceName) { $ServiceName = $record.serviceName }
    if (-not $ConfigDir) { $ConfigDir = Split-Path $record.config -Parent }
    if (-not $CliPath -and $record.PSObject.Properties['cliPath']) { $CliPath = $record.cliPath }
    if (-not $DataDir) {
        if (-not (Test-Path -LiteralPath $record.config -PathType Leaf) -or ((Get-Item -LiteralPath $record.config -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Installed configuration is missing or linked.' }
        $savedConfig = Get-Content -LiteralPath $record.config -Raw | ConvertFrom-Json
        $DataDir = $savedConfig.dataDirectory
        if (-not $DataDir) { throw 'Installed data directory is missing.' }
    }
}
if (-not $Role) { $Role = 'master' }
$enrollmentRequested = $Role -eq 'agent' -and -not [string]::IsNullOrWhiteSpace($env:TRANSFER_JOIN_TOKEN)
if ($enrollmentRequested -and [string]::IsNullOrWhiteSpace($MasterUrl)) {
    throw (Get-InstallText 'An Agent join token requires -MasterUrl. Copy a new join command from Nodes > Add node.' '使用 Agent 加入凭证时必须提供 -MasterUrl。请从执行节点 > 添加节点重新复制加入指令。')
}
if (-not $ServiceName) { $ServiceName = "OSSTransfer$((Get-Culture).TextInfo.ToTitleCase($Role))" }
if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid service name.' }
$base = Join-Path $RootDir $Role
if (-not $InstallDir) { $InstallDir = Join-Path $base 'bin' }
if (-not $ConfigDir) { $ConfigDir = Join-Path $base 'config' }
if (-not $DataDir) { $DataDir = Join-Path $base 'data' }
$autoAdopt = $false
$retainedConfig = Join-Path $ConfigDir 'service.json'
if (-not $Upgrade -and -not $AdoptConfig -and (Test-Path -LiteralPath $retainedConfig -PathType Leaf)) {
    if ((Get-Item -LiteralPath $retainedConfig -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Retained configuration must not be linked.' }
    $savedConfig = Get-Content -LiteralPath $retainedConfig -Raw | ConvertFrom-Json
    if (-not $PSBoundParameters.ContainsKey('DataDir')) { $DataDir = $savedConfig.dataDirectory }
    if (-not $PSBoundParameters.ContainsKey('ServiceName')) { $ServiceName = $savedConfig.serviceName }
    if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid retained service name.' }
    if (-not $PSBoundParameters.ContainsKey('InstallDir')) {
        $savedService = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'" -ErrorAction SilentlyContinue
        $commandPattern = '^"([^"]+\\oss-transfer-'+$Role+'\.exe)" --config "'+[Regex]::Escape($retainedConfig)+'"$'
        if ($savedService -and $savedService.PathName -match $commandPattern) {
            $savedBin = Split-Path $Matches[1] -Parent
            if (-not $rootExplicit -or $savedBin.StartsWith($RootDir+'\',[StringComparison]::OrdinalIgnoreCase)) { $InstallDir = $savedBin }
        }
    }
    $AdoptConfig = $retainedConfig; $autoAdopt = $true
    Write-Host (Get-InstallText 'Retained configuration found; restoring this installation with its existing data.' '检测到保留的配置，使用原有数据恢复安装。')
}
if ($ServiceName -notmatch '^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$') { throw 'Invalid retained service name.' }
function Resolve-BackupDirectory([string]$Requested,[string]$RoleName,[string]$InstallationRoot = '') {
    if ($Requested) { return $Requested }
    if (-not $InstallationRoot) { $InstallationRoot = Join-Path $env:ProgramData 'OSS Transfer' }
    return Join-Path (Join-Path $InstallationRoot $RoleName) 'backups'
}
$BackupDir = Resolve-BackupDirectory $BackupDir $Role $RootDir
if ($Role -eq 'master' -and -not $Upgrade -and -not $AdoptConfig -and -not $WithAgent -and -not $WithoutAgent) {
    if ($Yes) { $WithAgent = $true }
    else { $WithAgent = (Read-Host (Get-InstallText 'Install an Agent on this host as well? [Y/n]' '是否同时安装本机 Agent？[Y/n]')) -notmatch '^[nN]$' }
}
$directories = @($InstallDir,$ConfigDir,$DataDir,$BackupDir)
Assert-DirectoryPath $RootDir
foreach ($path in $directories) { Assert-DirectoryPath $path }
for ($i=0; $i -lt 4; $i++) { for ($j=0; $j -lt 4; $j++) {
    if ($i -ne $j -and ($directories[$i].Equals($directories[$j],[StringComparison]::OrdinalIgnoreCase) -or $directories[$i].StartsWith($directories[$j]+'\',[StringComparison]::OrdinalIgnoreCase))) { throw 'Binary, config, data and backup directories must be separate.' }
} }
function Read-PublishedMasterOrigin([string]$Directory) {
    $path = Join-Path $Directory 'cli-cluster.json'
    Assert-RegularFile $path
    if ((Get-Item -LiteralPath $path).Length -gt 65536) { throw 'Master local connection file is too large.' }
    $connection = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json
    $origin = [string]$connection.masterUrl
    $uri = $null
    if ($connection.role -ne 'master' -or -not [Uri]::TryCreate($origin,[UriKind]::Absolute,[ref]$uri) -or
        $uri.Scheme -notin @('http','https') -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or $uri.AbsolutePath -ne '/') { throw 'Master local connection was not published correctly.' }
    # Preserve the actual listener's origin, including [::1]. Guessing an IPv4
    # loopback from 0.0.0.0 would no longer match the private CLI credential.
    return $origin
}
function New-LocalAgentCheck([string]$Origin) {
    # Only this local control request bypasses proxies. The Agent token must
    # never follow a redirect or be sent through a configured download proxy.
    $request = [Net.WebRequest]::Create($Origin+'/api/auth/current')
    $request.Proxy = $null
    $request.AllowAutoRedirect = $false
    $request.Timeout = 10000
    $request.ReadWriteTimeout = 10000
    return $request
}
function Get-LocalAgentMembership([string]$Origin,[string]$Token) {
    $request = New-LocalAgentCheck $Origin
    $request.Headers['Authorization'] = 'Bearer '+$Token
    $response = $request.GetResponse()
    try {
        if ([int]$response.StatusCode -ne 200) { throw 'Unexpected status from the local Master.' }
        $reader = [IO.StreamReader]::new($response.GetResponseStream())
        try { return ($reader.ReadToEnd() | ConvertFrom-Json) } finally { $reader.Dispose() }
    } finally { $response.Dispose() }
}
function Resolve-LocalAgentRoot([string]$SelectedRoot,[bool]$ExplicitRoot,[string]$MasterInstall,[string]$LegacyMaster) {
    if ($ExplicitRoot) { return $SelectedRoot }
    $suffix = '\master\bin'
    if ($MasterInstall.EndsWith($suffix,[StringComparison]::OrdinalIgnoreCase)) {
        return $MasterInstall.Substring(0,$MasterInstall.Length-$suffix.Length)
    }
    if ($MasterInstall.Equals($LegacyMaster,[StringComparison]::OrdinalIgnoreCase)) { return $SelectedRoot }
    # A custom flat installation gets a sibling Agent directory, not a node
    # silently installed in an unrelated default cluster.
    $separator = $MasterInstall.LastIndexOf('\')
    if ($separator -lt 0) { throw 'Master installation path must be absolute.' }
    return $MasterInstall.Substring(0,$separator)+'\oss-transfer-local-agent'
}
function Protect-File([string]$Path) {
    Assert-RegularFile $Path
    $acl = New-Object Security.AccessControl.FileSecurity
    $acl.SetAccessRuleProtection($true,$false)
    foreach ($sid in @('S-1-5-18','S-1-5-32-544',$identity.User.Value)) {
        $principal = New-Object Security.Principal.SecurityIdentifier($sid)
        $rule = New-Object Security.AccessControl.FileSystemAccessRule($principal,'FullControl','Allow')
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $Path -AclObject $acl
}
$config = Join-Path $ConfigDir 'service.json'
$binary = Join-Path $InstallDir "oss-transfer-$Role.exe"
$metadata = Join-Path $InstallDir 'install.json'
if (-not $CliPath) { $CliPath = Join-Path $InstallDir 'oss-transfer-cli.exe' }
Assert-DirectoryPath (Split-Path $CliPath -Parent)
if ([IO.Path]::GetFileName($CliPath) -cne 'oss-transfer-cli.exe') { throw 'CLI path must end in oss-transfer-cli.exe.' }
foreach ($path in @($ConfigDir,$DataDir,$BackupDir)) {
    if ($CliPath.StartsWith($path+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'CLI must be outside configuration, data and backup directories.' }
}
$hadCli = Test-Path -LiteralPath $CliPath
if ($hadCli) { Assert-RegularFile $CliPath }
$hadCliSidecars = $false
foreach ($suffix in @('cluster.json','local-auth.json')) {
    $sidecar = $CliPath+'.'+$suffix
    if (Get-Item -LiteralPath $sidecar -Force -ErrorAction SilentlyContinue) {
        Assert-RegularFile $sidecar
        $hadCliSidecars = $true
    }
}
$hadDataCLIConnections = $false
foreach ($name in @('cli-cluster.json','cli-local-auth.json')) {
    $connection = Join-Path $DataDir $name
    if (Get-Item -LiteralPath $connection -Force -ErrorAction SilentlyContinue) {
        Assert-RegularFile $connection
        $hadDataCLIConnections = $true
    }
}
$cliChanged = $false
$database = Join-Path $DataDir "$Role.db"
$existing = Test-Path -LiteralPath $metadata
$hadBinary = Test-Path -LiteralPath $binary
if ($hadBinary) { Assert-RegularFile $binary }
$service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($existing) {
    Assert-RegularFile $metadata; Assert-RegularFile $config
    $installed = Get-Content -LiteralPath $metadata -Raw | ConvertFrom-Json
    if ($installed.role -ne $Role -or $installed.serviceName -ne $ServiceName -or $installed.config -ne $config) { throw 'Existing installation identity does not match.' }
} else {
    if ($Upgrade) { throw 'No managed installation found; V4.0.x requires database migration first.' }
    if ($service) {
        $retainedService = Get-CimInstance Win32_Service -Filter "Name='$ServiceName'"
        $expectedCommand = '"'+$binary+'" --config "'+$config+'"'
        if (-not $autoAdopt -or $retainedService.PathName -cne $expectedCommand -or $retainedService.StartName -ne 'LocalSystem') { throw 'An unmanaged service already exists.' }
    }
    foreach ($path in @($InstallDir,$ConfigDir,$DataDir)) {
        if ($AdoptConfig -and $path -eq $DataDir) { continue }
        if ($autoAdopt -and $path -eq $ConfigDir) { continue }
        if ($autoAdopt -and $path -eq $InstallDir) {
            foreach ($entry in @(Get-ChildItem -LiteralPath $path -Force -ErrorAction SilentlyContinue)) {
                if ($entry.Name -notin @("oss-transfer-$Role.exe",'oss-transfer-cli.exe','oss-transfer-cli.exe.cluster.json','oss-transfer-cli.exe.local-auth.json') -or $entry.PSIsContainer -or ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Unexpected file in retained installation: $($entry.FullName)" }
            }
            continue
        }
        if ((Test-Path -LiteralPath $path) -and @(Get-ChildItem -LiteralPath $path -Force).Count -gt 0) { throw "Refusing nonempty directory: $path" }
    }
}
if ($existing -and $installed.PSObject.Properties['cliPath'] -and $installed.cliPath -ne $CliPath) { throw 'CLI path differs from the installed path; keep -CliPath unchanged during upgrade.' }
$retainedCLI = $false
if ($AdoptConfig -and $hadCliSidecars -and $hadDataCLIConnections) {
    $retainedCLI = $true
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        $sidecar = $CliPath+'.'+$suffix
        $dataSidecar = Join-Path $DataDir ('cli-'+$suffix)
        if (-not (Test-Path -LiteralPath $sidecar) -or -not (Test-Path -LiteralPath $dataSidecar) -or
            (Get-FileHash -LiteralPath $sidecar -Algorithm SHA256).Hash -cne (Get-FileHash -LiteralPath $dataSidecar -Algorithm SHA256).Hash) { $retainedCLI = $false; break }
    }
}
if (($hadCli -or $hadCliSidecars) -and (-not $existing -or -not $installed.PSObject.Properties['cliPath'] -or $installed.cliPath -ne $CliPath) -and -not $ReplaceCli -and -not $retainedCLI -and -not ($autoAdopt -and $CliPath -ceq (Join-Path $InstallDir 'oss-transfer-cli.exe'))) { throw "CLI already exists: $CliPath; use -ReplaceCli to back it up and replace it, or choose -CliPath." }
$work = Join-Path ([IO.Path]::GetTempPath()) ('oss-transfer-install-'+[Guid]::NewGuid().ToString('N'))
Protect-Directory $work
$changed = $false
$installationSucceeded = $false
$agentMaintenanceStarted = $false
$script:agentWaitingForMaster = $false
$enrollmentAttempted = $false
$enrollmentJoined = $false
$enrollmentPlan = ''
$switchStarted = $false
$switchToken = ''
$script:enrollmentOutput = ''
$backup = $null
$script:ownedBackup = $null
$script:startupCommitted = $false
$hadDatabaseBackup = $false
$wasRunning = $false
$oldService = $null
$masterPackageStage = $null
function Fetch([string]$Name) {
    $target = Join-Path $work $Name
    if ($PackageDir) { $source=Join-Path $PackageDir $Name; Assert-RegularFile $source; Copy-Item -LiteralPath $source -Destination $target }
    else {
        $response = Invoke-WebRequest -UseBasicParsing -Uri "$ReleaseUrl/$Name" -OutFile $target -PassThru -TimeoutSec 600
        if ($response.BaseResponse.PSObject.Properties['ResponseUri']) { $finalUri = $response.BaseResponse.ResponseUri } else { $finalUri = $response.BaseResponse.RequestMessage.RequestUri }
        if (-not (Test-ReleaseDownloadUrl ([string]$finalUri) $ReleaseUrl $MasterUrl)) { throw 'Release download redirected outside its trusted source.' }
    }
    return $target
}
function Invoke-Native([string]$Executable,[string[]]$Arguments) {
    # Windows PowerShell 5.1 treats native stderr as an ErrorRecord. Progress
    # messages must not abort an upgrade; the process exit code decides success.
    $savedPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        # Native commands update the global automatic variable. A local value
        # would shadow it in Windows PowerShell 5.1.
        $global:LASTEXITCODE = $null
        $output = & $Executable @Arguments
        $exitCode = $global:LASTEXITCODE
    } finally { $ErrorActionPreference = $savedPreference }
    if ($null -eq $exitCode -or $exitCode -ne 0) { throw "Native command failed (exit $exitCode)." }
    return $output
}
# Runs the Agent's join and keeps its explanation (stderr) for the failure
# advice: the Master refuses an unusable invitation with HTTP 403 and a
# registered node or address with HTTP 409.
function Invoke-Enrollment([string]$Executable,[string[]]$Arguments) {
    $savedPreference = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $global:LASTEXITCODE = $null
        $streams = @(& $Executable @Arguments 2>&1)
        $exitCode = $global:LASTEXITCODE
    } finally { $ErrorActionPreference = $savedPreference }
    $messages = @($streams | Where-Object { $_ -is [Management.Automation.ErrorRecord] } | ForEach-Object { $_.ToString() })
    $script:enrollmentOutput = $messages -join "`n"
    foreach ($message in $messages) { Write-Host $message }
    if ($null -eq $exitCode -or $exitCode -ne 0) { throw "Native command failed (exit $exitCode)." }
    return @($streams | Where-Object { $_ -isnot [Management.Automation.ErrorRecord] })
}
function Get-AgentPlan([string]$Mode) {
    $env:OSS_TRANSFER_JOIN_TOKEN = $env:TRANSFER_JOIN_TOKEN
    try {
        $result = @(Invoke-Enrollment $candidate @('--config',$sourceConfig,'--master-url',$MasterUrl,'--plan-enrollment',$Mode))
    } catch {
        if ($script:enrollmentOutput -match 'HTTP 403') { throw (Get-InstallText 'Invalid or expired invitation. Generate a new command in Nodes > Add node.' '邀请无效或已过期，请在“执行节点 → 添加节点”生成新命令。') }
        if ($script:enrollmentOutput -match 'HTTP 409') { throw (Get-InstallText 'The address is already taken. Use a different node address.' '节点地址已被占用，请换一个地址。') }
        throw (Get-InstallText 'Cannot check the invitation. Check the Master address and version.' '无法核验邀请，请检查 Master 地址和版本。')
    } finally { Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue }
    if ($result.Count -ne 1) { throw 'Invalid Agent enrollment plan.' }
    $pair = $result[0] -split "`t",2
    if ($pair.Count -ne 2 -or $pair[0] -notin @('current','rejoin','legacy','inspect','switch','pending') -or ($Mode -eq 'offline' -and $pair[0] -eq 'inspect')) {
        throw 'Invalid Agent enrollment plan.'
    }
    $script:enrollmentOrigin = $pair[1]
    if ($pair[0] -eq 'pending' -and $SwitchMaster) {
        throw (Get-InstallText 'Finish the first enrollment without -SwitchMaster.' '请去掉 -SwitchMaster，先完成首次加入。')
    }
    if ($pair[0] -eq 'legacy' -and $SwitchMaster) {
        throw (Get-InstallText 'Update the Master before switching.' '切换前请先更新目标 Master。')
    }
    if ($pair[0] -eq 'switch') {
        if ($pair[1] -ceq $MasterUrl) {
            Write-Host ((Get-InstallText 'Same address ({0}), but this Master has no record of the original node.' '地址仍是 {0}，但此 Master 没有原节点的注册记录。') -f $MasterUrl)
        } else {
            Write-Host ((Get-InstallText 'Switch Agent  {0} → {1}' '切换 Agent  {0} → {1}') -f $pair[1],$MasterUrl)
        }
        Write-Warning (Get-InstallText 'Stop old tasks first. Old data stays on this disk. The new cluster starts without the old tasks or progress.' '请先停止旧任务。旧数据将保留在本机，新集群不会继承任务和进度。')
        if (-not $SwitchMaster) {
            if ([Console]::IsInputRedirected) { throw (Get-InstallText 'Confirm from a terminal or explicitly use -SwitchMaster.' '请在终端运行并确认切换。无人值守时需明确指定 -SwitchMaster。') }
            if ((Read-Host (Get-InstallText 'Switch to this Master? [y/N]' '确认切换？[y/N]')) -notmatch '^(y|yes|是)$') { return 'cancel' }
        }
    }
    return $pair[0]
}
function Prepare-MasterPackages {
    if ($Role -ne 'master') { return }
    $script:masterPackageStage = Join-Path $work 'packages'
    [IO.Directory]::CreateDirectory($script:masterPackageStage) | Out-Null
    Copy-Item -LiteralPath $manifest -Destination (Join-Path $script:masterPackageStage 'manifest.tsv')
    foreach ($assetName in @('install.sh','native-install.sh','Install.ps1')) {
        $assets = @($rows | Where-Object { $_.StartsWith("asset`t$assetName`t") })
        # Older release manifests do not describe every installer. Their
        # original upstream join workflow remains available.
        if ($assets.Count -eq 0) { continue }
        if ($assets.Count -ne 1) { throw 'Duplicate installer asset.' }
        $asset = $assets[0] -split "`t"
        if ($asset.Count -ne 4 -or $asset[2] -cnotmatch '^[a-f0-9]{64}$' -or $asset[3] -cnotmatch '^[1-9][0-9]{0,6}$' -or [long]$asset[3] -gt 1048576) { throw 'Invalid installer asset.' }
        $source = Fetch $assetName
        if ((Get-Item -LiteralPath $source).Length -ne [long]$asset[3] -or (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant() -cne $asset[2]) { throw 'Installer checksum mismatch.' }
        Copy-Item -LiteralPath $source -Destination (Join-Path $script:masterPackageStage $assetName)
    }
    if (Get-Variable -Name archivePath -ErrorAction SilentlyContinue) {
        Copy-Item -LiteralPath $archivePath -Destination (Join-Path $script:masterPackageStage $archiveName)
    }
    if ($PackageDir) {
        foreach ($line in @($rows | Where-Object { $_.StartsWith("archive`t") })) {
            $entry = $line -split "`t"
            if ($entry.Count -ne 6 -or $entry[1] -cnotmatch '^[a-z0-9]+$' -or $entry[2] -cnotmatch '^[a-z0-9]+$' -or $entry[4] -cnotmatch '^[a-f0-9]{64}$' -or $entry[5] -cnotmatch '^[1-9][0-9]{0,9}$' -or [long]$entry[5] -gt 2147483647) { throw 'Invalid cached archive entry.' }
            $extension = if ($entry[1] -eq 'windows') { 'zip' } else { 'tar.gz' }
            if ($entry[3] -cne "oss-transfer-$($entry[1])-$($entry[2]).$extension") { throw 'Invalid cached archive name.' }
            $source = Join-Path $PackageDir $entry[3]
            if (-not (Test-Path -LiteralPath $source)) { continue }
            Assert-RegularFile $source
            if ((Get-Item -LiteralPath $source).Length -ne [long]$entry[5] -or (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry[4]) { throw 'Cached archive checksum mismatch.' }
            Copy-Item -LiteralPath $source -Destination (Join-Path $script:masterPackageStage $entry[3])
        }
    }
}
function Publish-MasterPackages {
    if (-not $masterPackageStage) { return }
    $destination = Join-Path $DataDir 'packages'
    $incoming = Join-Path $DataDir ('.packages-new-'+[Guid]::NewGuid().ToString('N'))
    $previous = Join-Path $DataDir ('.packages-old-'+[Guid]::NewGuid().ToString('N'))
    Assert-DirectoryPath $destination
    Protect-Directory $incoming
    try {
        Get-ChildItem -LiteralPath $masterPackageStage -File | Copy-Item -Destination $incoming
        if (Test-Path -LiteralPath $destination) { Move-Item -LiteralPath $destination -Destination $previous }
        try { Move-Item -LiteralPath $incoming -Destination $destination }
        catch {
            if (Test-Path -LiteralPath $previous) { Move-Item -LiteralPath $previous -Destination $destination }
            throw
        }
        if (Test-Path -LiteralPath $previous) { Remove-Item -LiteralPath $previous -Recurse -Force }
    } finally {
        if (Test-Path -LiteralPath $incoming) { Remove-Item -LiteralPath $incoming -Recurse -Force }
    }
}
function Service-Record { Get-CimInstance Win32_Service -Filter "Name='$ServiceName'" -ErrorAction SilentlyContinue }
function Maintain-Backups([string]$Action) {
    $script:backupMaintenanceSucceeded = $false
    try {
        $arguments = @('--backup-maintenance',$Action,'--backup-dir',$BackupDir,'--config',$config)
        if ($Action -eq 'complete') { $arguments += @('--backup-entry',[IO.Path]::GetFileName($backup)) }
        $result = (Invoke-Native $candidate $arguments | Out-String) | ConvertFrom-Json
        if ($Action -eq 'prune' -and $result.count -gt 0) {
            Write-Host ((Get-InstallText 'Removed {0} completed temporary backup(s).' '已删除 {0} 份已完成的临时备份。') -f $result.count)
        }
        $script:backupMaintenanceSucceeded = $true
    } catch {
        Write-Warning ("Could not finish upgrade backup maintenance ({0}). Check {1}. {2}" -f $Action,$BackupDir,$_.Exception.Message) -WarningAction Continue
    }
}
function Assert-BackupSpace([long]$Required,[long]$Available) {
    if ($Available -lt $Required) {
        throw ("Not enough space for the upgrade backup: {0} needs {1} MiB; {2} MiB available. Free space or choose -BackupDir on another disk. The service has not been stopped." -f $BackupDir,[Math]::Ceiling($Required/1MB),[Math]::Floor($Available/1MB))
    }
}
function Test-BackupSpace {
    $required = [long](64MB)
    foreach ($path in @($database,($database+'.key'),$binary,$CliPath,($CliPath+'.cluster.json'),($CliPath+'.local-auth.json'),(Join-Path $DataDir 'cli-cluster.json'),(Join-Path $DataDir 'cli-local-auth.json'))) {
        if ($enrollmentPlan -in @('switch','inspect','pending') -and $path -in @($database,($database+'.key'))) { continue }
        if (Test-Path -LiteralPath $path -PathType Leaf) { $required += (Get-Item -LiteralPath $path).Length }
    }
    $driveRoot = [IO.Path]::GetPathRoot($BackupDir)
    $drive = [IO.DriveInfo]::new($driveRoot)
    $available = $drive.AvailableFreeSpace
    Assert-BackupSpace $required $available
}
function Prepare-BackupDirectory {
    Assert-DirectoryPath $BackupDir
    Protect-Directory $BackupDir
    $probe = Join-Path $BackupDir ('.write-test-'+[Guid]::NewGuid().ToString('N'))
    $stream = $null
    $created = $false
    try {
        $stream = [IO.File]::Open($probe,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
        $created = $true
        $stream.WriteByte(0)
        $stream.Flush($true)
    } catch {
        throw ("Cannot write the temporary backup directory: {0}. The service has not been stopped. {1}" -f $BackupDir,$_.Exception.GetBaseException().Message)
    } finally {
        if ($stream) { $stream.Dispose() }
        if ($created) { Remove-Item -LiteralPath $probe -Force }
    }
}
function New-TemporaryBackup {
    $path = Join-Path $BackupDir ($ServiceName+'-'+[DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ')+'-'+[Guid]::NewGuid().ToString('N'))
    if (Test-Path -LiteralPath $path) { throw 'Temporary backup directory already exists.' }
    Protect-Directory $path
    $script:ownedBackup = $path
    Write-Host ((Get-InstallText 'Temporary backup: {0}' '临时备份：{0}') -f $path)
    return $path
}
function Remove-TemporaryBackup([switch]$AfterCancellation) {
    try {
        if (-not $backup -or $backup -cne $script:ownedBackup -or -not (Split-Path $backup -Parent).Equals($BackupDir,[StringComparison]::OrdinalIgnoreCase)) {
            throw 'Temporary backup does not belong to this installation attempt.'
        }
        Assert-DirectoryPath $backup
        # First-time CLI replacement and adoption do not have complete managed
        # installation metadata. Only remove their exact, newly created files.
        foreach ($file in @(Get-ChildItem -LiteralPath $backup -Force)) {
            if ($file.Name -notin @('database','database.key','service.json','binary.exe','cli.exe','cli.cluster.json','cli.local-auth.json','data-cli.cluster.json','data-cli.local-auth.json') -and
                -not ($AfterCancellation -and $file.Name -in @('install.json','service-record.json'))) { throw 'Unexpected temporary backup contents.' }
            Assert-RegularFile $file.FullName
        }
        Remove-Item -LiteralPath $backup -Recurse -Force
        Write-Host ((Get-InstallText 'Removed temporary backup: {0}' '已删除临时备份：{0}') -f $backup)
    } catch {
        Write-Warning ("Could not remove the temporary backup. Retained at {0}. {1}" -f $backup,$_.Exception.GetBaseException().Message) -WarningAction Continue
    }
}
function Finish-TemporaryBackup {
    if (-not $installationSucceeded) { return }
    Commit-Start
    if (-not $script:startupCommitted) {
        if ($backup) { Write-Warning "Startup confirmation was not saved. Backup retained at $backup" -WarningAction Continue }
        return
    }
    if (-not $backup) { return }
    if ((Get-Variable switchStarted -ValueOnly -ErrorAction SilentlyContinue) -or (Get-Variable enrollmentPlan -ValueOnly -ErrorAction SilentlyContinue) -eq 'pending') {
        Write-Host ((Get-InstallText 'Previous configuration: {0}' '原配置备份：{0}') -f $backup)
        return
    }
    if ($existing) {
        Maintain-Backups 'complete'
        if ($script:backupMaintenanceSucceeded -and -not $script:agentWaitingForMaster) { Maintain-Backups 'prune' }
        if (Test-Path -LiteralPath $backup) { Write-Warning "Temporary backup retained at $backup" -WarningAction Continue }
    } else { Remove-TemporaryBackup }
}
function Copy-CLIConnection([string]$Source,[string]$Destination,[bool]$Private) {
    Assert-RegularFile $Source
    if (Get-Item -LiteralPath $Destination -Force -ErrorAction SilentlyContinue) { Assert-RegularFile $Destination }
    $temporary = $Destination+'.restore-'+[Guid]::NewGuid().ToString('N')
    try {
        $empty = [IO.File]::Open($temporary,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
        $empty.Dispose()
        # Protect the empty file before copying any private credential bytes.
        if ($Private) { Protect-File $temporary }
        [IO.File]::WriteAllBytes($temporary,[IO.File]::ReadAllBytes($Source))
        Move-Item -LiteralPath $temporary -Destination $Destination -Force
    } finally {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force }
    }
}
function Backup-CLIConnections {
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        foreach ($kind in @('cli','data-cli')) {
            $source = if ($kind -eq 'cli') { $CliPath+'.'+$suffix } else { Join-Path $DataDir ('cli-'+$suffix) }
            if (Get-Item -LiteralPath $source -Force -ErrorAction SilentlyContinue) {
                Copy-CLIConnection $source (Join-Path $backup ($kind+'.'+$suffix)) $true
            }
        }
    }
}
function Restore-CLIConnections {
    foreach ($suffix in @('cluster.json','local-auth.json')) {
        foreach ($kind in @('cli','data-cli')) {
            $destination = if ($kind -eq 'cli') { $CliPath+'.'+$suffix } else { Join-Path $DataDir ('cli-'+$suffix) }
            if (Get-Item -LiteralPath $destination -Force -ErrorAction SilentlyContinue) { Assert-RegularFile $destination }
            $saved = if ($backup) { Join-Path $backup ($kind+'.'+$suffix) } else { $null }
            if ($saved -and (Get-Item -LiteralPath $saved -Force -ErrorAction SilentlyContinue)) {
                Copy-CLIConnection $saved $destination ($suffix -eq 'local-auth.json')
            } elseif (Test-Path -LiteralPath $destination) {
                Remove-Item -LiteralPath $destination -Force
            }
        }
    }
}
function Stop-OwnedService {
    $current = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($current -and $current.Status -ne 'Stopped') { Stop-Service -Name $ServiceName; $current.WaitForStatus('Stopped',[TimeSpan]::FromSeconds(50)) }
}
function Prepare-Start {
    $script:agentWaitingForMaster = $false
    $script:startupLogLines = 0
    if (Test-Path -LiteralPath $script:logFile -PathType Leaf) {
        $script:startupLogLines = (Get-Content -LiteralPath $script:logFile | Measure-Object).Count
    }
    Protect-Directory (Join-Path $DataDir 'runtime')
    $bytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $script:launchId = -join ($bytes | ForEach-Object { $_.ToString('x2') })
    Write-UTF8 ($script:readyFile+'.request') ($script:launchId+"`n")
    # The service reads this as LocalSystem, independently of its installer.
    Protect-File ($script:readyFile+'.request')
}
function Finish-AgentMaintenance {
    if (-not $script:agentMaintenanceStarted) { return }
    if ($script:agentWaitingForMaster) {
        Write-Warning (Get-InstallText 'Agent upgrade protection expires automatically within 30 minutes.' '任务保护最长 30 分钟后自动解除。') -WarningAction Continue
        return
    }
    try {
        Invoke-Native $candidate @('--config',$config,'--upgrade-maintenance','end','--upgrade-maintenance-file',(Join-Path $work 'agent-maintenance.json')) 2>$null | Out-Null
        $script:agentMaintenanceStarted = $false
    } catch {
        Write-Warning (Get-InstallText 'Agent upgrade protection may still be active. It expires automatically within 30 minutes.' '任务保护可能仍在生效，最长 30 分钟后自动解除。') -WarningAction Continue
    }
}
function Wait-Ready {
    Write-Host ((Get-InstallText 'Waiting for {0} to become ready...' '正在等待 {0} 就绪...') -f $ServiceName)
    $deadline = [DateTime]::UtcNow.AddSeconds($StartupTimeout)
    while ([DateTime]::UtcNow -lt $deadline) {
        $current = Service-Record
        if ($current -and $current.ProcessId -gt 0) {
            & $binary --config $config --check-ready --expect-pid $current.ProcessId --expect-launch-id $script:launchId 2>$null
            if ($LASTEXITCODE -eq 0 -and $current.State -eq 'Running') { return }
            if ($Role -eq 'agent' -and $existing -and -not $enrollmentRequested -and $current.State -eq 'Running' -and (Test-Path -LiteralPath $script:readyFile -PathType Leaf)) {
                & $binary --config $config --check-waiting-for-master --expect-pid $current.ProcessId --expect-launch-id $script:launchId 2>$null
                if ($LASTEXITCODE -eq 0) {
                    $script:agentWaitingForMaster = $true
                    return
                }
            }
        }
        Start-Sleep -Seconds 1
    }
    throw 'Service did not confirm this startup before the timeout.'
}
function Commit-Start {
    $script:startupCommitted = $false
    $temporary = $null
    try {
        if ($script:launchId -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid startup confirmation.' }
        $committed = $script:readyFile+'.committed'
        Assert-DirectoryPath (Split-Path $committed -Parent)
        if (Test-Path -LiteralPath $committed) { Assert-RegularFile $committed }
        $temporary = $committed+'.'+[guid]::NewGuid().ToString('N')
        Write-UTF8 $temporary ($script:launchId+"`n")
        Protect-File $temporary
        # PowerShell converts $null to an empty backup filename for this overload.
        if (Test-Path -LiteralPath $committed) { [IO.File]::Replace($temporary,$committed,[NullString]::Value) }
        else { [IO.File]::Move($temporary,$committed) }
        $script:startupCommitted = $true
    } catch {
        Write-Warning ("Could not confirm the installation for scan cleanup; the service remains available. {0}" -f $_.Exception.GetBaseException().Message) -WarningAction Continue
    } finally {
        if ($temporary) {
            try { Remove-Item -LiteralPath $temporary -Force -ErrorAction SilentlyContinue }
            catch { Write-Warning 'Could not remove the temporary startup confirmation file.' -WarningAction Continue }
        }
    }
}
function Show-InitialCredentials {
    if ($Role -ne 'master' -or -not (Test-Path -LiteralPath $script:logFile -PathType Leaf)) { return }
    $index = 0
    $password = $null
    $token = $null
    # Only inspect this launch, not credentials retained in older log lines.
    Get-Content -LiteralPath $script:logFile | ForEach-Object {
        $index++
        if ($index -gt $script:startupLogLines -and $_ -cmatch '^Initial password: ([A-Za-z0-9_-]+)$') { $password = $Matches[1] }
        if ($index -gt $script:startupLogLines -and $_ -cmatch '^Open the console to complete setup\. Setup token: ([A-Za-z0-9_-]+)$') { $token = $Matches[1] }
    }
    if ($password) {
        Write-Host (Get-InstallText "`nInitial administrator: admin" "`n初始管理员：admin")
        Write-Host ((Get-InstallText 'Initial password: {0}' '初始密码：{0}') -f $password)
    } elseif ($token) { Write-Host ((Get-InstallText "`nSetup token: {0}" "`n初始化密钥：{0}") -f $token) }
}
function Get-LocalAccessAddress {
    $candidates = @()
    try {
    foreach ($network in [Net.NetworkInformation.NetworkInterface]::GetAllNetworkInterfaces()) {
        if ($network.OperationalStatus -ne [Net.NetworkInformation.OperationalStatus]::Up -or
            $network.NetworkInterfaceType -in @([Net.NetworkInformation.NetworkInterfaceType]::Loopback,[Net.NetworkInformation.NetworkInterfaceType]::Tunnel)) { continue }
        $properties = $network.GetIPProperties()
        foreach ($unicast in $properties.UnicastAddresses) {
            $address = $unicast.Address
            if ([Net.IPAddress]::IsLoopback($address) -or $address.Equals([Net.IPAddress]::Any) -or
                $address.Equals([Net.IPAddress]::IPv6Any) -or $address.IsIPv6LinkLocal -or
                $address.ToString().StartsWith('169.254.')) { continue }
            $priority = if ($address.AddressFamily -eq [Net.Sockets.AddressFamily]::InterNetwork) { 0 } else { 2 }
            if (@($properties.GatewayAddresses).Count -eq 0) { $priority++ }
            $candidates += [PSCustomObject]@{priority=$priority;address=$address.ToString()}
        }
    }
    } catch { return 'localhost' }
    $selected = $candidates | Sort-Object priority,address | Select-Object -First 1
    if ($selected) { return $selected.address }
    return 'localhost'
}
function Get-MasterAccessUrl([string]$Binding,[string]$LocalAddress) {
    if ($Binding.StartsWith(':')) { $Binding = '0.0.0.0'+$Binding }
    $uri = [Uri]('http://'+$Binding)
    $address = $uri.Host.Trim([char[]]'[]')
    if ($address -in @('0.0.0.0','::')) { $address = $LocalAddress }
    if (-not $address -or $address -in @('0.0.0.0','::')) { $address = 'localhost' }
    if ($address.Contains(':')) { $address = '['+$address+']' }
    return 'http://'+$address+':'+$uri.Port
}
function Show-MasterAccess {
    if ($Role -ne 'master') { return }
    $settings = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
    $binding = '0.0.0.0:1685'
    if ($settings.PSObject.Properties['listen'] -and $settings.listen) { $binding = [string]$settings.listen }
    $url = Get-MasterAccessUrl $binding (Get-LocalAccessAddress)
    Write-Host ((Get-InstallText 'Web console: {0}' '访问地址：{0}') -f $url) -ForegroundColor Cyan
    if ($binding -match '^(?:0\.0\.0\.0|\[::\])?:[0-9]+$') {
        Write-Host (Get-InstallText 'Web UI listens on all interfaces. Restrict access to trusted IPs.' 'Web 控制台监听所有网卡，请限制来源 IP。') -ForegroundColor Yellow
    }
}
function Show-InstallationSummary {
    if ($Role -eq 'agent' -and $script:agentWaitingForMaster) {
        Write-Host ((Get-InstallText 'Agent {0} upgraded locally, waiting for the Master. The Agent will reconnect automatically.' 'Agent {0} 本机升级完成，等待连接 Master。Agent 会自动重连。') -f $version)
    } else {
        Write-Host ((Get-InstallText "`nInstallation successful: {0} {1}" "`n安装成功：{0} {1}") -f $Role,$version) -ForegroundColor Green
    }
    Show-MasterAccess
    Write-Host ((Get-InstallText 'Service: {0}' '服务：{0}') -f $ServiceName)
    Write-Host ('Installation: '+$InstallDir)
    Write-Host ((Get-InstallText 'Configuration: {0}' '配置文件：{0}') -f $config)
    Write-Host ((Get-InstallText 'Data: {0}' '数据目录：{0}') -f $DataDir)
    Write-Host ('CLI: '+$CliPath)
    Write-Host ("Tasks: & '"+$CliPath.Replace("'","''")+"' task list")
    Write-Host ((Get-InstallText 'Log: {0}' '日志：{0}') -f $script:logFile)
}
try {
    if ($ReleaseUrl) {
        $ReleaseUrl = $ReleaseUrl.TrimEnd('/')
        $uri = [Uri]$ReleaseUrl
        $masterPackages = $Role -eq 'agent' -and (Test-MasterPackageUrl $ReleaseUrl $MasterUrl)
        if (-not $uri.IsAbsoluteUri -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or ($uri.Scheme -ne 'https' -and -not ($uri.Scheme -eq 'http' -and ($uri.IsLoopback -or $masterPackages))) -or $uri.AbsolutePath -notmatch '^/[A-Za-z0-9._~/-]+$') { throw 'Release URL must use HTTPS or the selected Master invitation.' }
    }
    $manifest = Fetch 'manifest.tsv'
    if ((Get-Item $manifest).Length -ge 65536) { throw 'Manifest too large.' }
    $rows = @(Get-Content -LiteralPath $manifest)
    if (@($rows | Where-Object { $_ -eq "format`toss-transfer-go-v1" }).Count -ne 1) { throw 'Unknown manifest format.' }
    $versions = @($rows | Where-Object { $_.StartsWith("version`t") })
    if ($versions.Count -ne 1) { throw 'Invalid version entry.' }
    $version = ($versions[0] -split "`t")[1]
    if ($version -notmatch '^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$') { throw 'Invalid release version.' }
    Assert-RequestedRelease $requestedVersion $version $PackageDir
    if ($ReleaseUrl.EndsWith('/latest',[StringComparison]::Ordinal)) {
        if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$') { throw 'Invalid latest release version.' }
        $latestHash = (Get-FileHash -LiteralPath $manifest -Algorithm SHA256).Hash
        $ReleaseUrl = $ReleaseUrl.Substring(0,$ReleaseUrl.Length-7) + '/v' + $version
        $manifest = Fetch 'manifest.tsv'
        if ((Get-FileHash -LiteralPath $manifest -Algorithm SHA256).Hash -cne $latestHash) { throw 'Latest and versioned release manifests differ; retry after publication finishes.' }
    }
    # Data written by a newer release may not be readable by an older one.
    # install.json names the release that last used this data.
    $recordedVersion = if ($existing) { Get-RecordedVersion $installed } else { '' }
    $retainedVersion = Join-Path $ConfigDir 'installed-version'
    if ($autoAdopt -and (Test-Path -LiteralPath $retainedVersion)) {
        Assert-RegularFile $retainedVersion
        $recordedVersion = (Get-Content -LiteralPath $retainedVersion -Raw -Encoding UTF8).Trim()
    }
    if ($recordedVersion -and (Test-OlderRelease $version $recordedVersion)) {
        if ($Force) {
            Write-Warning ((Get-InstallText 'Installing {0}, older than {1}, which last used this data (-Force).' '将安装 {0}，比上次使用这些数据的 {1} 更旧（已加 -Force）。') -f $version,$recordedVersion)
        } elseif (-not $Yes) {
            if ((Read-Host ((Get-InstallText 'The {0} data was last used by {1}; {2} is older and may not read it. Install {2} anyway? [y/N]' '{0} 的数据上次由 {1} 使用；{2} 是更旧的版本，可能无法读取这些数据。仍要安装 {2} 吗？[y/N]') -f $ServiceName,$recordedVersion,$version)) -notmatch '^[yY]$') {
                Write-Host (Get-InstallText 'Cancelled; nothing was changed.' '已取消，未做任何更改。')
                return
            }
        } else {
            throw ((Get-InstallText 'The {0} data was last used by {1}; {2} is older and may not read it. Nothing was changed. Add -Version {1} to install that release, or -Force to install {2} anyway.' '{0} 的数据上次由 {1} 使用；{2} 是更旧的版本，可能无法读取这些数据。未做任何更改。请加 -Version {1} 安装该版本，或加 -Force 仍安装 {2}。') -f $ServiceName,$recordedVersion,$version)
        }
    }
    $filename = "oss-transfer-$Role-windows-$arch.exe"
    $records = @($rows | Where-Object { $_.StartsWith("file`twindows`t$arch`t$Role`t") })
    if ($records.Count -ne 1) { throw 'Missing or duplicate platform binary.' }
    $record = $records[0] -split "`t"
    if ($record.Count -ne 7 -or $record[4] -cne $filename -or $record[5] -notmatch '^[a-f0-9]{64}$' -or $record[6] -notmatch '^[0-9]+$') { throw 'Invalid binary manifest entry.' }
    $cliFilename = "oss-transfer-cli-windows-$arch.exe"
    $cliRecords = @($rows | Where-Object { $_.StartsWith("file`twindows`t$arch`tcli`t") })
    if ($cliRecords.Count -ne 1) { throw 'Missing or duplicate CLI binary.' }
    $cliRecord = $cliRecords[0] -split "`t"
    if ($cliRecord.Count -ne 7 -or $cliRecord[4] -cne $cliFilename -or $cliRecord[5] -notmatch '^[a-f0-9]{64}$' -or $cliRecord[6] -notmatch '^[0-9]+$') { throw 'Invalid CLI manifest entry.' }
    if (@($rows | Where-Object { $_.StartsWith("archive`t") }).Count -gt 0) {
        $archiveRoot = "oss-transfer-windows-$arch"
        $archiveName = "$archiveRoot.zip"
        $archiveRecords = @($rows | Where-Object { $_.StartsWith("archive`twindows`t$arch`t") })
        if ($archiveRecords.Count -ne 1) { throw 'Missing or duplicate platform archive.' }
        $archiveRecord = $archiveRecords[0] -split "`t"
        if ($archiveRecord.Count -ne 6 -or $archiveRecord[3] -cne $archiveName -or $archiveRecord[4] -notmatch '^[a-f0-9]{64}$' -or $archiveRecord[5] -notmatch '^[0-9]+$') { throw 'Invalid archive manifest entry.' }
        $archivePath = Fetch $archiveName
        if ((Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $archiveRecord[4] -or (Get-Item $archivePath).Length -ne [long]$archiveRecord[5]) { throw 'Archive checksum mismatch.' }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
        try {
            foreach ($binaryRecord in @($record,$cliRecord)) {
                $member = "$archiveRoot/oss-transfer-$($binaryRecord[3]).exe"
                $entries = @($archive.Entries | Where-Object { $_.FullName -ceq $member })
                if ($entries.Count -ne 1) { throw "Archive member must occur once: $member" }
                $entry = $entries[0]
                $kind = ($entry.ExternalAttributes -shr 16) -band 0xF000
                if ($kind -notin @(0,0x8000) -or ($entry.ExternalAttributes -band 0x10) -ne 0 -or $entry.Length -ne [long]$binaryRecord[6]) { throw "Archive member must be a regular file of the expected size: $member" }
                $destination = Join-Path $work $binaryRecord[4]
                $entryStream = $entry.Open()
                try {
                    $targetStream = [IO.File]::Create($destination)
                    try { $entryStream.CopyTo($targetStream) } finally { $targetStream.Dispose() }
                } finally { $entryStream.Dispose() }
            }
        } finally { $archive.Dispose() }
        $candidate = Join-Path $work $filename
        $cliCandidate = Join-Path $work $cliFilename
    } else {
        # Older releases publish individual binaries instead of archive rows.
        $candidate = Fetch $filename
        $cliCandidate = Fetch $cliFilename
    }
    if ((Get-FileHash -LiteralPath $candidate -Algorithm SHA256).Hash.ToLowerInvariant() -cne $record[5] -or (Get-Item $candidate).Length -ne [long]$record[6]) { throw 'Binary checksum mismatch.' }
    if ((Get-FileHash -LiteralPath $cliCandidate -Algorithm SHA256).Hash.ToLowerInvariant() -cne $cliRecord[5] -or (Get-Item $cliCandidate).Length -ne [long]$cliRecord[6]) { throw 'CLI checksum mismatch.' }
    $versionOutput = Invoke-Native $candidate @('--version')
    if (-not $versionOutput.StartsWith("oss-transfer-$Role $version ")) { throw 'Binary version or platform check failed.' }
    $cliVersion = (Invoke-Native $cliCandidate @('--version','--json') | ConvertFrom-Json).version
    if ($cliVersion -cne $version) { throw 'CLI version or platform check failed.' }
    Prepare-MasterPackages
    if ($existing -or $AdoptConfig) {
        $sourceConfig = if ($AdoptConfig) { $AdoptConfig } else { $config }
        Assert-RegularFile $sourceConfig
        $configLines = @(Invoke-Native $candidate @('--config',$sourceConfig,'--check-config'))
        $fields = @{}
        foreach ($line in $configLines) { $pair=$line -split "`t",2; $fields[$pair[0]]=$pair[1] }
        if ($fields.serviceName -ne $ServiceName -or $fields.dataDirectory -ne $DataDir) { throw 'Configured service/data paths differ; use matching installer arguments.' }
        $script:readyFile = $fields.readyFile
        $script:logFile = $fields.logFile
        if ($Role -eq 'agent' -and (Test-Path -LiteralPath (Join-Path $DataDir '.oss-transfer-switching'))) {
            if ($fields['enrollmentPlan'] -ne '1') { throw (Get-InstallText 'Use the current Agent package to recover an interrupted switch.' '上次切换中断，请用新版 Agent 安装包恢复。') }
            Write-Host (Get-InstallText 'Restoring files from an interrupted Agent switch...' '上次切换中断，正在恢复原 Agent 文件…')
            Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
            Invoke-Native $candidate @('--config',$sourceConfig,'--rollback-master-switch') | Out-Null
        }
        Assert-RegularFile $database
        if ((Get-Item -LiteralPath $database).Length -eq 0) { throw 'Existing Go database is empty; refusing to initialize a replacement.' }
        if ($AdoptConfig) {
            $freshConfig = Join-Path $work 'service.json'
            Copy-Item -LiteralPath $sourceConfig -Destination $freshConfig
        }
    } else {
        if ($Role -eq 'agent' -and (-not $MasterUrl -or -not $env:TRANSFER_JOIN_TOKEN)) { throw 'Copy an Agent join command from Nodes > Add node.' }
        $script:readyFile = Join-Path $DataDir 'runtime\ready'
        $script:logFile = Join-Path $DataDir 'logs\service.log'
        $settings = @{ serviceName=$ServiceName; dataDirectory=$DataDir; readyFile=$script:readyFile; logFile=$script:logFile }
        if ($Role -eq 'master') { $settings.listen = $Listen }
        $freshConfig = Join-Path $work 'service.json'
        Write-UTF8 $freshConfig ($settings | ConvertTo-Json)
        Invoke-Native $candidate @('--config',$freshConfig,'--check-config') | Out-Null
    }
    if ((Test-Path (Join-Path $DataDir 'CURRENT')) -or (Test-Path (Join-Path $DataDir 'rocksdb\CURRENT'))) { throw 'RocksDB requires an explicit migration.' }
    $confirmation = if ($recordedVersion) { (Get-InstallText 'Install {0} {1}, replacing {2}? [y/N]' '安装 {0} {1}，替换当前的 {2}？[y/N]') -f $Role,$version,$recordedVersion } else { (Get-InstallText 'Install {0} {1}? [y/N]' '安装 {0} {1}？[y/N]') -f $Role,$version }
    if ($SwitchMaster -and -not ($existing -or $AdoptConfig)) {
        throw (Get-InstallText 'Switching requires an existing Agent.' '未找到需要切换的 Agent。')
    }
    if (($existing -or $AdoptConfig) -and $enrollmentRequested) {
        if ($fields['enrollmentPlan'] -eq '1') {
            $enrollmentPlan = Get-AgentPlan 'check'
            if ($enrollmentPlan -eq 'cancel') { Write-Host (Get-InstallText 'Switch cancelled.' '已取消切换。'); return }
            if ($enrollmentPlan -eq 'current' -and $script:enrollmentOrigin -ceq $MasterUrl -and $existing -and
                $service -and $service.Status -eq 'Running' -and $hadBinary -and $hadCli -and -not $Force -and
                (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -eq $record[5] -and
                (Get-FileHash -LiteralPath $CliPath -Algorithm SHA256).Hash -eq $cliRecord[5]) {
                Write-Host (Get-InstallText 'Agent already joined this Master.' 'Agent 已加入此 Master。')
                return
            }
        } else {
            $connection = Join-Path $DataDir 'cli-cluster.json'
            if ($SwitchMaster -or ((Test-Path -LiteralPath $connection) -and (Get-Content -LiteralPath $connection -Raw | ConvertFrom-Json).masterUrl -cne $MasterUrl)) {
                throw (Get-InstallText 'This package cannot switch Masters. Update the Master and use its new invitation.' '此安装包不支持切换集群。请先更新 Master，再使用新邀请。')
            }
        }
    }
    if (-not $Yes -and $enrollmentPlan -notin @('switch','inspect') -and (Read-Host $confirmation) -notmatch '^[yY]$') { return }
    if ($existing -or $AdoptConfig -or $hadCli -or $hadCliSidecars -or $hadDataCLIConnections) {
        Prepare-BackupDirectory
        if ($existing -and $enrollmentPlan -notin @('switch','inspect')) { Maintain-Backups 'prune' }
        Test-BackupSpace
    }
    foreach ($path in $directories) { Protect-Directory $path }
    if ($existing) {
        $backup = New-TemporaryBackup
        if ($hadBinary) { Copy-Item -LiteralPath $binary -Destination (Join-Path $backup 'binary.exe') }
        Copy-Item -LiteralPath $config -Destination (Join-Path $backup 'service.json')
        Copy-Item -LiteralPath $metadata -Destination (Join-Path $backup 'install.json')
        $oldService = Service-Record
        if ($oldService) {
            if ($oldService.StartName -ne 'LocalSystem') { throw 'Review the custom service account before upgrading.' }
            Write-UTF8 (Join-Path $backup 'service-record.json') ($oldService | Select-Object PathName,StartMode | ConvertTo-Json)
            $wasRunning = $oldService.State -ne 'Stopped'
        }
        if ($Role -eq 'agent' -and -not $enrollmentRequested) {
            Write-Host (Get-InstallText 'Protecting Agent tasks during the upgrade...' '正在保留 Agent 上的任务进度...')
            # Old Agents and offline Masters may not provide a local grant.
            try {
                Invoke-Native $candidate @('--config',$config,'--upgrade-maintenance','begin','--upgrade-maintenance-file',(Join-Path $work 'agent-maintenance.json')) 2>$null | Out-Null
                $agentMaintenanceStarted = $true
            } catch {
                Write-Warning (Get-InstallText 'Continuing the local upgrade without confirmed protection. Other nodes may take over tasks while this Agent is offline.' '未确认任务保护，继续本地升级。Agent 离线期间，其他节点可能接管任务。') -WarningAction Continue
            }
        }
        $changed = $true
        Write-Host ((Get-InstallText 'Stopping {0}...' '正在停止 {0}...') -f $ServiceName)
        Stop-OwnedService
    } elseif ($AdoptConfig) {
        $backup = New-TemporaryBackup
        Copy-Item -LiteralPath $freshConfig -Destination (Join-Path $backup 'service.json')
        if ($autoAdopt -and $hadBinary) { Copy-Item -LiteralPath $binary -Destination (Join-Path $backup 'binary.exe') }
        if ($autoAdopt -and $service) {
            $oldService = Service-Record
            $wasRunning = $oldService.State -ne 'Stopped'
            $changed = $true
            Stop-OwnedService
        }
    }
    if ($existing -or $AdoptConfig) {
        if ($enrollmentPlan -eq 'inspect') {
            $enrollmentPlan = Get-AgentPlan 'offline'
            if ($enrollmentPlan -eq 'cancel') {
                if ($wasRunning) { Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready }
                $changed = $false
                if ($backup) { Remove-TemporaryBackup -AfterCancellation }
                Write-Host (Get-InstallText 'Switch cancelled.' '已取消切换。')
                return
            }
            if ($enrollmentPlan -ne 'switch') { Test-BackupSpace }
        }
        if ($enrollmentPlan -notin @('switch','pending')) {
            Invoke-Native $candidate @('--config',(Join-Path $backup 'service.json'),'--backup-state',(Join-Path $backup 'database')) | Out-Null
            $hadDatabaseBackup = $true
        }
    }
    if ($hadCli -or $hadCliSidecars -or $hadDataCLIConnections) {
        if (-not $backup) {
            $backup = New-TemporaryBackup
        }
        if ($hadCli) { Copy-Item -LiteralPath $CliPath -Destination (Join-Path $backup 'cli.exe') }
        Backup-CLIConnections
    }
    $changed = $true
    Write-Host ((Get-InstallText 'Installing {0} {1}...' '正在安装 {0} {1}...') -f $Role,$version)
    Copy-Item -LiteralPath $candidate -Destination ($binary+'.new')
    Move-Item -LiteralPath ($binary+'.new') -Destination $binary -Force
    [IO.Directory]::CreateDirectory((Split-Path $CliPath -Parent)) | Out-Null
    Copy-Item -LiteralPath $cliCandidate -Destination ($CliPath+'.new')
    Move-Item -LiteralPath ($CliPath+'.new') -Destination $CliPath -Force
    $cliChanged = $true
    if (-not $existing) { Copy-Item -LiteralPath $freshConfig -Destination $config }
    $installationRecord = @{role=$Role; serviceName=$ServiceName; config=$config; version=$version; cliPath=$CliPath; backupDir=$BackupDir; dataDir=$DataDir}
    if ($InstallDir.Equals((Join-Path $base 'bin'),[StringComparison]::OrdinalIgnoreCase) -and
        $ConfigDir.Equals((Join-Path $base 'config'),[StringComparison]::OrdinalIgnoreCase) -and
        $DataDir.Equals((Join-Path $base 'data'),[StringComparison]::OrdinalIgnoreCase)) {
        $installationRecord.rootDir = $RootDir
    }
    Write-UTF8 $metadata ($installationRecord | ConvertTo-Json)
    if ($enrollmentPlan -eq 'switch') {
        $switchToken = $env:TRANSFER_JOIN_TOKEN
        $env:OSS_TRANSFER_JOIN_TOKEN = $switchToken
        $switchStarted = $true
        Write-Host (Get-InstallText 'Joining the new Master...' '正在加入新集群...')
        $archive = Invoke-Enrollment $candidate @('--config',$config,'--master-url',$MasterUrl,'--switch-master')
        Write-Host ((Get-InstallText 'Previous Agent data: {0}' '原 Agent 数据：{0}') -f $archive)
        foreach ($suffix in @('.cluster.json','.local-auth.json')) {
            if (Test-Path -LiteralPath ($CliPath+$suffix)) { Remove-InstalledFile ($CliPath+$suffix) }
        }
    } elseif ($enrollmentRequested) {
        if ($existing -or $AdoptConfig) { Write-Host (Get-InstallText 'Rejoining this Agent to the cluster...' '正在将本机 Agent 重新加入集群...') }
        $env:OSS_TRANSFER_JOIN_TOKEN = $env:TRANSFER_JOIN_TOKEN
        # Join may have reached the Master even if its response is lost. Keep the
        # new or pending identity if any later installation step needs rollback.
        $enrollmentAttempted = $enrollmentPlan -ne 'current'
        $joinArgs = @('--config',$config,'--master-url',$MasterUrl)
        if ($enrollmentPlan -in @('current','rejoin')) { $joinArgs += @('--reconnect-master',$enrollmentPlan) }
        else { $joinArgs += '--enroll-only' }
        Invoke-Enrollment $binary $joinArgs | Out-Null
        $enrollmentJoined = $true
    }
    Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    $command = '"'+$binary+'" --config "'+$config+'"'
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        $result = Invoke-CimMethod -InputObject (Service-Record) -MethodName Change -Arguments @{PathName=$command}
        if ($result.ReturnValue -ne 0) { throw 'Could not update the service command.' }
    } else { New-Service -Name $ServiceName -BinaryPathName $command -DisplayName "OSS Transfer $Role" -StartupType Automatic | Out-Null }
    Prepare-Start
    Write-Host ((Get-InstallText 'Starting {0}...' '正在启动 {0}...') -f $ServiceName)
    Start-Service -Name $ServiceName
    Wait-Ready
    Publish-MasterPackages
    Finish-AgentMaintenance
    Show-InstallationSummary
    if (-not ($Role -eq 'master' -and $WithAgent)) { Show-InitialCredentials }
    if ($autoAdopt -and (Test-Path -LiteralPath $retainedVersion)) {
        try { Remove-InstalledFile $retainedVersion } catch { Write-Warning "Kept $retainedVersion" }
    }
    $installationSucceeded = $true
} catch {
    $failure = $_
    # Preserve the Win32 cause before rollback deletes a failed first service.
    # Diagnostic access must never replace the original installation exception.
    try {
        $cause = $failure.Exception
        while ($cause) {
            $native = $cause.PSObject.Properties['NativeErrorCode']
            $code = if ($native) { $native.Value } else { $cause.HResult }
            Write-Warning ("Installation error: {0}; code: {1}; {2}" -f $cause.GetType().FullName,$code,$cause.Message)
            $cause = $cause.InnerException
        }
    } catch { Write-Warning 'Could not inspect the original exception.' }
    if ($changed) {
        try {
            $failedService = Service-Record
            if ($failedService) {
                Write-Warning ("Service state: {0}; Windows exit code: {1}; service exit code: {2}" -f $failedService.State,$failedService.ExitCode,$failedService.ServiceSpecificExitCode)
                Write-Warning ("Service account: {0}; command: {1}" -f $failedService.StartName,$failedService.PathName)
            }
        } catch { Write-Warning 'Could not read the failed service record.' }
        Write-Warning (Get-InstallText 'Installation failed; restoring the previous installation.' '安装失败，正在恢复原有安装。')
        try {
            Stop-OwnedService
            if ($switchStarted) {
                $env:OSS_TRANSFER_JOIN_TOKEN = $switchToken
                Invoke-Native $candidate @('--config',$config,'--master-url',$MasterUrl,'--rollback-master-switch') | Out-Null
                Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
                Write-Host (Get-InstallText 'Previous Agent data restored. Generate a fresh command if the invitation was used.' '已恢复原 Agent 数据。邀请已使用时，请从新 Master 重新生成加入指令。')
            }
            if ($cliChanged) {
                if ($hadCli) { Copy-Item -LiteralPath (Join-Path $backup 'cli.exe') -Destination $CliPath -Force }
                else { Remove-Item -LiteralPath $CliPath -Force }
                Restore-CLIConnections
            }
            if ($existing) {
                if ($hadDatabaseBackup -and -not $enrollmentAttempted) { Invoke-Native $candidate @('--config',(Join-Path $backup 'service.json'),'--restore-state',(Join-Path $backup 'database')) | Out-Null }
                if ($hadBinary) { Copy-Item -LiteralPath (Join-Path $backup 'binary.exe') -Destination $binary -Force }
                else { Remove-Item -LiteralPath $binary -Force -ErrorAction SilentlyContinue }
                Copy-Item -LiteralPath (Join-Path $backup 'service.json') -Destination $config -Force
                Copy-Item -LiteralPath (Join-Path $backup 'install.json') -Destination $metadata -Force
                if ($oldService) {
                    $result = Invoke-CimMethod -InputObject (Service-Record) -MethodName Change -Arguments @{PathName=$oldService.PathName}
                    if ($result.ReturnValue -ne 0) { throw 'Could not restore the service command.' }
                } else {
                    $created = Service-Record
                    if ($created) { Invoke-CimMethod -InputObject $created -MethodName Delete | Out-Null }
                }
                if ($wasRunning) {
                    Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready
                    Finish-AgentMaintenance
                }
            } else {
                $created = Service-Record
                if ($created -and -not $oldService) { Invoke-CimMethod -InputObject $created -MethodName Delete | Out-Null }
                if ($AdoptConfig -and $hadDatabaseBackup -and -not $enrollmentAttempted) {
                    Invoke-Native $candidate @('--config',$freshConfig,'--restore-state',(Join-Path $backup 'database')) | Out-Null
                    Write-Warning "Restored the adopted database. Backup: $backup"
                }
                if ($autoAdopt) {
                    Copy-Item -LiteralPath (Join-Path $backup 'service.json') -Destination $config -Force
                    if ($hadBinary) { Copy-Item -LiteralPath (Join-Path $backup 'binary.exe') -Destination $binary -Force }
                    else { Remove-Item -LiteralPath $binary -Force -ErrorAction SilentlyContinue }
                    Remove-Item -LiteralPath $metadata -Force -ErrorAction SilentlyContinue
                    if ($wasRunning -and $hadBinary) { Prepare-Start; Start-Service -Name $ServiceName; Wait-Ready }
                }
                Write-Warning 'Installation failed. Existing files were retained for diagnosis.'
                Write-Warning ('Service log, if created: '+(Join-Path $DataDir 'logs\service.log'))
            }
        } catch { Write-Warning ('Rollback needs attention: '+$_.Exception.Message) }
    }
    # Only a join that never reached the Master is a connection problem.
    $joined = [bool](Get-Variable enrollmentJoined -ValueOnly -ErrorAction SilentlyContinue)
    if ($enrollmentAttempted -and -not $joined) {
        $joinReason = [string](Get-Variable enrollmentOutput -Scope Script -ValueOnly -ErrorAction SilentlyContinue)
        if ($joinReason -match 'HTTP 403') {
            Write-Warning (Get-InstallText 'The Master rejected the invitation: it is invalid, has expired (invitations are valid for 30 minutes) or was already used by another node. Generate a new join command for this host in Nodes > Add node and run it.' 'Master 拒绝了加入凭证：凭证无效、已过期（有效期 30 分钟）或已被其他节点使用。请在“执行节点 → 添加节点”中为这台主机重新生成加入命令后运行。')
        } elseif ($joinReason -match 'HTTP 409') {
            Write-Warning (Get-InstallText 'The Master rejected the join: this node, or another node with the same address, is already registered. A node that is still registered does not need to join again; to rejoin, remove the old node in Nodes first, then generate a new join command.' 'Master 拒绝了加入：此节点或同一地址的其他节点已注册。仍在册的节点无需重新加入；如需重新加入，请先在“执行节点”中移除旧节点，再重新生成加入命令。')
        } elseif ($joinReason -match 'dial tcp|no such host|connection refused|network is unreachable|i/o timeout|deadline exceeded|x509|certificate') {
            Write-Warning (Get-InstallText 'Agent data and enrollment state were retained; do not delete the Agent data. Check the connection to the Master, then run the same command again.' '已保留 Agent 数据和注册状态，不要删除 Agent 数据。请检查与 Master 的连接，然后重新运行同一条命令。')
        } else {
            Write-Warning (Get-InstallText 'Agent data and enrollment state were retained; do not delete the Agent data. Fix the problem above, then run the same command again; it retries with the same identity.' '已保留 Agent 数据和注册状态，不要删除 Agent 数据。请解决上述问题后重新运行同一条命令，将以同一身份重试。')
        }
    } elseif ($enrollmentAttempted) {
        Write-Warning (Get-InstallText 'The Agent joined the cluster; its data and identity were retained, do not delete them. Fix the problem above, then run the same command again.' 'Agent 已加入集群，数据和身份信息已保留，请勿删除。请解决上述问题后重新运行同一条命令。')
    }
    if ($backup) { Write-Warning "Temporary backup retained at $backup" -WarningAction Continue }
    throw $failure
} finally {
    # This finally block is outside the catch that restores the old database.
    Finish-TemporaryBackup
    Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

if ($installationSucceeded -and $Role -eq 'master' -and $WithAgent) {
    try {
        # The Master keeps running if the optional Agent step fails. Rerunning this
        # command reuses the existing Master and any enrolled Agent identity.
        $localMaster = Read-PublishedMasterOrigin $DataDir
        $agentRoot = Resolve-LocalAgentRoot $RootDir $rootExplicit $InstallDir (Join-Path $env:ProgramFiles 'OSS Transfer\master')
        $agentInstall = Join-Path $agentRoot 'agent\bin'
        $agentConfig = Join-Path $agentRoot 'agent\config\service.json'
        $agentData = Join-Path $agentRoot 'agent\data'
        if (-not $rootExplicit -and $agentRoot.Equals($RootDir,[StringComparison]::OrdinalIgnoreCase) -and -not (Test-Path -LiteralPath (Join-Path $agentInstall 'install.json'))) {
            $legacyAgent = Join-Path $env:ProgramFiles 'OSS Transfer\agent'
            if (Test-Path -LiteralPath (Join-Path $legacyAgent 'install.json')) { $agentInstall = $legacyAgent }
        }
        $agentMetadata = Join-Path $agentInstall 'install.json'
        $agentService = if ($ServiceName -eq 'OSSTransferMaster') { 'OSSTransferAgent' } else { $ServiceName+'-Agent' }
        if (Test-Path -LiteralPath $agentMetadata) {
            Assert-RegularFile $agentMetadata
            $agentRecord = Get-Content -LiteralPath $agentMetadata -Raw | ConvertFrom-Json
            if ($agentRecord.role -ne 'agent') { throw 'Existing local installation is not an Agent.' }
            $agentConfig = $agentRecord.config
            $agentService = $agentRecord.serviceName
        }
        $retainedAgent = Test-Path -LiteralPath $agentConfig
        if ($retainedAgent) {
            Assert-RegularFile $agentConfig
            $agentSettings = Get-Content -LiteralPath $agentConfig -Raw | ConvertFrom-Json
            $agentData = $agentSettings.dataDirectory
            $agentService = $agentSettings.serviceName
            $grantPath = Join-Path $agentData 'cli-local-auth.json'
            try {
                Assert-RegularFile $grantPath
                $grant = Get-Content -LiteralPath $grantPath -Raw | ConvertFrom-Json
                $membership = Get-LocalAgentMembership $localMaster $grant.token
                if (-not $membership.success -or $membership.user.username -notlike 'local:agent:*') { throw 'Agent identity not recognized.' }
            } catch { throw (Get-InstallText 'The existing local Agent could not be verified as a member of this Master. Its data was left unchanged. Run a new join command from Nodes > Add node, or use -WithoutAgent for a standalone Master.' '无法确认本机 Agent 属于此集群，已保留数据。请在“执行节点 → 添加节点”生成新命令并运行。仅安装 Master 请用 -WithoutAgent。') }
        }
        $agentArguments = @{Role='agent'; RootDir=$agentRoot; InstallDir=$agentInstall; ConfigDir=(Split-Path $agentConfig -Parent); DataDir=$agentData; ServiceName=$agentService; MasterUrl=$localMaster; Lang=$Lang; Yes=$true; StartupTimeout=$StartupTimeout}
        $cached = Join-Path $DataDir 'packages'
        if ((Test-Path -LiteralPath (Join-Path $cached "oss-transfer-windows-$arch.zip")) -and (Test-Path -LiteralPath (Join-Path $cached 'manifest.tsv'))) { $agentArguments.PackageDir = $cached }
        elseif ($PackageDir) { $agentArguments.PackageDir = $PackageDir }
        else { $agentArguments.ReleaseUrl = $ReleaseUrl }
        try {
            if (-not $retainedAgent) {
                $savedAuthToken = $env:OSS_TRANSFER_AUTH_TOKEN
                $savedNoProxy = $env:NO_PROXY
                try {
                    Remove-Item Env:OSS_TRANSFER_AUTH_TOKEN -ErrorAction SilentlyContinue
                    $env:NO_PROXY = '*'
                    $invitation = (Invoke-Native $CliPath @('--host',$localMaster,'--json','agent','invite','--label',$env:COMPUTERNAME,'--master-url',$localMaster) | Out-String) | ConvertFrom-Json
                } finally {
                    $env:NO_PROXY = $savedNoProxy
                    if ($savedAuthToken) { $env:OSS_TRANSFER_AUTH_TOKEN = $savedAuthToken }
                }
                if (-not $invitation.success -or -not $invitation.data.inviteToken) { throw 'Could not invite the local Agent.' }
                $env:TRANSFER_JOIN_TOKEN = $invitation.data.inviteToken
            }
            Write-Host (Get-InstallText 'Installing the local Agent...' '正在安装本机 Agent...')
            & $PSCommandPath @agentArguments
            Write-Host (Get-InstallText "`nMaster and local Agent installed successfully." "`nMaster 和本机 Agent 安装成功。") -ForegroundColor Green
        } finally { Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue }
    } finally {
        Show-MasterAccess
        Show-InitialCredentials
    }
}

} finally {
    if (-not $Uninstall) {
        Remove-Item Env:TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
        Remove-Item Env:OSS_TRANSFER_JOIN_TOKEN -ErrorAction SilentlyContinue
    }
    if ($sourceWork) { Remove-Item -LiteralPath $sourceWork -Recurse -Force -ErrorAction SilentlyContinue }
}
