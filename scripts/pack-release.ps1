[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,
    [Parameter(Mandatory = $true)]
    [string]$BaseURL,
    [string[]]$MirrorBaseURLs = @(),
    [switch]$FlatLayout,
    [string]$Channel = "release",
    [string]$FallbackPageURL = "",
    [string]$MinCompatibleVersion = "",
    [string]$Changelog = "",
    [string]$ChangelogFile = "",
    [string]$SourceDir = "",
    [string]$OutputDir = "",
    [string]$IsccPath = "",
    [switch]$Sign,
    [switch]$BuildPortableZip,
    [switch]$BuildInstaller
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$cleanVersion = $Version.Trim().TrimStart("v", "V")
if ($cleanVersion -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[A-Za-z0-9.-]+)?$') {
    throw "无效的语义版本号: '$Version'（示例: 0.1.0 或 0.2.0-rc.1）"
}
$cleanChannel = $Channel.Trim()
if ([string]::IsNullOrWhiteSpace($cleanChannel) -or $cleanChannel -notmatch '^[A-Za-z0-9._+-]{1,32}$') {
    throw "无效的发布通道: '$Channel'"
}

function Assert-PublicHttpsUrl {
    param(
        [string]$RawUrl,
        [string]$ParamName
    )
    $trimmed = $RawUrl.Trim()
    $uri = $null
    if (-not [System.Uri]::TryCreate($trimmed, [System.UriKind]::Absolute, [ref]$uri)) {
        throw "参数 -$ParamName 不是合法 URL: '$RawUrl'"
    }
    if ($uri.Scheme -ne "https") {
        throw "参数 -$ParamName 必须使用 https:// 协议: '$RawUrl'"
    }
    if (-not [string]::IsNullOrEmpty($uri.UserInfo)) {
        throw "参数 -$ParamName 禁止包含内嵌账号密码"
    }
    $hostName = $uri.DnsSafeHost.ToLowerInvariant().TrimEnd('.')
    if ([string]::IsNullOrWhiteSpace($hostName) -or
        $hostName -eq "localhost" -or $hostName.EndsWith(".localhost") -or
        $hostName -eq "example.com" -or $hostName.EndsWith(".example.com") -or
        $hostName -eq "metadata.google.internal" -or $hostName -eq "metadata.goog") {
        throw "参数 -$ParamName 禁止使用占位域名、本机或元数据地址: '$hostName'"
    }
    $ipObj = $null
    if ([System.Net.IPAddress]::TryParse($hostName, [ref]$ipObj)) {
        $bytes = $ipObj.GetAddressBytes()
        $isPrivateOrLocal = [System.Net.IPAddress]::IsLoopback($ipObj) -or
            $ipObj.Equals([System.Net.IPAddress]::Any) -or
            $ipObj.Equals([System.Net.IPAddress]::IPv6Any) -or
            $ipObj.IsIPv6LinkLocal -or
            $ipObj.IsIPv6SiteLocal -or
            $ipObj.IsIPv6Multicast -or
            ($bytes.Length -eq 16 -and ($bytes[0] -band 0xfe) -eq 0xfc) -or
            ($bytes.Length -eq 4 -and (
                $bytes[0] -eq 10 -or
                ($bytes[0] -eq 100 -and $bytes[1] -ge 64 -and $bytes[1] -le 127) -or
                ($bytes[0] -eq 172 -and $bytes[1] -ge 16 -and $bytes[1] -le 31) -or
                ($bytes[0] -eq 192 -and $bytes[1] -eq 168) -or
                ($bytes[0] -eq 169 -and $bytes[1] -eq 254)
            ))
        if ($isPrivateOrLocal) {
            throw "参数 -$ParamName 禁止使用回环或内网 IP: '$hostName'"
        }
    }
    return $trimmed.TrimEnd('/')
}

function Extract-ChangelogSection {
    param(
        [string]$FilePath,
        [string]$TargetVersion
    )
    if (-not (Test-Path -LiteralPath $FilePath -PathType Leaf)) {
        throw "未找到更新日志文件: $FilePath"
    }
    $lines = Get-Content -LiteralPath $FilePath -Encoding UTF8
    $escaped = [Regex]::Escape($TargetVersion)
    $headerRegex = "^\s*##\s+\[?v?$escaped\]?(?:\s|$|\()"
    $capturing = $false
    $captured = New-Object System.Collections.Generic.List[string]
    foreach ($line in $lines) {
        if (-not $capturing) {
            if ($line -match $headerRegex) {
                $capturing = $true
            }
            continue
        }
        if ($line -match '^\s*##\s+') {
            break
        }
        $captured.Add($line)
    }
    if (-not $capturing) {
        throw "更新日志 $FilePath 中未找到 '## v$TargetVersion' 章节，请先补充该版本更新说明。"
    }
    $text = ($captured -join "`n").Trim()
    if ([string]::IsNullOrWhiteSpace($text)) {
        throw "更新日志 $FilePath 中 '## v$TargetVersion' 章节内容为空，请补充用户可见变更。"
    }
    return $text
}

$baseTrimmed = Assert-PublicHttpsUrl -RawUrl $BaseURL -ParamName "BaseURL"
$cleanMirrorBases = New-Object System.Collections.Generic.List[string]
foreach ($rawMirror in $MirrorBaseURLs) {
    if ([string]::IsNullOrWhiteSpace($rawMirror)) { continue }
    $validMirror = Assert-PublicHttpsUrl -RawUrl $rawMirror -ParamName "MirrorBaseURLs"
    if ($validMirror -ne $baseTrimmed -and -not $cleanMirrorBases.Contains($validMirror)) {
        $cleanMirrorBases.Add($validMirror)
    }
}
$cleanFallbackUrl = ""
if (-not [string]::IsNullOrWhiteSpace($FallbackPageURL)) {
    $cleanFallbackUrl = Assert-PublicHttpsUrl -RawUrl $FallbackPageURL -ParamName "FallbackPageURL"
}

$resolvedChangelog = $Changelog.Trim()
if ([string]::IsNullOrWhiteSpace($resolvedChangelog) -and -not [string]::IsNullOrWhiteSpace($ChangelogFile)) {
    $changelogAbs = if ([System.IO.Path]::IsPathRooted($ChangelogFile)) { $ChangelogFile } else { Join-Path $repoRoot $ChangelogFile }
    $resolvedChangelog = Extract-ChangelogSection -FilePath $changelogAbs -TargetVersion $cleanVersion
}

if ([string]::IsNullOrWhiteSpace($SourceDir)) {
    $SourceDir = Join-Path $repoRoot "dist\studio-app"
}
$SourceDir = (Resolve-Path -LiteralPath $SourceDir).Path

if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $repoRoot (Join-Path "dist\release" $cleanVersion)
}
New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null

$maxSplitPackageBytes = 25 * 1024 * 1024
$maxPatchArchiveBytes = 128 * 1024 * 1024
$maxExtractedBytes = 256 * 1024 * 1024
$maxArchiveFiles = 2000

function Get-FileSHA256Hex {
    param([string]$FilePath)
    return (Get-FileHash -LiteralPath $FilePath -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Assert-NoReparsePoint {
    param([System.IO.FileSystemInfo]$Item)
    if (($Item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
        throw "拒绝打包符号链接或联接点: $($Item.FullName)"
    }
}

function Get-SortedEntries {
    param(
        [string]$RootDir,
        [string[]]$RelTargets,
        [string[]]$OptionalRelTargets = @()
    )
    $entries = New-Object System.Collections.Generic.List[hashtable]
    $targets = @()
    foreach ($rel in $RelTargets) {
        $targets += @{ Rel = $rel; Required = $true }
    }
    foreach ($rel in $OptionalRelTargets) {
        $targets += @{ Rel = $rel; Required = $false }
    }
    foreach ($t in $targets) {
        $rel = $t.Rel
        $full = Join-Path $RootDir ($rel -replace '/', '\')
        if (-not (Test-Path -LiteralPath $full)) {
            if ($t.Required) {
                throw "缺少必选发行文件或目录: $full（请先执行 .\scripts\build-desktop.ps1 -Bundle -Version $cleanVersion）"
            }
            continue
        }
        $item = Get-Item -LiteralPath $full -Force
        Assert-NoReparsePoint -Item $item
        if ($item.PSIsContainer) {
            $prefix = $item.FullName.TrimEnd('\', '/') + [System.IO.Path]::DirectorySeparatorChar
            $children = @(Get-ChildItem -LiteralPath $item.FullName -Force -Recurse | Sort-Object FullName)
            foreach ($child in $children) {
                $subRel = $child.FullName.Substring($prefix.Length).Replace('\', '/')
                $entryName = ($rel.TrimEnd('/') + "/" + $subRel)
                if ($entryName -match '(^|/)(\.venv|\.venv-[^/]+|__pycache__)(/|$)') {
                    continue
                }
                Assert-NoReparsePoint -Item $child
                if (-not $child.PSIsContainer) {
                    $entries.Add(@{ EntryName = $entryName; FullPath = $child.FullName; Length = [int64]$child.Length })
                }
            }
        } else {
            $entries.Add(@{ EntryName = $rel.Replace('\', '/'); FullPath = $item.FullName; Length = [int64]$item.Length })
        }
    }
    return @($entries | Sort-Object { $_.EntryName })
}

function Get-DeterministicContentSHA256 {
    param([hashtable[]]$Entries)
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        foreach ($ent in $Entries) {
            $fileHash = Get-FileSHA256Hex -FilePath $ent.FullPath
            $lineBytes = [System.Text.Encoding]::UTF8.GetBytes("$($ent.EntryName)`t$fileHash`n")
            [void]$sha.TransformBlock($lineBytes, 0, $lineBytes.Length, $null, 0)
        }
        [void]$sha.TransformFinalBlock([byte[]]@(), 0, 0)
        return ([System.BitConverter]::ToString($sha.Hash) -replace '-', '').ToLowerInvariant()
    } finally {
        $sha.Dispose()
    }
}

function New-PosixZipFromEntries {
    param(
        [string]$ZipPath,
        [hashtable[]]$Entries,
        [hashtable]$ExtraTextFiles = @{}
    )
    if (Test-Path -LiteralPath $ZipPath) {
        Remove-Item -LiteralPath $ZipPath -Force
    }
    $fs = [System.IO.File]::Open($ZipPath, [System.IO.FileMode]::Create)
    try {
        $archive = New-Object System.IO.Compression.ZipArchive($fs, [System.IO.Compression.ZipArchiveMode]::Create, $false)
        try {
            foreach ($ent in $Entries) {
                $entryName = $ent.EntryName.Replace('\', '/')
                $zipEntry = $archive.CreateEntry($entryName, [System.IO.Compression.CompressionLevel]::Optimal)
                $inStream = [System.IO.File]::OpenRead($ent.FullPath)
                try {
                    $outStream = $zipEntry.Open()
                    try {
                        $inStream.CopyTo($outStream)
                    } finally {
                        $outStream.Dispose()
                    }
                } finally {
                    $inStream.Dispose()
                }
            }
            foreach ($key in ($ExtraTextFiles.Keys | Sort-Object)) {
                $zipEntry = $archive.CreateEntry($key.Replace('\', '/'), [System.IO.Compression.CompressionLevel]::Optimal)
                $bytes = [System.Text.Encoding]::UTF8.GetBytes($ExtraTextFiles[$key])
                $outStream = $zipEntry.Open()
                try {
                    $outStream.Write($bytes, 0, $bytes.Length)
                } finally {
                    $outStream.Dispose()
                }
            }
        } finally {
            $archive.Dispose()
        }
    } finally {
        $fs.Dispose()
    }
}

function Resolve-IsccExecutable {
    param([string]$ExplicitPath)
    if (-not [string]::IsNullOrWhiteSpace($ExplicitPath)) {
        if (-not (Test-Path -LiteralPath $ExplicitPath -PathType Leaf)) {
            throw "指定的 ISCC.exe 不存在: $ExplicitPath"
        }
        return (Resolve-Path -LiteralPath $ExplicitPath).Path
    }
    foreach ($cand in @(
        "C:\Program Files (x86)\Inno Setup 6\ISCC.exe",
        "C:\Program Files\Inno Setup 6\ISCC.exe"
    )) {
        if (Test-Path -LiteralPath $cand -PathType Leaf) {
            return $cand
        }
    }
    $cmd = Get-Command iscc -ErrorAction SilentlyContinue
    if ($cmd) {
        return $cmd.Source
    }
    throw "未找到 Inno Setup 编译器 ISCC.exe，请先安装 Inno Setup 6（如 choco install innosetup）或通过 -IsccPath 指定路径。"
}

Write-Host "==> 正在从 $SourceDir 生成发布产物 (v$cleanVersion)..." -ForegroundColor Cyan

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
if (-not [string]::IsNullOrWhiteSpace($resolvedChangelog)) {
    $notesPath = Join-Path $OutputDir "release-notes.md"
    [System.IO.File]::WriteAllText($notesPath, $resolvedChangelog + "`n", $utf8NoBom)
    Write-Host "    [OK] release-notes.md 已提取自更新日志" -ForegroundColor Green
}

$webEntries = Get-SortedEntries -RootDir $SourceDir -RelTargets @("app/player-dist", "app/studio-dist", "app/sidecars/voice", "使用说明.txt")
$serverEntries = Get-SortedEntries -RootDir $SourceDir -RelTargets @("app/muxiaokui-server.exe")
$launcherEntries = Get-SortedEntries -RootDir $SourceDir -RelTargets @("沐小葵桌宠.exe", "沐小葵桌宠后台.exe")

$pkgSpecs = @(
    @{ ID = "web"; Kind = "web"; FileName = "web.zip"; Entries = $webEntries },
    @{ ID = "server"; Kind = "server"; FileName = "server.zip"; Entries = $serverEntries },
    @{ ID = "launchers"; Kind = "launchers"; FileName = "launchers.zip"; Entries = $launcherEntries }
)

$manifestPackages = New-Object System.Collections.Generic.List[object]
$componentHashes = [ordered]@{}
$releaseAssets = New-Object System.Collections.Generic.List[string]

foreach ($spec in $pkgSpecs) {
    $zipPath = Join-Path $OutputDir $spec.FileName
    New-PosixZipFromEntries -ZipPath $zipPath -Entries $spec.Entries
    $size = (Get-Item -LiteralPath $zipPath).Length
    if ($size -gt $maxSplitPackageBytes) {
        throw "拆包 $($spec.FileName) 体积 $([Math]::Round($size / 1MB, 2)) MiB 超过 25 MiB 单包上限！"
    }
    $zipSha = Get-FileSHA256Hex -FilePath $zipPath
    $contentSha = Get-DeterministicContentSHA256 -Entries $spec.Entries
    $componentHashes[$spec.Kind] = $contentSha

    $pkgUrl = if ($FlatLayout) { "$baseTrimmed/$($spec.FileName)" } else { "$baseTrimmed/$cleanVersion/$($spec.FileName)" }
    $pkgUrls = New-Object System.Collections.Generic.List[string]
    $pkgUrls.Add($pkgUrl)
    foreach ($mb in $cleanMirrorBases) {
        $mirrorPkgUrl = if ($FlatLayout) { "$mb/$($spec.FileName)" } else { "$mb/$cleanVersion/$($spec.FileName)" }
        if (-not $pkgUrls.Contains($mirrorPkgUrl)) {
            $pkgUrls.Add($mirrorPkgUrl)
        }
    }
    $manifestPackages.Add([ordered]@{
        id            = $spec.ID
        kind          = $spec.Kind
        urls          = [string[]]@($pkgUrls.ToArray())
        sha256        = $zipSha
        sizeBytes     = $size
        contentSha256 = $contentSha
    })
    $releaseAssets.Add($zipPath)
    Write-Host ("    [OK] {0,-15} {1,6:N2} MiB  sha256={2}" -f $spec.FileName, ($size / 1MB), $zipSha.Substring(0, 12)) -ForegroundColor Green
}

$voiceReqHashes = [ordered]@{}
foreach ($pair in @(
    @{ Key = "base"; Rel = "app/sidecars/voice/requirements-base.txt" },
    @{ Key = "stt"; Rel = "app/sidecars/voice/requirements-stt.txt" },
    @{ Key = "tts"; Rel = "app/sidecars/voice/requirements-tts.txt" }
)) {
    $reqPath = Join-Path $SourceDir ($pair.Rel -replace '/', '\')
    if (Test-Path -LiteralPath $reqPath -PathType Leaf) {
        $voiceReqHashes[$pair.Key] = Get-FileSHA256Hex -FilePath $reqPath
    }
}

$patchMetaObj = [ordered]@{
    schemaVersion           = 1
    version                 = $cleanVersion
    channel                 = $cleanChannel
    changelog               = $resolvedChangelog
    voiceRequirementsSha256 = $voiceReqHashes
    componentHashes         = $componentHashes
}
$patchMetaJson = ($patchMetaObj | ConvertTo-Json -Depth 6) + "`n"
$allProgramEntries = @($webEntries + $serverEntries + $launcherEntries | Sort-Object { $_.EntryName })
$totalUnpackedBytes = [int64]0
foreach ($e in $allProgramEntries) {
    $totalUnpackedBytes += [int64]$e.Length
}
$totalPatchFiles = $allProgramEntries.Count + 1
if ($totalPatchFiles -gt $maxArchiveFiles) {
    throw "离线补丁包文件数 $totalPatchFiles 超过更新器上限 $maxArchiveFiles！"
}
if ($totalUnpackedBytes -gt $maxExtractedBytes) {
    throw "离线补丁包解压总体积 $([Math]::Round($totalUnpackedBytes / 1MB, 2)) MiB 超过更新器上限 256 MiB！"
}

$offlinePatchPath = Join-Path $OutputDir "muxiaokui-patch-$cleanVersion.mkupdate"
New-PosixZipFromEntries -ZipPath $offlinePatchPath -Entries $allProgramEntries -ExtraTextFiles @{ "update-manifest.json" = $patchMetaJson }
$patchSize = (Get-Item -LiteralPath $offlinePatchPath).Length
if ($patchSize -gt $maxPatchArchiveBytes) {
    throw "离线补丁包压缩体积 $([Math]::Round($patchSize / 1MB, 2)) MiB 超过更新器上限 128 MiB！"
}
$releaseAssets.Add($offlinePatchPath)
Write-Host ("    [OK] {0,-44} {1,6:N2} MiB (离线无损补丁)" -f (Split-Path $offlinePatchPath -Leaf), ($patchSize / 1MB)) -ForegroundColor Green

$manifestObj = [ordered]@{
    schemaVersion           = 1
    version                 = $cleanVersion
    channel                 = $cleanChannel
    publishedAt             = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ")
    changelog               = $resolvedChangelog
    voiceRequirementsSha256 = $voiceReqHashes
    packages                = $manifestPackages.ToArray()
}
if (-not [string]::IsNullOrWhiteSpace($MinCompatibleVersion)) {
    $manifestObj["minCompatibleVersion"] = $MinCompatibleVersion.Trim()
}
if (-not [string]::IsNullOrWhiteSpace($cleanFallbackUrl)) {
    $manifestObj["fallbackPageUrl"] = $cleanFallbackUrl
}

$manifestJson = ($manifestObj | ConvertTo-Json -Depth 8) + "`n"
$manifestPath = Join-Path $OutputDir "latest.json"
[System.IO.File]::WriteAllText($manifestPath, $manifestJson, $utf8NoBom)
$releaseAssets.Add($manifestPath)
Write-Host "    [OK] latest.json 已生成" -ForegroundColor Green

$hasPrivKey = -not [string]::IsNullOrWhiteSpace($env:MUXIAOKUI_UPDATE_PRIVKEY)
if ($Sign -or $hasPrivKey) {
    if (-not $hasPrivKey) {
        throw "已指定 -Sign，但未设置环境变量 MUXIAOKUI_UPDATE_PRIVKEY（可用 .\dist\muxiaokui-server.exe --gen-update-key 生成密钥对）"
    }
    $signerExe = Join-Path $SourceDir "app\muxiaokui-server.exe"
    if (-not (Test-Path -LiteralPath $signerExe -PathType Leaf)) {
        $signerExe = Join-Path $repoRoot "dist\muxiaokui-server.exe"
    }
    if (-not (Test-Path -LiteralPath $signerExe -PathType Leaf)) {
        throw "未找到签名程序 muxiaokui-server.exe，请先执行 build-desktop.ps1"
    }
    & $signerExe --sign-manifest $manifestPath
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath "$manifestPath.sig" -PathType Leaf)) {
        throw "生成 latest.json.sig 失败（exit=$LASTEXITCODE）"
    }
    $releaseAssets.Add("$manifestPath.sig")
    Write-Host "    [OK] latest.json.sig 已完成 Ed25519 签名" -ForegroundColor Green
} else {
    Write-Host "    [WARN] 未设置 MUXIAOKUI_UPDATE_PRIVKEY，未生成 latest.json.sig（客户端在线更新将拒绝未签名清单）" -ForegroundColor Yellow
}

if ($BuildPortableZip) {
    $portableEntries = Get-SortedEntries -RootDir $SourceDir `
        -RelTargets @("app/player-dist", "app/studio-dist", "app/sidecars/voice", "app/muxiaokui-server.exe", "沐小葵桌宠.exe", "沐小葵桌宠后台.exe", "使用说明.txt") `
        -OptionalRelTargets @("defaults")
    $portableZipPath = Join-Path $OutputDir "muxiaokui-pet-portable-$cleanVersion-windows-x64.zip"
    New-PosixZipFromEntries -ZipPath $portableZipPath -Entries $portableEntries
    $portableSize = (Get-Item -LiteralPath $portableZipPath).Length
    $releaseAssets.Add($portableZipPath)
    Write-Host ("    [OK] {0,-44} {1,6:N2} MiB (绿色便携包)" -f (Split-Path $portableZipPath -Leaf), ($portableSize / 1MB)) -ForegroundColor Green
}

if ($BuildInstaller) {
    $isccExe = Resolve-IsccExecutable -ExplicitPath $IsccPath
    $issPath = Join-Path $PSScriptRoot "installer.iss"
    if (-not (Test-Path -LiteralPath $issPath -PathType Leaf)) {
        throw "缺少 Inno Setup 安装脚本: $issPath"
    }
    $installerBase = "muxiaokui-pet-setup-$cleanVersion-windows-x64"
    $installerExe = Join-Path $OutputDir "$installerBase.exe"
    if (Test-Path -LiteralPath $installerExe) {
        Remove-Item -LiteralPath $installerExe -Force
    }
    & $isccExe "/Q" `
        "/DMyAppVersion=$cleanVersion" `
        "/DSourceDir=$SourceDir" `
        "/DOutputDir=$OutputDir" `
        "/DOutputBaseFilename=$installerBase" `
        $issPath
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $installerExe -PathType Leaf)) {
        throw "Inno Setup 编译一键安装包失败（exit=$LASTEXITCODE）"
    }
    $installerSize = (Get-Item -LiteralPath $installerExe).Length
    $releaseAssets.Add($installerExe)
    Write-Host ("    [OK] {0,-44} {1,6:N2} MiB (一键安装程序)" -f (Split-Path $installerExe -Leaf), ($installerSize / 1MB)) -ForegroundColor Green
}

$checksumLines = New-Object System.Collections.Generic.List[string]
foreach ($assetPath in ($releaseAssets | Sort-Object { Split-Path $_ -Leaf })) {
    $leaf = Split-Path $assetPath -Leaf
    $hash = Get-FileSHA256Hex -FilePath $assetPath
    $checksumLines.Add("$hash  $leaf")
}
$checksumPath = Join-Path $OutputDir "SHA256SUMS.txt"
[System.IO.File]::WriteAllText($checksumPath, ($checksumLines -join "`n") + "`n", $utf8NoBom)
Write-Host "    [OK] SHA256SUMS.txt 已生成" -ForegroundColor Green

Write-Host ""
Write-Host "发布产物已全部就绪：$OutputDir" -ForegroundColor Cyan
