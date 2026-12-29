# Installs the `jarvis` command on Windows.
#
# It downloads the latest release and checks it, or builds the source when there is no release and Go is
# installed. While the repository is private, it needs the GitHub CLI signed in (gh auth login).
#
#   $env:JARVIS_VERSION      a release such as v1.2.0, or `source` to build; the latest release by default
#   $env:JARVIS_INSTALL_DIR  where to put it; %LOCALAPPDATA%\Programs\jarvis by default
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $repo = 'gustavoz65/Jarvis-Agent'
    $version = if ($env:JARVIS_VERSION) { $env:JARVIS_VERSION } else { 'latest' }
    $dir = if ($env:JARVIS_INSTALL_DIR) { $env:JARVIS_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\jarvis' }
    $arch = if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64') { 'arm64' } else { 'amd64' }
    $work = Join-Path ([IO.Path]::GetTempPath()) ('jarvis-' + [Guid]::NewGuid())
    $bin = Join-Path $work 'bin'
    New-Item -ItemType Directory -Path $bin -Force | Out-Null

    function Test-Command($name) { [bool](Get-Command $name -CommandType Application -ErrorAction SilentlyContinue) }
    # Native programs report failure with their exit code, and may write to stderr when all is well.
    function Invoke-Quiet([scriptblock]$command) {
        $ErrorActionPreference = 'Continue'
        & $command 2>&1 | Out-Null
        return $LASTEXITCODE -eq 0
    }
    $signedIn = (Test-Command 'gh') -and (Invoke-Quiet { gh auth token })

    function Get-ReleaseFile($name) {
        $target = Join-Path $work $name
        if ($signedIn) {
            $tag = if ($version -eq 'latest') { @() } else { @($version) }
            if (Invoke-Quiet { gh release download @tag --repo $repo --pattern $name --dir $work }) { return $true }
        }
        $path = if ($version -eq 'latest') { "latest/download/$name" } else { "download/$version/$name" }
        try { Invoke-WebRequest -UseBasicParsing "https://github.com/$repo/releases/$path" -OutFile $target; return $true } catch { return $false }
    }

    function Install-Release {
        $file = "jarvis_windows_$arch.tar.gz"
        if ($version -eq 'source' -or -not (Get-ReleaseFile $file)) { return $false }
        if (-not (Get-ReleaseFile 'checksums.txt')) { throw 'jarvis: the release has no checksums; nothing was installed' }
        $line = Get-Content (Join-Path $work 'checksums.txt') | Where-Object { $_.EndsWith(" $file") }
        $hash = (Get-FileHash -Algorithm SHA256 (Join-Path $work $file)).Hash
        if (-not $line -or $line.Split(' ')[0] -ne $hash) { throw 'jarvis: the download does not match its checksum; nothing was installed' }
        tar -C $bin -xzf (Join-Path $work $file)
        return $LASTEXITCODE -eq 0
    }

    function Install-Source {
        if (-not (Test-Command 'go') -or -not (Test-Command 'git')) { return $false }
        Write-Host 'Building from the source; the first time takes a few minutes...'
        $src = Join-Path $work 'src'
        $login = if ($signedIn) { @('-c', 'credential.helper=', '-c', 'credential.helper=!gh auth git-credential') } else { @() }
        $env:GIT_TERMINAL_PROMPT = '0'
        if (-not (Invoke-Quiet { git @login clone --quiet --depth 1 "https://github.com/$repo.git" $src })) { return $false }
        Push-Location $src
        try {
            $commit = git rev-parse --short HEAD
            $env:CGO_ENABLED = '0'
            return Invoke-Quiet { go build -trimpath -o "$bin/" -ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$commit -X main.version=$commit" ./cmd/jarvis ./cmd/gateway }
        } finally { Pop-Location }
    }

    try {
        if (-not (Install-Release)) {
            if ($version -notin 'latest', 'source') { throw "jarvis: there is no release $version for windows/$arch, or it is not accessible" }
            if (-not (Install-Source)) {
                throw "jarvis: no release is accessible and the source could not be built.`n  The repository may be private: sign in with 'gh auth login'. To build, install Go (go.dev/dl) and Git."
            }
        }
        New-Item -ItemType Directory -Path $dir -Force | Out-Null
        $exe = Join-Path $dir 'jarvis.exe'
        if (Test-Path $exe) { # a running program cannot be replaced, but it can be renamed
            $old = "$exe.old"
            Remove-Item $old -Force -ErrorAction SilentlyContinue
            Move-Item $exe $old -Force
        }
        Copy-Item (Join-Path $bin 'jarvis.exe') $exe
        Write-Host "Installed $(& $exe version) in $exe"
        $path = [Environment]::GetEnvironmentVariable('Path', 'User')
        if (($path -split ';') -notcontains $dir) {
            [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) | Where-Object { $_ }) -join ';', 'User')
            Write-Host 'Added it to your PATH. Open a new terminal and type: jarvis'
        } else {
            Write-Host 'Type: jarvis'
        }
    } finally {
        Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}
