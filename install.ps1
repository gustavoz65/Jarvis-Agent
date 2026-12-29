# Installs the `jarvis` command on Windows.
#
# It downloads the latest release and checks it, or builds the source when there is no release and Go is
# installed. While the repository is private, it needs the GitHub CLI signed in (gh auth login).
#
#   $env:JARVIS_VERSION      a release such as v1.2.0, or `source` to build; the latest release by default
#   $env:JARVIS_INSTALL_DIR  where to put it; %LOCALAPPDATA%\Programs\jarvis by default
#
# Only ASCII here: Windows PowerShell 5.1 garbles the rest when the script comes through a pipe.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $repo = 'gustavoz65/Jarvis-Agent'
    $version = if ($env:JARVIS_VERSION) { $env:JARVIS_VERSION } else { 'latest' }
    $dir = if ($env:JARVIS_INSTALL_DIR) { $env:JARVIS_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\jarvis' }
    $arch = if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64') { 'arm64' } else { 'amd64' }
    $work = Join-Path ([IO.Path]::GetTempPath()) ('jarvis-' + [Guid]::NewGuid())
    $bin = Join-Path $work 'bin'
    $src = Join-Path $work 'src'
    New-Item -ItemType Directory -Path $bin -Force | Out-Null

    $portuguese = (Get-UICulture).TwoLetterISOLanguageName -eq 'pt'
    $live = -not [Console]::IsOutputRedirected
    $color = $live -and $Host.UI.SupportsVirtualTerminal -and -not $env:NO_COLOR
    $width = 100
    function Say($en, $pt) { if ($portuguese) { $pt } else { $en } }
    function Moss($text) { if ($color) { "$([char]27)[38;2;126;140;84m$text$([char]27)[0m" } else { $text } }
    function Show-Step($text, $done, $total, $clock) {
        if (-not $live) { return }
        $time = '{0}:{1:00}' -f [int][Math]::Floor($clock.Elapsed.TotalMinutes), $clock.Elapsed.Seconds
        if ($total -gt 0) {
            $part = [Math]::Min(1, $done / $total)
            $bar = ('#' * [int](24 * $part)).PadRight(24, '-')
            $state = "[$bar] {0,3}%  $time" -f [int](100 * $part)
        } else {
            $state = ('|', '/', '-', '\')[[int]($clock.ElapsedMilliseconds / 250) % 4] + "  $time"
        }
        Write-Host -NoNewline ("`r  $text  " + (Moss $state) + '    ')
    }
    function Complete-Step($text, $clock) {
        $line = "  $text  " + (Moss 'ok') + "  $([int]$clock.Elapsed.TotalSeconds)s"
        if ($live) { Write-Host ("`r" + ' ' * $width + "`r$line") } else { Write-Host $line }
    }

    # Watch-Program runs a program and shows that it is alive. Each line it prints goes to $line, which may
    # change the counters in $count. It returns whether the program succeeded, and keeps the last
    # lines in $log for when it did not.
    $log = New-Object Collections.Generic.List[string]
    function Watch-Program($text, $program, $arguments, $total = 0, $onLine = { $count.done++ }) {
        $info = New-Object Diagnostics.ProcessStartInfo $program, $arguments
        $info.UseShellExecute = $false
        $info.CreateNoWindow = $true
        $info.RedirectStandardOutput = $true
        $info.RedirectStandardError = $true
        $info.EnvironmentVariables['GIT_TERMINAL_PROMPT'] = '0'
        $info.EnvironmentVariables['CGO_ENABLED'] = '0'
        if (Test-Path $src) { $info.WorkingDirectory = $src }
        $log.Clear()
        $clock = [Diagnostics.Stopwatch]::StartNew()
        $process = [Diagnostics.Process]::Start($info)
        $streams = New-Object Collections.ArrayList
        foreach ($s in $process.StandardError, $process.StandardOutput) { [void]$streams.Add(@{ from = $s; next = $s.ReadLineAsync() }) }
        while ($streams.Count) {
            $i = [Threading.Tasks.Task]::WaitAny([Threading.Tasks.Task[]]@($streams | ForEach-Object { $_.next }), 250)
            if ($i -ge 0) {
                $line = $streams[$i].next.Result
                if ($null -eq $line) { $streams.RemoveAt($i); continue }
                $streams[$i].next = $streams[$i].from.ReadLineAsync()
                $log.Add($line)
                & $onLine
            }
            if ($i -lt 0 -or $clock.ElapsedMilliseconds - $count.drawn -gt 100) {
                $count.drawn = $clock.ElapsedMilliseconds
                Show-Step $text $count.done $total $clock
            }
        }
        $process.WaitForExit()
        if ($process.ExitCode -eq 0) { Complete-Step $text $clock; return $true }
        if ($live) { Write-Host ("`r" + ' ' * $width + "`r") -NoNewline }
        return $false
    }

    function Test-Command($name) { [bool](Get-Command $name -CommandType Application -ErrorAction SilentlyContinue) }
    # Native programs report failure with their exit code, and may write to stderr when all is well.
    function Invoke-Quiet([scriptblock]$command) {
        $ErrorActionPreference = 'Continue'
        & $command 2>&1 | Out-Null
        return $LASTEXITCODE -eq 0
    }
    $signedIn = (Test-Command 'gh') -and (Invoke-Quiet { gh auth token })

    function Get-ReleaseFile($name, $text) {
        $count = @{ done = 0; drawn = -1000 }
        $target = Join-Path $work $name
        $tag = if ($version -eq 'latest') { '' } else { $version }
        if ($signedIn -and (Watch-Program $text 'gh' "release download $tag --repo $repo --pattern $name --dir `"$work`"")) { return $true }
        $path = if ($version -eq 'latest') { "latest/download/$name" } else { "download/$version/$name" }
        try { Invoke-WebRequest -UseBasicParsing "https://github.com/$repo/releases/$path" -OutFile $target; return $true } catch { return $false }
    }

    function Install-Release {
        $file = "jarvis_windows_$arch.tar.gz"
        if ($version -eq 'source' -or -not (Get-ReleaseFile $file (Say 'Downloading Jarvis' 'Baixando o Jarvis'))) { return $false }
        if (-not (Get-ReleaseFile 'checksums.txt' (Say 'Checking the download' 'Conferindo o download'))) { throw 'jarvis: the release has no checksums; nothing was installed' }
        $line = Get-Content (Join-Path $work 'checksums.txt') | Where-Object { $_.EndsWith(" $file") }
        $hash = (Get-FileHash -Algorithm SHA256 (Join-Path $work $file)).Hash
        if (-not $line -or $line.Split(' ')[0] -ne $hash) { throw 'jarvis: the download does not match its checksum; nothing was installed' }
        tar -C $bin -xzf (Join-Path $work $file)
        return $LASTEXITCODE -eq 0
    }

    function Install-Source {
        if (-not (Test-Command 'go') -or -not (Test-Command 'git')) { return $false }
        Write-Host (Say '  No release is available, so this machine will compile it. The first time takes some minutes.' '  Sem uma release pronta, esta maquina vai compilar. A primeira vez leva alguns minutos.')
        $count = @{ done = 0; drawn = -1000 }
        $login = if ($signedIn) { '-c credential.helper= -c "credential.helper=!gh auth git-credential"' } else { '' }
        if (-not (Watch-Program (Say 'Downloading the project  ' 'Baixando o projeto    ') 'git' "$login clone --quiet --depth 1 https://github.com/$repo.git `"$src`"")) { return $false }
        $commit = git -C $src rev-parse --short HEAD
        # Listing the packages downloads the libraries, and says how many there are to compile.
        $packages = @{ total = 0 }
        $text = Say 'Downloading the libraries' 'Baixando as bibliotecas'
        if (-not (Watch-Program $text 'go' 'list -deps ./cmd/jarvis ./cmd/gateway' 0 { if ($line -notlike 'go: *') { $packages.total++ } })) { return $false }
        $count.done = 0; $count.drawn = -1000
        return Watch-Program (Say 'Compiling                ' 'Compilando             ') 'go' "build -v -trimpath -o `"$($bin.Replace('\', '/'))/`" -ldflags `"-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$commit -X main.version=$commit`" ./cmd/jarvis ./cmd/gateway" $packages.total
    }

    try {
        if ($live) { try { [Console]::CursorVisible = $false } catch { } } # it would jump along the progress
        Write-Host ''
        Write-Host ('  ' + (Moss 'JARVIS') + (Say '  installing' '  instalando'))
        if (-not (Install-Release)) {
            if ($version -notin 'latest', 'source') { throw "jarvis: there is no release $version for windows/$arch, or it is not accessible" }
            if (-not (Install-Source)) {
                $log | Select-Object -Last 15 | ForEach-Object { Write-Host "    $_" }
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
        Write-Host ('  ' + (Say 'Installed' 'Instalado:') + " $(& $exe version) " + (Say 'in' 'em') + " $exe")
        # For the next terminals, and for this one.
        $path = [Environment]::GetEnvironmentVariable('Path', 'User')
        if (($path -split ';') -notcontains $dir) {
            [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) | Where-Object { $_ }) -join ';', 'User')
        }
        if (($env:Path -split ';') -notcontains $dir) { $env:Path = "$env:Path;$dir" }
        Write-Host ''
        Write-Host ('  ' + (Say 'Now type: ' 'Agora digite: ') + (Moss 'jarvis'))
        Write-Host ''
    } finally {
        if ($live) { try { [Console]::CursorVisible = $true } catch { } }
        Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}
