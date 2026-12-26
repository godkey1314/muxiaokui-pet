[CmdletBinding()]
param(
    [switch]$SkipFrontend,
    [switch]$SkipCheck,
    [switch]$Bundle,
    [switch]$AllowEmptySeed,
    [string]$Version = "",
    [string]$Channel = "",
    [string]$UpdatePubKey = "",
    [string]$UpdatePrimaryUrl = "",
    [string]$UpdateFallbackUrl = ""
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$distDir = Join-Path $repoRoot "dist"
$frontendDir = Join-Path $repoRoot "frontend"
$backendDir = Join-Path $repoRoot "backend"
$playerDist = Join-Path $frontendDir "apps\player\dist"
$studioDist = Join-Path $frontendDir "apps\studio\dist"

Write-Host "==> [1/4] 准备构建目录并清理旧进程: $distDir" -ForegroundColor Cyan
$runningLocal = @(Get-Process -Name "muxiaokui-desktop","muxiaokui-studio","muxiaokui-server","沐小葵桌宠","沐小葵桌宠后台" -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and $_.Path.StartsWith($repoRoot, [System.StringComparison]::OrdinalIgnoreCase)
})
if ($runningLocal.Count -gt 0) {
    Write-Host "    检测到本仓库旧进程运行中，先优雅停止避免连到旧后端或文件占用..." -ForegroundColor Yellow
    foreach ($proc in $runningLocal) {
        try { Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue } catch {}
    }
    Start-Sleep -Milliseconds 600
}
$staleReg = Join-Path $repoRoot ".runtime\server.json"
if (Test-Path $staleReg) {
    Remove-Item -Path $staleReg -Force -ErrorAction SilentlyContinue
}
New-Item -ItemType Directory -Path $distDir -Force | Out-Null
foreach ($staleDir in @(
    (Join-Path $distDir "player-dist"),
    (Join-Path $distDir "studio-dist"),
    (Join-Path $distDir "data")
)) {
    if (Test-Path $staleDir) {
        Write-Host "    清理历史残留目录避免混淆: $staleDir" -ForegroundColor Yellow
        Remove-Item -Path $staleDir -Recurse -Force
    }
}

if (-not $SkipFrontend) {
    Write-Host "==> [2/4] 编译前端 Player 与 Studio 静态产物..." -ForegroundColor Cyan
    & pnpm --dir $frontendDir build
    if ($LASTEXITCODE -ne 0) {
        throw "前端构建失败（exit=$LASTEXITCODE）"
    }
} else {
    Write-Host "==> [2/4] 跳过前端编译（-SkipFrontend）" -ForegroundColor Yellow
}

foreach ($required in @(
    (Join-Path $playerDist "index.html"),
    (Join-Path $studioDist "index.html")
)) {
    if (-not (Test-Path $required)) {
        throw "缺少前端构建产物: $required（请勿传 -SkipFrontend 重新构建）"
    }
}

function Invoke-GitValue {
    param([string[]]$GitArgs)
    $prevPref = $ErrorActionPreference
    try {
        $ErrorActionPreference = "Continue"
        $out = & git -C $repoRoot @GitArgs 2>$null
        if ($LASTEXITCODE -eq 0 -and $null -ne $out) {
            return (($out | Select-Object -First 1).ToString()).Trim()
        }
    } catch {
    } finally {
        $ErrorActionPreference = $prevPref
    }
    return ""
}

$resolvedVersion = $Version.Trim()
if ([string]::IsNullOrWhiteSpace($resolvedVersion)) {
    $gitTag = Invoke-GitValue -GitArgs @("describe", "--tags", "--exact-match")
    $trimmedTag = if (-not [string]::IsNullOrWhiteSpace($gitTag)) { $gitTag.TrimStart("v", "V") } else { "" }
    if (-not [string]::IsNullOrWhiteSpace($trimmedTag)) {
        $resolvedVersion = $trimmedTag
    } else {
        $resolvedVersion = "0.1.0-dev"
    }
}
$resolvedChannel = $Channel.Trim()
if ([string]::IsNullOrWhiteSpace($resolvedChannel)) {
    $resolvedChannel = if ($Bundle) { "release" } else { "dev" }
}
if ($resolvedVersion -notmatch '^[A-Za-z0-9._+-]+$' -or $resolvedChannel -notmatch '^[A-Za-z0-9._+-]+$') {
    throw "无效的版本参数：-Version 与 -Channel 仅允许 [A-Za-z0-9._+-]（version='$resolvedVersion', channel='$resolvedChannel'）"
}
$resolvedCommit = Invoke-GitValue -GitArgs @("rev-parse", "--short=12", "HEAD")
if ([string]::IsNullOrWhiteSpace($resolvedCommit) -or $resolvedCommit -notmatch '^[A-Za-z0-9._-]+$') {
    $resolvedCommit = "unknown"
}
$resolvedBuildTime = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ")
$buildInfoPkg = "muxiaokui-companion/internal/buildinfo"
$versionLdflags = "-X $buildInfoPkg.version=$resolvedVersion -X $buildInfoPkg.commit=$resolvedCommit -X $buildInfoPkg.buildTime=$resolvedBuildTime -X $buildInfoPkg.channel=$resolvedChannel"

$resolvedPubKey = $UpdatePubKey.Trim()
if ([string]::IsNullOrWhiteSpace($resolvedPubKey) -and -not [string]::IsNullOrWhiteSpace($env:MUXIAOKUI_UPDATE_PUBKEY)) {
    $resolvedPubKey = $env:MUXIAOKUI_UPDATE_PUBKEY.Trim()
}
if (-not [string]::IsNullOrWhiteSpace($resolvedPubKey)) {
    try {
        $pubBytes = [Convert]::FromBase64String($resolvedPubKey)
    } catch {
        throw "无效的 -UpdatePubKey：必须是合法 Base64 编码的 32 字节 Ed25519 公钥"
    }
    if ($pubBytes.Length -ne 32 -or $resolvedPubKey -notmatch '^[A-Za-z0-9+/=]+$') {
        throw "无效的 -UpdatePubKey：解码长度必须为 32 字节（当前 $($pubBytes.Length) 字节）"
    }
    $versionLdflags += " -X $buildInfoPkg.updatePubKey=$resolvedPubKey"
}
function Assert-BuildUpdateUrl {
    param(
        [string]$RawUrl,
        [string]$ParamName
    )
    $trimmed = $RawUrl.Trim()
    if ($trimmed -match '[\s"''`\\]' -or $trimmed -match '[\x00-\x1f\x7f]') {
        throw "无效的 ${ParamName}：禁止包含空白、引号、反斜杠或控制字符"
    }
    $uri = $null
    if (-not [System.Uri]::TryCreate($trimmed, [System.UriKind]::Absolute, [ref]$uri)) {
        throw "无效的 ${ParamName}：不是合法的绝对 URL"
    }
    if ($uri.Scheme -ne "https") {
        throw "无效的 ${ParamName}：必须使用 https:// 协议"
    }
    if (-not [string]::IsNullOrEmpty($uri.UserInfo)) {
        throw "无效的 ${ParamName}：禁止包含内嵌账号密码"
    }
    $hostName = $uri.DnsSafeHost.ToLowerInvariant().TrimEnd('.')
    if ([string]::IsNullOrWhiteSpace($hostName) -or
        $hostName -eq "localhost" -or $hostName.EndsWith(".localhost") -or
        $hostName -eq "example.com" -or $hostName.EndsWith(".example.com") -or
        $hostName -eq "metadata.google.internal" -or $hostName -eq "metadata.goog") {
        throw "无效的 ${ParamName}：禁止使用占位域名、本机或元数据地址 '$hostName'"
    }
    $ipObj = $null
    if ([System.Net.IPAddress]::TryParse($hostName, [ref]$ipObj)) {
        if ($ipObj.IsIPv4MappedToIPv6) {
            $ipObj = $ipObj.MapToIPv4()
        }
        $bytes = $ipObj.GetAddressBytes()
        $isPrivateOrLocal = [System.Net.IPAddress]::IsLoopback($ipObj) -or
            $ipObj.Equals([System.Net.IPAddress]::Any) -or
            $ipObj.Equals([System.Net.IPAddress]::IPv6Any) -or
            $ipObj.IsIPv6LinkLocal -or
            $ipObj.IsIPv6SiteLocal -or
            $ipObj.IsIPv6Multicast -or
            ($bytes.Length -eq 16 -and ($bytes[0] -band 0xfe) -eq 0xfc) -or
            ($bytes.Length -eq 4 -and (
                $bytes[0] -eq 0 -or
                $bytes[0] -eq 10 -or
                ($bytes[0] -eq 100 -and $bytes[1] -ge 64 -and $bytes[1] -le 127) -or
                ($bytes[0] -eq 172 -and $bytes[1] -ge 16 -and $bytes[1] -le 31) -or
                ($bytes[0] -eq 192 -and $bytes[1] -eq 168) -or
                ($bytes[0] -eq 169 -and $bytes[1] -eq 254) -or
                $bytes[0] -ge 224
            ))
        if ($isPrivateOrLocal) {
            throw "无效的 ${ParamName}：禁止使用回环、私网或保留 IP '$hostName'"
        }
    }
    return $trimmed
}

foreach ($pair in @(
    @{ Name = "-UpdatePrimaryUrl"; Var = "updatePrimaryURL"; Val = $UpdatePrimaryUrl.Trim() },
    @{ Name = "-UpdateFallbackUrl"; Var = "updateFallbackURL"; Val = $UpdateFallbackUrl.Trim() }
)) {
    if ([string]::IsNullOrWhiteSpace($pair.Val)) { continue }
    $validUrl = Assert-BuildUpdateUrl -RawUrl $pair.Val -ParamName $pair.Name
    $versionLdflags += " -X $buildInfoPkg.$($pair.Var)=$validUrl"
}

Write-Host "==> [3/4] 编译 Go 后端与双端原生 Windows 桌面启动器（CGO_ENABLED=0, version=$resolvedVersion, commit=$resolvedCommit, channel=$resolvedChannel）..." -ForegroundColor Cyan
$serverExe = Join-Path $distDir "muxiaokui-server.exe"
$desktopExe = Join-Path $distDir "muxiaokui-desktop.exe"
$studioExe = Join-Path $distDir "muxiaokui-studio.exe"

$prevCgo = $env:CGO_ENABLED
$prevGoos = $env:GOOS
try {
    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"

    & go -C $backendDir build -trimpath -ldflags $versionLdflags -o $serverExe .\cmd\server
    if ($LASTEXITCODE -ne 0) { throw "编译 muxiaokui-server.exe 失败" }

    & go -C $backendDir build -trimpath -ldflags "-H=windowsgui $versionLdflags" -o $desktopExe .\cmd\desktop
    if ($LASTEXITCODE -ne 0) { throw "编译 muxiaokui-desktop.exe 失败" }

    & go -C $backendDir build -trimpath -ldflags "-H=windowsgui $versionLdflags" -o $studioExe .\cmd\studio
    if ($LASTEXITCODE -ne 0) { throw "编译 muxiaokui-studio.exe 失败" }
} finally {
    if ($null -eq $prevCgo) { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $prevCgo }
    if ($null -eq $prevGoos) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $prevGoos }
}

function Copy-VoiceSidecarAssets {
    param([string]$TargetRoot)
    $sidecarSrc = Join-Path $repoRoot "sidecars\voice"
    $sidecarDst = Join-Path $TargetRoot "sidecars\voice"
    New-Item -ItemType Directory -Path $sidecarDst -Force | Out-Null
    foreach ($file in @("server.py", "pyproject.toml", "requirements-base.txt", "requirements-stt.txt", "requirements-tts.txt")) {
        $srcFile = Join-Path $sidecarSrc $file
        if (-not (Test-Path $srcFile)) {
            throw "缺少语音 Sidecar 必需文件: $srcFile"
        }
        Copy-Item $srcFile (Join-Path $sidecarDst $file) -Force
    }

    $pkgSrc = Join-Path $sidecarSrc "voice_sidecar"
    $requiredModules = @(
        "__init__.py",
        "constants.py",
        "security.py",
        "audio_dsp.py",
        "stt_turn.py",
        "tts_config.py",
        "prompt_cache.py",
        "tts_gate.py",
        "tts_loader.py",
        "tts_model_store.py",
        "stream_iterator.py",
        "tts_engine.py",
        "runtime.py"
    )
    foreach ($modName in $requiredModules) {
        $modPath = Join-Path $pkgSrc $modName
        if (-not (Test-Path -LiteralPath $modPath -PathType Leaf)) {
            throw "缺少语音 Sidecar 必需子模块: $modPath"
        }
    }
    $pkgSrcFull = (Resolve-Path -LiteralPath $pkgSrc).Path.TrimEnd('\', '/')
    $pkgSrcPrefix = $pkgSrcFull + [System.IO.Path]::DirectorySeparatorChar
    $pkgDst = Join-Path $sidecarDst "voice_sidecar"
    New-Item -ItemType Directory -Path $pkgDst -Force | Out-Null
    $pyModules = @(Get-ChildItem -LiteralPath $pkgSrcFull -Filter "*.py" -File -Recurse | Where-Object {
        $_.Name -notlike "test_*" -and $_.FullName -notmatch '[\\/]__pycache__[\\/]'
    })
    foreach ($mod in $pyModules) {
        if (-not $mod.FullName.StartsWith($pkgSrcPrefix, [System.StringComparison]::OrdinalIgnoreCase)) {
            throw "语音 Sidecar 子包路径越界: $($mod.FullName)"
        }
        $rel = $mod.FullName.Substring($pkgSrcPrefix.Length)
        $dstFile = Join-Path $pkgDst $rel
        $dstParent = Split-Path -Path $dstFile -Parent
        if (-not (Test-Path -LiteralPath $dstParent -PathType Container)) {
            New-Item -ItemType Directory -Path $dstParent -Force | Out-Null
        }
        Copy-Item -LiteralPath $mod.FullName -Destination $dstFile -Force
    }
}

function Invoke-IsolatedRuntimeCheck {
    param(
        [string]$ExePath,
        [string]$Label,
        [string]$LogHint
    )
    $clearKeys = @(
        "MUXIAOKUI_DESKTOP_URL",
        "MUXIAOKUI_STUDIO_URL",
        "MUXIAOKUI_BASE_DIR",
        "MUXIAOKUI_SERVER_BIN",
        "MUXIAOKUI_STANDALONE",
        "PLAYER_DIST_DIR",
        "STUDIO_DIST_DIR",
        "DATA_DIR",
        "RUNTIME_DIR",
        "DSH_HOME",
        "MODELS_DIR",
        "PACKS_DIR",
        "LIVE2D_DIR",
        "PET_ASSETS_DIR",
        "MINIGAMES_DIR",
        "DEFAULTS_DIR",
        "ENABLE_STUDIO",
        "MUXIAOKUI_LEASE_MODE",
        "MUXIAOKUI_LEASE_GRACE"
    )
    $saved = @{}
    foreach ($k in $clearKeys) {
        $saved[$k] = [Environment]::GetEnvironmentVariable($k, "Process")
        [Environment]::SetEnvironmentVariable($k, $null, "Process")
    }
    try {
        $proc = Start-Process -FilePath $ExePath -ArgumentList "--check-runtime" -Wait -PassThru
        if ($proc.ExitCode -ne 0) {
            throw "$Label 自检失败（exit=$($proc.ExitCode)），请查看 $LogHint"
        }
    } finally {
        foreach ($k in $clearKeys) {
            [Environment]::SetEnvironmentVariable($k, $saved[$k], "Process")
        }
    }
}

if ($Bundle) {
    Write-Host "==> 组装大众绿色发行包（dist/studio-app）..." -ForegroundColor Cyan
    $stalePlayerApp = Join-Path $distDir "player-app"
    if (Test-Path $stalePlayerApp) {
        Remove-Item -Path $stalePlayerApp -Recurse -Force
    }
    $studioApp = Join-Path $distDir "studio-app"
    $studioInternal = Join-Path $studioApp "app"
    $studioDefaults = Join-Path $studioApp "defaults"
    $seedZipPath = Join-Path $studioDefaults "default-bundle.zip"
    $petLauncherName = "沐小葵桌宠.exe"
    $studioLauncherName = "沐小葵桌宠后台.exe"

    if (Test-Path $studioApp) {
        Remove-Item -Path $studioApp -Recurse -Force
    }
    New-Item -ItemType Directory -Path $studioApp -Force | Out-Null

    # 大众完整发行包（dist/studio-app）：根目录仅暴露两个中文防呆入口与《使用说明.txt》，服务端与静态资源收敛在 app/ 下
    New-Item -ItemType Directory -Path $studioInternal -Force | Out-Null
    New-Item -ItemType Directory -Path $studioDefaults -Force | Out-Null
    Copy-Item $desktopExe (Join-Path $studioApp $petLauncherName)
    Copy-Item $studioExe (Join-Path $studioApp $studioLauncherName)
    Copy-Item $serverExe (Join-Path $studioInternal "muxiaokui-server.exe")
    Copy-Item $studioDist (Join-Path $studioInternal "studio-dist") -Recurse
    Copy-Item $playerDist (Join-Path $studioInternal "player-dist") -Recurse
    Copy-VoiceSidecarAssets -TargetRoot $studioInternal

    # 固定出厂默认母包：直接拷贝项目根目录 defaults\default-bundle.zip；开源纯净版可传 -AllowEmptySeed 跳过
    $hasBundleSeed = $false
    $repoSeedZip = Join-Path $repoRoot "defaults\default-bundle.zip"
    if (Test-Path -LiteralPath $repoSeedZip -PathType Leaf) {
        $seedSize = (Get-Item -LiteralPath $repoSeedZip).Length
        if ($seedSize -le 0) {
            throw "出厂默认母包为空文件: $repoSeedZip"
        }
        Write-Host "    复制固定出厂默认母包 ($seedSize 字节): $repoSeedZip -> $seedZipPath" -ForegroundColor Cyan
        Copy-Item -LiteralPath $repoSeedZip -Destination $seedZipPath -Force
        $hasBundleSeed = $true
    } elseif ($AllowEmptySeed) {
        Write-Host "    未检测到 defaults\default-bundle.zip，按 -AllowEmptySeed 构建纯净无内置角色版发行目录" -ForegroundColor Yellow
    } else {
        throw "缺少固定出厂默认母包: $repoSeedZip`n请先在后台导出角色包保存到该路径，或传入 -AllowEmptySeed 构建纯净无内置角色版。"
    }

    $usageDocSrc = Join-Path $repoRoot "doc\02-使用指南\发行包使用说明.txt"
    if (-not (Test-Path -LiteralPath $usageDocSrc -PathType Leaf)) {
        throw "缺少发行包使用说明: $usageDocSrc"
    }
    Copy-Item -LiteralPath $usageDocSrc -Destination (Join-Path $studioApp "使用说明.txt") -Force
}

if (-not $SkipCheck) {
    Write-Host "==> [4/4] 执行双端 --check-runtime 实机运行时自检..." -ForegroundColor Cyan
    Invoke-IsolatedRuntimeCheck -ExePath $desktopExe -Label "Live2D 陪伴端" -LogHint ".runtime/logs/desktop.log"
    Invoke-IsolatedRuntimeCheck -ExePath $studioExe -Label "Studio 管理端" -LogHint ".runtime/logs/studio.log"
    if ($Bundle) {
        Invoke-IsolatedRuntimeCheck -ExePath (Join-Path $distDir "studio-app\沐小葵桌宠.exe") -Label "大众发行包-桌宠入口" -LogHint "dist/studio-app/.runtime/logs/desktop.log"
        Invoke-IsolatedRuntimeCheck -ExePath (Join-Path $distDir "studio-app\沐小葵桌宠后台.exe") -Label "大众发行包-后台入口" -LogHint "dist/studio-app/.runtime/logs/studio.log"

        # 有预置母包时验证冷启动种子确实已在首次启动时自动展开至少一个有效 Live2D 模型目录
        if ($hasBundleSeed) {
            $seededLive2DRoot = Join-Path $distDir "studio-app\live2d"
            $seededModels = @(if (Test-Path -LiteralPath $seededLive2DRoot -PathType Container) { Get-ChildItem -LiteralPath $seededLive2DRoot -Directory })
            if ($seededModels.Count -eq 0) {
                throw "大众发行包冷启自检未展开任何 Live2D 模型目录，请检查 default-bundle.zip 种子逻辑"
            }
        }

        # 清理自检产生的临时状态，恢复 100% 干净冷启发行态（首次解压打开自动由 defaults/default-bundle.zip 初始化）
        foreach ($cleanTarget in @(
            (Join-Path $distDir "studio-app\.runtime"),
            (Join-Path $distDir "studio-app\.dsh-home"),
            (Join-Path $distDir "studio-app\data"),
            (Join-Path $distDir "studio-app\live2d"),
            (Join-Path $distDir "studio-app\pet-assets"),
            (Join-Path $distDir "studio-app\packs"),
            (Join-Path $distDir "studio-app\minigames")
        )) {
            if (Test-Path $cleanTarget) {
                Remove-Item -Path $cleanTarget -Recurse -Force
            }
        }
    }
    Write-Host "PASS: 双端 --check-runtime 实机自检全部通过！" -ForegroundColor Green
} else {
    Write-Host "==> [4/4] 跳过运行时自检（-SkipCheck）" -ForegroundColor Yellow
}

Write-Host ""
Write-Host "双端桌面启动包已就绪，可直接双击打开：" -ForegroundColor Green
Write-Host "  1) Live2D 陪伴端: $desktopExe"
Write-Host "  2) Studio 管理端: $studioExe"
if ($Bundle) {
    Write-Host "  3) 大众绿色发行目录（可直接打包分发/沙盒冷启）: $(Join-Path $distDir 'studio-app')"
    Write-Host "     - 桌宠入口: $(Join-Path $distDir 'studio-app\沐小葵桌宠.exe')"
    Write-Host "     - 后台入口: $(Join-Path $distDir 'studio-app\沐小葵桌宠后台.exe')"
}
