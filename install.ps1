# install.ps1 - install Code Goblins.
#
# To use it, from any PowerShell window, with no clone and no Go:
#
#   irm https://github.com/fpresta0607/code-goblins/releases/latest/download/install.ps1 | iex
#
# runs this script as published with the latest release, the same install
# CodeGoblinsSetup.exe runs out of sight. In four steps it downloads that
# same release's goblins.exe and desktop app, checks them against the release's
# SHA256SUMS, lets goblins.exe set up the home with the app and the goblins command
# line together in its bin folder, on your PATH, this window included, and
# installs the tools, skills and hooks the fleet needs and Code Goblins in
# the Start menu and on the desktop, then opens the app. The home is the one already in use
# where GOBLINS_HOME names one, kept where it is, and otherwise
# %LOCALAPPDATA%\CodeGoblins. It asks nothing, prints only those steps and
# a line for anything to know, and keeps every detail in its log.
#
# Releases are code-signed from the first signed release on; earlier ones
# are not. The one-line install runs goblins.exe only when it matches the
# release's SHA256SUMS and, for a signed release, carries a valid signature
# from its publisher, and it shows no SmartScreen prompt. A goblins.exe saved
# from a browser gets SmartScreen's "Windows protected your PC" while it is
# unsigned or its certificate is still new, and Smart App Control, where it
# is on, blocks an unsigned one. "On a fresh PC" in docs/install.md says how
# to check the checksum by hand and what to do if Microsoft Defender flags
# it.
#
# To work on it, in a clone:
#
#   .\install.cmd -Dev
#
# builds goblins.exe and the desktop window goblins-window.exe from
# the clone and does everything else the one-line install does. A build from
# source is unsigned, and the install says so. install.cmd runs this script
# whatever PowerShell execution policy is set locally; one set by Group
# Policy still applies.
# Every step is idempotent and safe to rerun.

# The body runs in a scope of its own: the one-line install runs inside the
# caller's session, which keeps its own variables and preferences and must
# never be closed by an exit. So the script has no param block, which would
# bind in that session; the block reads the script's arguments itself.
& {
    $ErrorActionPreference = "Stop"

    # The install says what it is doing in a few plain lines, the same ones
    # whether it runs here or in the setup window, which reads them: a step
    # as it begins, what the step under way is doing, a note to read, and how
    # it ended. Every other detail goes to its log: the setup names the log
    # it keeps in CODE_GOBLINS_LOG, and otherwise the install keeps its own.
    $log = $env:CODE_GOBLINS_LOG
    if (-not $log) {
        $log = Join-Path ([IO.Path]::GetTempPath()) "CodeGoblinsInstall.log"
        Set-Content -LiteralPath $log -Value "Code Goblins install, $((Get-Date).ToString("u"))" -Encoding UTF8
    }
    # The steps a release's install says, which the setup window lists, in
    # their order; a clone's install builds its programs in place of the
    # first two.
    $releaseSteps = @("Download Code Goblins", "Check the download", "Install Code Goblins and its tools", "Open Code Goblins")
    $steps = $releaseSteps

    function Write-Detail([string]$Text) {
        Add-Content -LiteralPath $log -Value $Text -Encoding UTF8
    }
    function Write-Plain([string]$Text) {
        Write-Host $Text
        Write-Detail $Text
    }
    function Write-Step([string]$Title) {
        Write-Plain ("[{0}/{1}] {2}" -f ([array]::IndexOf($steps, $Title) + 1), $steps.Count, $Title)
    }
    function Write-Doing([string]$Text) {
        Write-Plain "      $Text"
    }
    function Write-Note([string]$Text) {
        Write-Plain "Note: $Text"
    }

    # Remove-Temporary removes $Path, a folder or file the install made in the
    # temp folder. A first try can find it still held: a virus scanner reads a
    # file it just saw, and Windows keeps a program for a moment after it ran.
    # So what is still there is kept for Complete-Removal, which tries again as
    # the install ends, when whatever held it has had the rest of the install
    # to let go. A removal never stops an install.
    $heldTemporaries = New-Object System.Collections.Generic.List[string]
    function Remove-Temporary([string]$Path) {
        Remove-Item -LiteralPath $Path -Recurse -Force -ErrorAction SilentlyContinue
        if (Test-Path -LiteralPath $Path) {
            Write-Detail "Still in use, so it is removed as the install ends: $Path"
            $heldTemporaries.Add($Path)
        }
    }

    # Complete-Removal tries again to remove what Remove-Temporary could not,
    # for up to ten seconds, and names in one line whatever is there even
    # then, so it can be deleted by hand.
    function Complete-Removal {
        $waited = [Diagnostics.Stopwatch]::StartNew()
        while ($true) {
            foreach ($path in @($heldTemporaries)) {
                Remove-Item -LiteralPath $path -Recurse -Force -ErrorAction SilentlyContinue
                if (-not (Test-Path -LiteralPath $path)) {
                    [void]$heldTemporaries.Remove($path)
                }
            }
            if ($heldTemporaries.Count -eq 0 -or $waited.Elapsed.TotalSeconds -ge 10) {
                break
            }
            [Threading.Thread]::Sleep(200)
        }
        if ($heldTemporaries.Count -gt 0) {
            Write-Note "The install could not remove its temporary files, which another program still holds. Delete them when you like: $($heldTemporaries -join ', ')"
        }
    }

    # A program run here writes everything it prints to the log, and the
    # notes goblins install has for the person to the screen too. Its exit code
    # is returned, and its last line kept for a failure to name; one that is
    # not there fails as a program that ran and failed does.
    $lastLine = @{ Text = "" }
    function Invoke-Logged([string]$Program, [string[]]$Arguments) {
        if (-not (Get-Command $Program -ErrorAction SilentlyContinue)) {
            $lastLine.Text = "$Program is not there"
            Write-Detail $lastLine.Text
            return 1
        }
        $ErrorActionPreference = "Continue"
        & $Program @Arguments 2>&1 | ForEach-Object {
            $line = "$_"
            Write-Detail $line
            if ($line.StartsWith("Note: ")) {
                Write-Host $line
            }
            if ($line.Trim()) {
                $lastLine.Text = $line.Trim()
            }
        }
        return $LASTEXITCODE
    }

    # Whatever stops the install is said in one sentence, the error's own,
    # with the log that holds the rest, never as PowerShell's error record.
    # Run as a file, as the setup and install.cmd run it, the install then
    # exits 1; run through Invoke-Expression, as the one-line install is, it
    # ends with LASTEXITCODE 1, as a program that failed leaves it, and leaves
    # the session it runs in open.
    trap {
        Write-Detail ($_ | Out-String)
        if ($dictation -and -not $dictation.HasExited) {
            $dictation.Kill()
        }
        Write-Plain "Failed: $($_.Exception.Message)"
        Complete-Removal
        Write-Plain "The full log is $log"
        if ($PSCommandPath) {
            exit 1
        }
        $global:LASTEXITCODE = 1
        return
    }

    # Get-UserEnvironment returns the user-scope variable $Name. Where
    # GOBLINS_USER_ENV_FILE is set it reads that file, which stands in for the
    # user-scope environment as it does for Add-UserPath and goblins install, so a
    # test's install never reads the machine's own user environment.
    function Get-UserEnvironment([string]$Name) {
        if (-not $env:GOBLINS_USER_ENV_FILE) {
            return [Environment]::GetEnvironmentVariable($Name, "User")
        }
        if (-not (Test-Path -LiteralPath $env:GOBLINS_USER_ENV_FILE)) {
            return $null
        }
        return (Get-Content -Raw -LiteralPath $env:GOBLINS_USER_ENV_FILE | ConvertFrom-Json).$Name
    }

    # The uninstall leaves the tools this install fetches, unless the person
    # chooses to remove them, and removes them only by this install's record
    # of what it fetched, never by a guess. So the places the tools keep
    # their own files are read before anything is installed, and a place
    # that was not there before the first install is the install's.
    $toolPlaces = @(
        (Join-Path $env:USERPROFILE ".claude"), (Join-Path $env:USERPROFILE ".claude.json"),
        (Join-Path $env:USERPROFILE ".codex"), (Join-Path $env:USERPROFILE ".pi"),
        (Join-Path $env:USERPROFILE ".agents"), (Join-Path $env:USERPROFILE ".no-mistakes"),
        (Join-Path $env:USERPROFILE ".local"), (Join-Path $env:USERPROFILE ".cache"),
        (Join-Path $env:LOCALAPPDATA "no-mistakes")
    )
    if ($env:APPDATA) {
        $toolPlaces += Join-Path $env:APPDATA "npm"
    }
    $placesBefore = @($toolPlaces | Where-Object { Test-Path -LiteralPath $_ })
    # no-mistakes keeps its home where the user's NM_HOME names it, such as
    # the home's Dev Drive, where goblins install places it, else in
    # ~\.no-mistakes. One that was there before is the person's, wherever it
    # moves to.
    $gateHomeBefore = Get-UserEnvironment "NM_HOME"
    $hadGateHome = (Test-Path -LiteralPath (Join-Path $env:USERPROFILE ".no-mistakes")) -or ($gateHomeBefore -and (Test-Path -LiteralPath $gateHomeBefore))
    $fetchedTools = New-Object System.Collections.Generic.List[object]
    $addedPath = New-Object System.Collections.Generic.List[string]
    $addedSkills = New-Object System.Collections.Generic.List[string]

    # -NoStartAtLogin keeps Windows from starting Code Goblins at login, and
    # -StartAtLogin turns that back on; with neither the home keeps the choice
    # it holds, on where it holds none. -DevDrive answers the setup's offer of
    # a Dev Drive with yes, so the board's first Command Center item sets one
    # up, and -NoDevDrive with no; with neither nothing is recorded.
    $Dev = $false
    $StartAtLogin = ""
    $DevDrive = ""
    $arguments = @($args[0])
    for ($i = 0; $i -lt $arguments.Count; $i++) {
        if ($arguments[$i] -eq "-Dev") {
            $Dev = $true
        }
        elseif ($arguments[$i] -eq "-StartAtLogin") {
            $StartAtLogin = "on"
        }
        elseif ($arguments[$i] -eq "-NoStartAtLogin") {
            $StartAtLogin = "off"
        }
        elseif ($arguments[$i] -eq "-DevDrive") {
            $DevDrive = "on"
        }
        elseif ($arguments[$i] -eq "-NoDevDrive") {
            $DevDrive = "off"
        }
        else {
            throw "Unknown argument '$($arguments[$i])'. In a clone of Code Goblins, run: .\install.cmd -Dev"
        }
    }

    $repo = "fpresta0607/code-goblins"

    # Windows PowerShell 5.1 may not offer TLS 1.2 unless asked, and its
    # progress bar slows every download to a crawl.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $ProgressPreference = "SilentlyContinue"

    # CODE_GOBLINS_RELEASE_BASE points the download at another copy of the
    # release assets, such as a CI build; the checksum check applies the same.
    # The copy of this script published with a release names that release
    # here in place of latest, so the script and goblins.exe are always one
    # release's.
    $releaseBase = "https://github.com/$repo/releases/latest/download"
    if ($env:CODE_GOBLINS_RELEASE_BASE) {
        $releaseBase = $env:CODE_GOBLINS_RELEASE_BASE.TrimEnd("/")
    }

    # The copy of this script published with a release names the release's
    # publisher here, and it installs only programs carrying a valid signature
    # from that publisher. A copy that names none, such as a clone's run
    # against a CI build, checks the release's SHA256SUMS alone and says so.
    $releasePublisher = ""

    # Read-ReleaseChecksum returns the SHA256 that $Sums, a release's checksum
    # file in the format sha256sum writes, lists for $Name, or "" when it
    # lists none.
    function Read-ReleaseChecksum([string]$Sums, [string]$Name) {
        $expected = ""
        foreach ($line in Get-Content -LiteralPath $Sums) {
            $fields = @($line.Trim() -split "\s+")
            if ($fields.Count -eq 2 -and $fields[1].TrimStart("*") -eq $Name) {
                $expected = $fields[0]
            }
        }
        return $expected
    }

    # Save-VerifiedRelease downloads the release's goblins.exe into $Folder, and
    # its desktop window and its hook program when the release's SHA256SUMS
    # lists them, keeping each
    # only when it matches its sum and, where this script names the release's
    # publisher, is validly signed by it. It returns $false when the release
    # cannot be downloaded at all, and throws on a mismatch before anything
    # downloaded is run; the caller then removes $Folder.
    function Save-VerifiedRelease([string]$Folder) {
        $sums = Join-Path $Folder "SHA256SUMS"
        $expected = @{}
        $names = @("goblins.exe")
        try {
            try {
                Write-Detail "Downloading goblins.exe from $releaseBase ..."
                Invoke-WebRequest -Uri "$releaseBase/SHA256SUMS" -OutFile $sums -UseBasicParsing
                if (Read-ReleaseChecksum $sums "goblins-window.exe") {
                    $names += "goblins-window.exe"
                }
                if (Read-ReleaseChecksum $sums "goblins-hook.exe") {
                    $names += "goblins-hook.exe"
                }
                foreach ($name in $names) {
                    $expected[$name] = Read-ReleaseChecksum $sums $name
                    Invoke-WebRequest -Uri "$releaseBase/$name" -OutFile (Join-Path $Folder "$name.download") -UseBasicParsing
                }
            }
            catch {
                Write-Detail "No release could be downloaded: $($_.Exception.Message)"
                return $false
            }
            Write-Step "Check the download"
            if (-not $releasePublisher) {
                Write-Detail "This copy of the install script names no publisher, so the download is checked against the release's SHA256SUMS only."
            }
            foreach ($name in $names) {
                Confirm-ReleaseFile (Join-Path $Folder "$name.download") $name $expected[$name] "nothing was installed"
            }
            return $true
        }
        finally {
            $leftovers = @($sums) + @($names | ForEach-Object { Join-Path $Folder "$_.download" })
            Remove-Item -LiteralPath $leftovers -Force -ErrorAction SilentlyContinue
        }
    }

    # Confirm-ReleaseFile keeps $Download, the release's $Name just downloaded,
    # as $Name beside it, once it matches $Expected, its sum in the release's
    # SHA256SUMS, and, where this script names the release's publisher, is
    # validly signed by it. Otherwise it throws, saying that $Outcome, before
    # anything downloaded is run.
    function Confirm-ReleaseFile([string]$Download, [string]$Name, [string]$Expected, [string]$Outcome) {
        $actual = (Get-FileHash -LiteralPath $Download -Algorithm SHA256).Hash
        if (-not $Expected -or $actual -ne $Expected) {
            # The hashes go on a line of their own: PowerShell 7 wraps a long
            # error across its error view.
            Write-Detail "SHA256 of the download: $actual; the release's SHA256SUMS lists: '$Expected'"
            throw "The downloaded $Name does not match the release's checksum, so $Outcome. Try again in a few minutes."
        }
        $signed = ""
        if ($releasePublisher) {
            $signature = Get-AuthenticodeSignature -LiteralPath $Download
            $signer = ""
            if ($signature.SignerCertificate) {
                $signer = $signature.SignerCertificate.GetNameInfo("SimpleName", $false)
            }
            if ($signature.Status -ne "Valid" -or $signer -ne $releasePublisher) {
                Write-Detail "Signature of the download: $($signature.Status), by '$signer'; the release is signed by '$releasePublisher'"
                throw "The downloaded $Name is not signed by $releasePublisher, so $Outcome. Try again in a few minutes."
            }
            $signed = " and its signature by $releasePublisher"
        }
        Move-Item -LiteralPath $Download -Destination (Join-Path (Split-Path -Parent $Download) $Name) -Force
        Write-Detail "Verified $Name against the release's SHA256SUMS ($actual)$signed."
    }

    # Install-Home runs goblins install from $Program, which picks the home itself:
    # the one already in use, kept where it is, or the per-user home, and
    # makes Windows start it at login unless that was turned off. Its report
    # goes to the log, and its notes to the screen.
    function Install-Home([string]$Program) {
        $installArguments = @("install")
        if ($StartAtLogin) {
            $installArguments += @("--start-at-login", $StartAtLogin)
        }
        if ($DevDrive) {
            $installArguments += @("--dev-drive", $DevDrive)
        }
        if ((Invoke-Logged $Program $installArguments) -ne 0) {
            throw "Code Goblins could not be set up: $($lastLine.Text -replace '^install: ', '')"
        }
    }

    # A clone is the folder this script sits in when it is a code-goblins
    # checkout; the one-line install has no such folder.
    $scriptFolder = ""
    if ($PSCommandPath) {
        $scriptFolder = Split-Path -Parent $PSCommandPath
    }
    $fromClone = $scriptFolder -and (Test-Path (Join-Path $scriptFolder "AGENTS.md")) -and (Test-Path (Join-Path $scriptFolder "cmd\goblins"))
    if ($fromClone -and -not $Dev) {
        throw "This is a clone of Code Goblins. To build it and make it your CEO home, run: .\install.cmd -Dev"
    }
    if ($Dev -and -not $fromClone) {
        throw "-Dev builds Code Goblins from a clone. Clone it, then run .\install.cmd -Dev in the clone."
    }

    # winget installs git and gh. An install that would need it and cannot
    # have it stops here, before anything is downloaded or changed, naming the
    # one fix to make.
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
        $needed = @("git", "gh" | Where-Object { -not (Get-Command $_ -ErrorAction SilentlyContinue) })
        if ($needed.Count -gt 0) {
            throw "This PC has no winget, which installs $($needed -join ' and ') for Code Goblins: install App Installer from the Microsoft Store (https://apps.microsoft.com/detail/9NBLGGH4NNS1), then try again."
        }
    }

    if ($Dev) {
        $steps = @("Build Code Goblins from this clone", "Install Code Goblins and its tools", "Open Code Goblins")
        if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
            throw "-Dev builds goblins.exe from this clone, which needs Go: install it with winget install -e --id GoLang.Go, then open a new terminal and run this again."
        }
        if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
            throw "-Dev builds the board goblins.exe embeds from this clone, which needs Node.js: install it with winget install -e --id OpenJS.NodeJS.LTS, then open a new terminal and run this again."
        }

        # A clone bootstrapped before the Lavish ruling still has the retired review
        # surface binary here, where nothing builds it and nothing ignores it any
        # more; left alone it sits untracked forever and can be committed by accident.
        $retiredSurface = Join-Path $scriptFolder "showcase-axi.exe"
        if (Test-Path $retiredSurface) {
            Remove-Item $retiredSurface -Force -ErrorAction SilentlyContinue
            if (Test-Path $retiredSurface) {
                Write-Detail "WARN     retired review-surface binary still present; delete $retiredSurface by hand"
            }
            else {
                Write-Detail "Removed the retired review-surface binary -> $retiredSurface"
            }
        }

        # The programs build to a folder of their own, and goblins install puts them
        # in the per-user home, as the one-line install does. The clone keeps
        # only what git ignores: the board npm builds, which goblins.exe embeds
        # from there, and frontend's node_modules.
        $build = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-build-" + [Guid]::NewGuid().ToString("N"))
        New-Item -ItemType Directory -Path $build | Out-Null
        try {
            Write-Step "Build Code Goblins from this clone"
            Write-Detail "Building the board, goblins.exe and the desktop window from $scriptFolder ..."
            $dest = Join-Path $build "goblins.exe"
            Push-Location -LiteralPath $scriptFolder
            try {
                # goblins.exe embeds the board npm builds from frontend, and without it
                # serves a page saying the board was not built.
                if ((Invoke-Logged "npm.cmd" @("--prefix", "frontend", "ci")) -ne 0) { throw "npm ci in frontend failed: $($lastLine.Text)" }
                if ((Invoke-Logged "npm.cmd" @("--prefix", "frontend", "run", "build")) -ne 0) { throw "npm run build in frontend failed: $($lastLine.Text)" }
                if ((Invoke-Logged "go" @("build", "-trimpath", "-o", $dest, "./cmd/goblins")) -ne 0) { throw "go build failed: $($lastLine.Text)" }
                # The hook program is the same goblins built as a program with no
                # console, which Windows starts with no console host of its own
                # for each of a goblin's hooks.
                if ((Invoke-Logged "go" @("build", "-trimpath", "-o", (Join-Path $build "goblins-hook.exe"), "-ldflags", "-H windowsgui", "./cmd/goblins")) -ne 0) { throw "go build of the hook program failed: $($lastLine.Text)" }
                # -H windowsgui: the window is a program with no console.
                # production: as a release builds it, with no developer tools and
                # no browser menu on a right click.
                if ((Invoke-Logged "go" @("build", "-trimpath", "-o", (Join-Path $build "goblins-window.exe"), "-ldflags", "-H windowsgui", "-tags", "production", "./cmd/goblins-window")) -ne 0) { throw "go build of the desktop window failed: $($lastLine.Text)" }
            }
            finally {
                Pop-Location
            }
            # Said plainly, because nothing else will: a build from source has no
            # publisher, though every release from v0.5.2 on is signed.
            Write-Detail "These programs are unsigned: they were built on this PC from this clone, while Code Goblins' releases from v0.5.2 on are signed by SIQstack LLC."
            Write-Detail "Windows runs a program built here without asking. A copy taken to another PC is unsigned there too: SmartScreen may show ""Windows protected your PC"" with an unknown publisher, where More info and then Run anyway starts it, and Smart App Control, where it is on, blocks it."

            # goblins install puts the window built beside it in the home.
            $deliveredWindow = $true
            Write-Step "Install Code Goblins and its tools"
            Install-Home $dest
        }
        finally {
            Remove-Temporary $build
        }
    }
    else {
        $download = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-" + [Guid]::NewGuid().ToString("N"))
        New-Item -ItemType Directory -Path $download | Out-Null
        try {
            $downloaded = Join-Path $download "goblins.exe"
            Write-Step "Download Code Goblins"
            if (-not (Save-VerifiedRelease $download)) {
                throw "Code Goblins could not be downloaded from $releaseBase. Check the internet connection, then try again."
            }
            # goblins install puts the window downloaded beside it in the home.
            $deliveredWindow = Test-Path -LiteralPath (Join-Path $download "goblins-window.exe")

            Write-Step "Install Code Goblins and its tools"
            Install-Home $downloaded
        }
        finally {
            Remove-Temporary $download
        }
    }
    # The home goblins install picked: the one already in use, wherever it is,
    # or the per-user home.
    $InstallDir = Get-UserEnvironment "GOBLINS_HOME"
    if (-not $InstallDir) {
        $InstallDir = Join-Path $env:LOCALAPPDATA "CodeGoblins"
    }
    # goblins install set both at user scope; this session needs them now.
    $env:GOBLINS_HOME = $InstallDir
    $env:Path = "$(Join-Path $InstallDir "bin");$env:Path"
    # goblins install names the gate's home at user scope when it put it on the
    # home's Dev Drive, and every no-mistakes this install runs gates there.
    # One this session names already wins, as it does for ceo.
    $gateHome = Get-UserEnvironment "NM_HOME"
    if ($gateHome -and -not $env:NM_HOME) {
        $env:NM_HOME = $gateHome
    }
    # What follows runs the build the home now holds.
    $dest = Join-Path $InstallDir "bin\goblins.exe"

    # From here on, native stderr (npm progress, installer notes, mklink) must
    # not abort the install. Real failures are detected explicitly via exit
    # codes and existence checks instead.
    $ErrorActionPreference = "Continue"

    # Dictation's speech engine and model, 483 MB the first time, need
    # nothing the tools below install, so the home's build downloads them
    # beside the tools, out of sight, and the install waits for it where it
    # once ran it, after them: on a GitHub runner on 2026-10-18 it took 76 s
    # of a fresh install's 298. What it prints goes to the log once it has
    # ended. It runs on the install's own console, as the install ran it
    # before, so an interrupt that ends the install ends it too.
    $dictation = $null
    try {
        $start = New-Object System.Diagnostics.ProcessStartInfo
        $start.FileName = $dest
        $start.Arguments = "dictation setup"
        $start.UseShellExecute = $false
        $start.RedirectStandardOutput = $true
        $start.RedirectStandardError = $true
        $dictation = [Diagnostics.Process]::Start($start)
        # Both streams are read as they come, so a full one never stops it.
        $dictationOutput = $dictation.StandardOutput.ReadToEndAsync()
        $dictationErrors = $dictation.StandardError.ReadToEndAsync()
    }
    catch {
        Write-Detail "Dictation's setup did not start: $($_.Exception.Message)"
    }


    # Add-UserPath puts $Folder on this session's PATH and on the user's, where
    # every new terminal finds it, and returns whether the user's PATH changed.
    # GOBLINS_USER_ENV_FILE, where set, names the JSON file that stands in for the
    # user-scope environment, as it does for goblins install. The user PATH keeps
    # its registry kind, as goblins install keeps it, so its %VARIABLE% entries
    # survive.
    function Add-UserPath([string]$Folder) {
        if (-not (@($env:Path -split ';') -contains $Folder)) {
            $env:Path = "$env:Path;$Folder"
        }
        if ($env:GOBLINS_USER_ENV_FILE) {
            $values = [ordered]@{}
            if (Test-Path -LiteralPath $env:GOBLINS_USER_ENV_FILE) {
                foreach ($property in (Get-Content -Raw -LiteralPath $env:GOBLINS_USER_ENV_FILE | ConvertFrom-Json).PSObject.Properties) {
                    $values[$property.Name] = $property.Value
                }
            }
            $entries = @([string]$values["Path"] -split ';' | Where-Object { $_ -ne "" })
            if ($entries -contains $Folder) {
                return $false
            }
            $addedPath.Add($Folder)
            $values["Path"] = ($entries + $Folder) -join ';'
            [IO.File]::WriteAllText($env:GOBLINS_USER_ENV_FILE, (ConvertTo-Json -InputObject $values))
            return $true
        }
        $environment = Get-Item -LiteralPath "HKCU:\Environment"
        $userPath = [string]$environment.GetValue("Path", "", "DoNotExpandEnvironmentNames")
        if (@($userPath -split ';') -contains $Folder) {
            return $false
        }
        $addedPath.Add($Folder)
        $kind = if ($null -ne $environment.GetValue("Path", $null)) { $environment.GetValueKind("Path") } else { "ExpandString" }
        Set-ItemProperty -LiteralPath "HKCU:\Environment" -Name Path -Value ((@($userPath -split ';' | Where-Object { $_ -ne "" }) + $Folder) -join ';') -Type $kind
        # WM_SETTINGCHANGE makes Explorer, and every window it opens after
        # this, see the new PATH before the next sign-in.
        if (-not ("CeoInstall.Win32" -as [type])) {
            Add-Type -Namespace CeoInstall -Name Win32 -MemberDefinition @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Auto)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
'@
        }
        $result = [UIntPtr]::Zero
        [void][CeoInstall.Win32]::SendMessageTimeout([IntPtr]0xffff, 0x1A, [UIntPtr]::Zero, 'Environment', 2, 5000, [ref]$result)
        return $true
    }

    # Save-Download saves $Uri to $OutFile. A download that fails, as one does
    # on a rate limit or a 503, is tried again after a wait, three attempts in
    # all.
    function Save-Download([string]$Uri, [string]$OutFile) {
        for ($attempt = 1; ; $attempt++) {
            try {
                Invoke-WebRequest -Uri $Uri -OutFile $OutFile -UseBasicParsing -ErrorAction Stop
                return
            }
            catch {
                if ($attempt -eq 3) {
                    throw "$Uri could not be downloaded after 3 attempts: $($_.Exception.Message)"
                }
                Write-Detail "Downloading $Uri failed: $($_.Exception.Message) Trying again in $(5 * $attempt) s ..."
                Start-Sleep -Seconds (5 * $attempt)
            }
        }
    }

    # no-mistakes gates every goblin's work, so the fleet runs the build
    # pinned here: the commit of the no-mistakes fork whose axi run takes a
    # gate's intent from a file and the launch selection every gate goblins
    # pipeline run starts gives it, with a reviewer and fixer pinned to their
    # role lanes and the release cooldown set for each agent and step of the
    # run (docs/pipeline.md), and the version that build reports.
    # Each release builds it from that commit with
    # tools\build-no-mistakes.ps1, signs it as it signs its own programs and
    # publishes it beside them, and the install takes it from there, so no
    # unsigned program reaches a machine and moving the pin moves every
    # machine the next release installs.
    $noMistakesVersion = "1.110.0-567-gc4383b9"
    $noMistakesRepository = "fpresta0607/no-mistakes"
    $noMistakesCommit = "c4383b9728110729aa387af1a4890d1d4ba9ad78"
    # Every package this install fetches from npm, the skills CLI among
    # them, is pinned to an exact version, so a release upstream reaches
    # users only when it is pinned here. On 2026-10-06 the skills CLI 1.7.1
    # moved pi's skills to another folder for every install the day it was
    # published. To bump one, read its release notes, change its version
    # here or in the tools below, and codex's or pi's in
    # internal/onboarding/installers.go as well, which a test holds to the
    # same, and let the install workflow, which runs on a pull request that
    # changes this file, prove it.
    $skillsCliVersion = "1.7.1"

    # The one no-mistakes the install manages and ever replaces, where
    # no-mistakes' own installer and its update put it.
    $noMistakesProgram = Join-Path $env:LOCALAPPDATA "no-mistakes\no-mistakes.exe"

    # Get-NoMistakesOrder orders a no-mistakes version as git describe names
    # a build: by its release, then by how many commits past it the build is,
    # so v1.88.0-20-g1234567 comes before v1.88.0-24-gbcbb444 and a release
    # before every build past it.
    function Get-NoMistakesOrder([string]$Version) {
        $parts = [regex]::Match($Version, '^(\d+\.\d+\.\d+)(-(\d+)-g[0-9a-f]+)?')
        $distance = if ($parts.Groups[3].Success) { $parts.Groups[3].Value } else { "0" }
        return [version]"$($parts.Groups[1].Value).$distance"
    }

    # Test-NoMistakes says what keeps $Program from gating the fleet's work
    # as the pinned build does, or "" when nothing does: it must run, its axi
    # run must take a gate's intent from a file and a launch selection, and a
    # version it reports must be no older than the pin's. A no-mistakes that
    # takes the intent only on its command line puts prose naming a shell
    # there, which Microsoft Defender detects as a lure, and one with no
    # launch selection refuses every gate of a task frozen at policy v6. A
    # build that reports no version of that shape, such as one built by hand,
    # is judged by what it does alone. Only stdout holds the version: stderr
    # may carry an update notice that names another.
    function Test-NoMistakes([string]$Program) {
        $said = & $Program --version 2>$null | Out-String
        if ($LASTEXITCODE -ne 0 -or $said -notmatch '(?m)^no-mistakes version ') {
            return "$Program did not run"
        }
        $version = ""
        if ($said -match '(?m)^no-mistakes version v(\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?)(\s|$)') {
            $version = $Matches[1]
        }
        if ($version -and (Get-NoMistakesOrder $version) -lt (Get-NoMistakesOrder $noMistakesVersion)) {
            return "$Program is v$version, older than the pinned v$noMistakesVersion"
        }
        $help = & $Program help axi run 2>$null | Out-String
        $missing = @("--intent-file", "--launch-assertion" | Where-Object { -not $help.Contains($_) })
        if ($missing.Count -gt 0) {
            return "no-mistakes $(if ($version) { "v$version " })at $Program has no $($missing -join ' and '), which the fleet's gate needs"
        }
        return ""
    }

    # Install-NoMistakes puts the pinned build in place as the managed copy:
    # the release's no-mistakes.exe, once it matches the release's SHA256SUMS
    # and its publisher's signature, or, in a clone, which has no release, the
    # pinned commit built by tools\build-no-mistakes.ps1. The copy it replaces
    # has its daemon stopped first; no-mistakes refuses that while a gate
    # runs, and that copy then stays as it is. It starts the daemon and checks
    # that what it put there gates as the fleet needs.
    function Install-NoMistakes {
        $target = $noMistakesProgram
        $folder = Split-Path -Parent $target
        $download = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-" + [Guid]::NewGuid().ToString("N"))
        New-Item -ItemType Directory -Path $download | Out-Null
        try {
            $program = Join-Path $download "no-mistakes.exe"
            if ($Dev) {
                $windowsPowerShell = Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe"
                $code = Invoke-Logged $windowsPowerShell @("-NoProfile", "-ExecutionPolicy", "Bypass", "-File", (Join-Path $scriptFolder "tools\build-no-mistakes.ps1"), "-Destination", $program)
                if ($code -ne 0) {
                    throw "tools\build-no-mistakes.ps1 exited with code ${code}: $($lastLine.Text)"
                }
            }
            else {
                Save-Download "$releaseBase/SHA256SUMS" (Join-Path $download "SHA256SUMS")
                Save-Download "$releaseBase/no-mistakes.exe" "$program.download"
                Confirm-ReleaseFile "$program.download" "no-mistakes.exe" (Read-ReleaseChecksum (Join-Path $download "SHA256SUMS") "no-mistakes.exe") "it was not installed"
            }

            # A no-mistakes command still running holds its program, which can
            # be renamed but not replaced, so it moves aside to
            # no-mistakes.exe.old, where no-mistakes' own update puts it and
            # removes it once nothing runs it. One left there from before goes
            # now, while the daemon still runs.
            if (Test-Path -LiteralPath "$target.old") {
                Remove-Item -LiteralPath "$target.old" -Force -ErrorAction Stop
            }
            if (Test-Path -LiteralPath $target) {
                if ((Invoke-Logged $target @("daemon", "stop")) -ne 0) {
                    throw "the installed no-mistakes stays as it is, since its daemon did not stop, which no-mistakes refuses while a gate runs; rerun the install once no gate runs"
                }
            }
            New-Item -ItemType Directory -Force -Path $folder | Out-Null
            if (Test-Path -LiteralPath $target) {
                Move-Item -LiteralPath $target -Destination "$target.old" -ErrorAction Stop
            }
            Move-Item -LiteralPath $program -Destination $target -ErrorAction Stop
        }
        finally {
            Remove-Temporary $download
        }
        if (Add-UserPath $folder) {
            Write-Detail ("ok       {0,-20} {1} added to your PATH" -f "no-mistakes", $folder)
        }
        if ((Invoke-Logged $target @("daemon", "start")) -ne 0) {
            throw "no-mistakes v$noMistakesVersion is installed, but its daemon did not start; run: no-mistakes daemon start"
        }
        $problem = Test-NoMistakes $target
        if ($problem) {
            throw $problem
        }
    }

    # Get-ForkBuildOrder orders a version of a Code Goblins fork's build, such
    # as 0.1.40-codegoblins.3, by its release and then its build, one with no
    # build number first within its release, whatever suffix follows the build,
    # such as a local build's -dirty, as goblins doctor orders it, and gives
    # $null for a version that names no such build, as an upstream release's
    # does.
    function Get-ForkBuildOrder([string]$Version) {
        $parts = [regex]::Match($Version, '^v?(\d+)\.(\d+)\.(\d+)-codegoblins(?:\.(\d+))?(?:-.*)?$')
        if (-not $parts.Success) {
            return $null
        }
        return [version]("{0}.{1}.{2}.{3}" -f $parts.Groups[1].Value, $parts.Groups[2].Value, $parts.Groups[3].Value, [int]$parts.Groups[4].Value)
    }

    # Test-PinnedBuild says why the build of $Tool that its command runs is
    # replaced with the one the install pins, or "" when it is kept, as goblins
    # doctor's check fails or passes it. An npm-file tool's pinned build is in
    # its release file's name, as npm pack names the file: the check fails a
    # build older than the file and one that is not the fork's, such as the
    # upstream package of the same name or one that does not run, and passes
    # the file's build and a later one of the fork's. An npm tool with a floor
    # pins its release at the end of its command: the check fails an older
    # release and a version that is not a release, and passes the pinned
    # release and a later one. Every other tool is kept. The build is the last
    # word of the first line of what the command prints for --version, read
    # only when it succeeds. The command runs as goblins doctor finds it, by an
    # extension PATHEXT names, such as npm's .cmd shim: the execution policy
    # may refuse npm's .ps1 shim, and Windows would ask how to open its
    # extensionless shell script.
    function Test-PinnedBuild($Tool) {
        if ($Tool.Kind -ne "npm-file" -and -not $Tool.HasFloor) {
            return ""
        }
        $extensions = @($env:PATHEXT -split ';' | Where-Object { $_ })
        $program = Get-Command $Tool.Name -CommandType Application -ErrorAction SilentlyContinue | Where-Object { $extensions -contains [IO.Path]::GetExtension($_.Source) } | Select-Object -First 1
        $line = ""
        if ($program) {
            $said = & $program.Source --version 2>$null | Out-String
            if ($LASTEXITCODE -eq 0) {
                $line = ($said.Trim() -split '\r?\n')[0]
            }
        }
        $version = @($line.Trim() -split '\s+')[-1]
        $reported = if ($version) { "is $version" } else { "reports no version" }
        if ($Tool.Kind -eq "npm-file") {
            $file = Split-Path -Leaf $Tool.Cmd
            $pinned = $file.Substring($Tool.Name.Length + 1, $file.Length - $Tool.Name.Length - 1 - ".tgz".Length)
            $build = Get-ForkBuildOrder $version
            if (-not $build) {
                return "$($Tool.Name) $reported, not the Code Goblins build $pinned"
            }
            if ($build -lt (Get-ForkBuildOrder $pinned)) {
                return "$($Tool.Name) is $version, older than the Code Goblins build $pinned"
            }
            return ""
        }
        $pinned = [regex]::Match($Tool.Cmd, '@([^@\s]+)$').Groups[1].Value
        $release = [regex]::Match($version, '^v?(\d+\.\d+\.\d+)(?:-.*)?$')
        if (-not $release.Success) {
            return "$($Tool.Name) $reported, not a release at or after $pinned"
        }
        if ([version]$release.Groups[1].Value -lt [version]$pinned) {
            return "$($Tool.Name) is $version, older than $pinned"
        }
        return ""
    }

    # The toolchain mirrors `goblins doctor`; its hints are the source of truth for
    # where each tool comes from, except no-mistakes, which comes from the
    # release pinned above. npm is called as npm.cmd, which runs under any
    # execution policy, where the npm.ps1 shim is refused by the default one and
    # the one-line install cannot set it. Kind says how a missing tool gets
    # installed:
    #   winget     - a winget package (needs winget), for this user alone,
    #                so its installer asks for no administrator
    #   npm        - a global npm package (needs npm, i.e. Node.js). One
    #                with HasFloor, which goblins doctor fails below its
    #                pinned release, is replaced when it is older, as
    #                Test-PinnedBuild says, and counts as a failed install
    #                when it still runs afterwards
    #   npm-file   - a global npm package from a release file of a Code
    #                Goblins fork, which npm would install unchecked: the file
    #                is downloaded here and handed to npm only when it matches
    #                the SHA256 pinned beside it. A build already there is
    #                replaced with it when it is older or not the fork's, as
    #                Test-PinnedBuild says, and counts as a failed install when
    #                it still runs afterwards
    #   powershell - an official install.ps1, saved to a file and run from it
    #                in a child shell, so its own `exit` cannot kill this
    #                install. It is never run as a download-and-run one-liner
    #                (irm <url> | iex) on a child's command line, which
    #                Defender blocks as Trojan:Win32/Commando.A!ml.
    #   release    - the build pinned above, which Install-NoMistakes takes
    #                from this release, or builds in a clone, and puts in
    #                place of a copy that cannot gate as the fleet needs
    $tools = @(
        @{ Name = "git";                 Kind = "winget";     Cmd = "winget install -e --id Git.Git --scope user --accept-package-agreements --accept-source-agreements" },
        @{ Name = "gh";                  Kind = "winget";     Cmd = "winget install -e --id GitHub.cli --scope user --accept-package-agreements --accept-source-agreements" },
        @{ Name = "claude";              Kind = "powershell"; Cmd = "https://claude.ai/install.ps1" },
        @{ Name = "codex";               Kind = "npm";        Cmd = "npm.cmd install -g @openai/codex@0.160.1" },
        @{ Name = "pi";                  Kind = "npm";        Cmd = "npm.cmd install -g @earendil-works/pi-coding-agent@1.0.4" },
        @{ Name = "tasks-axi";           Kind = "npm";        Cmd = "npm.cmd install -g tasks-axi@0.2.6" },
        @{ Name = "quota-axi";           Kind = "npm";        Cmd = "npm.cmd install -g quota-axi@0.1.58" },
        @{ Name = "no-mistakes";         Kind = "release";    Cmd = $(if ($Dev) { "tools\build-no-mistakes.ps1, $noMistakesRepository at $noMistakesCommit" } else { "$releaseBase/no-mistakes.exe" }) },
        @{ Name = "gh-axi";              Kind = "npm";        Cmd = "npm.cmd install -g gh-axi@0.1.52"; HasFloor = $true },
        @{ Name = "chrome-devtools-axi"; Kind = "npm-file";   Cmd = "https://github.com/fpresta0607/chrome-devtools-axi/releases/download/v0.1.40-codegoblins.4/chrome-devtools-axi-0.1.40-codegoblins.4.tgz"; Sha256 = "74BA3A616B598B931527E306753BFCEB672A0D17F8F40693DEAB69D88842D57F" },
        @{ Name = "lavish-axi";          Kind = "npm-file";   Cmd = "https://github.com/fpresta0607/lavish-axi/releases/download/v0.1.79-codegoblins.19/lavish-axi-0.1.79-codegoblins.19.tgz"; Sha256 = "AFEADA08E260F0EF38792D28B65B8A5D79B200C9C89F9BCD916837345679E714" }
    )

    $npmPresent = [bool](Get-Command npm -ErrorAction SilentlyContinue)
    $wingetPresent = [bool](Get-Command winget -ErrorAction SilentlyContinue)

    $failedInstalls = @()
    $installedAny = $false
    foreach ($tool in $tools) {
        $found = Get-Command $tool.Name -ErrorAction SilentlyContinue
        # A native terminal starts Claude Code only as claude.exe, so a script
        # such as npm's claude.cmd does not count as present.
        if ($found -and $tool.Name -eq "claude" -and [IO.Path]::GetExtension($found.Source) -ne ".exe") {
            $found = $null
        }
        # no-mistakes is judged by what the fleet's gate needs of it, and by
        # the copy the install manages, whatever this window's PATH holds: a
        # window opened before that copy was installed does not find it. A
        # copy that comes first on PATH from anywhere else is never replaced,
        # only named when it cannot gate as the pinned build does. The managed
        # copy is kept while it can, as the pinned build and a later build of
        # the same fork can, and otherwise replaced with the pinned build, as
        # an older one and an upstream release without the fork's launch
        # selection are.
        if ($tool.Kind -eq "release") {
            $problem = if ($found -and $found.Source -ne $noMistakesProgram) { Test-NoMistakes $found.Source } else { "" }
            if ($problem) {
                Write-Detail ("WARN     {0,-20} {1}, and it comes first on PATH; remove it, or put {2} before it" -f $tool.Name, $problem, (Split-Path -Parent $noMistakesProgram))
                $failedInstalls += $tool.Name
                continue
            }
            if (Test-Path -LiteralPath $noMistakesProgram) {
                $problem = Test-NoMistakes $noMistakesProgram
                if ($problem) {
                    Write-Detail ("update   {0,-20} {1}" -f $tool.Name, $problem)
                    $found = $null
                }
                else {
                    if (Add-UserPath (Split-Path -Parent $noMistakesProgram)) {
                        Write-Detail ("ok       {0,-20} {1} added to your PATH" -f $tool.Name, (Split-Path -Parent $noMistakesProgram))
                    }
                    $found = Get-Command $noMistakesProgram
                }
            }
        }
        # A tool from a fork's release file, or with a floor, keeps no build
        # of its command that goblins doctor would fail, and replacing one adds
        # nothing to the record, so the uninstall removes only a command an
        # install fetched.
        $isReplacing = $false
        if ($found) {
            $problem = Test-PinnedBuild $tool
            if ($problem) {
                Write-Detail ("update   {0,-20} {1}" -f $tool.Name, $problem)
                $found = $null
                $isReplacing = $true
            }
        }
        if ($found) {
            Write-Detail ("ok       {0,-20} present" -f $tool.Name)
            continue
        }
        if (($tool.Kind -in "npm", "npm-file") -and -not $npmPresent) {
            Write-Detail ("PREREQ   {0,-20} install Node.js first: winget install OpenJS.NodeJS.LTS" -f $tool.Name)
            $failedInstalls += $tool.Name
            continue
        }
        if ($tool.Kind -eq "winget" -and -not $wingetPresent) {
            Write-Detail ("PREREQ   {0,-20} install winget first (ships with Windows App Installer)" -f $tool.Name)
            $failedInstalls += $tool.Name
            continue
        }
        Write-Detail ("install  {0,-20} {1}" -f $tool.Name, $tool.Cmd)
        $label = @{ git = "Git"; gh = "the GitHub CLI"; claude = "Claude Code"; codex = "Codex"; pi = "Pi" }[$tool.Name]
        Write-Doing "Installing $(if ($label) { $label } else { $tool.Name })"
        try {
            if ($tool.Kind -eq "release") {
                # Install-NoMistakes puts its folder on this session's PATH
                # itself, so the PATH needs no refresh for it.
                Install-NoMistakes
            }
            elseif ($tool.Kind -eq "powershell") {
                $installer = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-" + [Guid]::NewGuid().ToString("N") + ".ps1")
                try {
                    Invoke-WebRequest -Uri $tool.Cmd -OutFile $installer -UseBasicParsing -ErrorAction Stop
                    # Windows PowerShell is named by its own path, never
                    # found on PATH, where a folder earlier on it could put
                    # another program under its name.
                    $windowsPowerShell = Join-Path $env:SystemRoot "System32\WindowsPowerShell\v1.0\powershell.exe"
                    $code = Invoke-Logged $windowsPowerShell @("-NoProfile", "-ExecutionPolicy", "Bypass", "-File", $installer)
                    if ($code -ne 0) { throw "installer exited with code $code" }
                }
                finally {
                    Remove-Temporary $installer
                }
                $installedAny = $true
            }
            elseif ($tool.Kind -eq "npm-file") {
                $download = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-" + [Guid]::NewGuid().ToString("N"))
                New-Item -ItemType Directory -Path $download | Out-Null
                try {
                    $file = Split-Path -Leaf $tool.Cmd
                    $saved = Join-Path $download $file
                    Save-Download $tool.Cmd $saved
                    $actual = (Get-FileHash -LiteralPath $saved -Algorithm SHA256).Hash
                    if ($actual -ne $tool.Sha256) {
                        Write-Detail "SHA256 of the download: $actual; this install pins: $($tool.Sha256)"
                        throw "The downloaded $file does not match the SHA256 this install pins, so it was not installed."
                    }
                    Write-Detail "Verified $file against the SHA256 this install pins ($actual)."
                    $code = Invoke-Logged "npm.cmd" @("install", "-g", $saved)
                    if ($code -ne 0) { throw "exited with code $code" }
                }
                finally {
                    Remove-Temporary $download
                }
                $installedAny = $true
            }
            else {
                $command = @($tool.Cmd -split ' ')
                $code = Invoke-Logged $command[0] @($command | Select-Object -Skip 1)
                if ($code -ne 0) { throw "exited with code $code" }
                $installedAny = $true
            }
            # npm replaces only the copy in its own folder, so one in a folder
            # ahead of that on PATH goes on answering.
            if ($isReplacing) {
                $problem = Test-PinnedBuild $tool
                if ($problem) {
                    throw "npm installed the release, but $($problem): the copy in $(Split-Path -Parent (Get-Command $tool.Name).Source) comes first on PATH, so remove it"
                }
            }
            Write-Detail ("ok       {0,-20} installed" -f $tool.Name)
            # The package a person's own installer removes it by: the winget
            # id, or the npm package without its pinned version.
            $package = ""
            if ($tool.Kind -eq "winget") {
                $package = [regex]::Match($tool.Cmd, '--id (\S+)').Groups[1].Value
            }
            elseif ($tool.Kind -eq "npm") {
                $package = [regex]::Match($tool.Cmd, 'install -g (\S+)@[^@\s]+$').Groups[1].Value
            }
            elseif ($tool.Kind -eq "npm-file") {
                $package = $tool.Name
            }
            if (-not $isReplacing) {
                $fetchedTools.Add([ordered]@{ name = $tool.Name; kind = $tool.Kind; package = $package })
            }
        }
        catch {
            Write-Detail ("WARN     {0,-20} install failed: {1}" -f $tool.Name, $_.Exception.Message)
            $failedInstalls += $tool.Name
        }
    }

    # Claude Code's native installer puts claude.exe, the build a native
    # terminal starts, in ~\.local\bin and may leave that off PATH.
    $claudeBin = Join-Path $env:USERPROFILE ".local\bin"
    if ((Test-Path -LiteralPath (Join-Path $claudeBin "claude.exe")) -and (Add-UserPath $claudeBin)) {
        Write-Detail ("ok       {0,-20} {1} added to your PATH" -f "claude", $claudeBin)
        $installedAny = $true
    }

    # Installers write PATH entries to the registry; make them visible in this
    # shell (union with the current PATH, so nothing already present is lost).
    if ($installedAny) {
        Write-Detail ""
        Write-Detail "Refreshing PATH so newly installed tools are visible in this session ..."
        $parts = @($env:Path -split ';') + @([Environment]::GetEnvironmentVariable("Path", "Machine") -split ';') + @([string](Get-UserEnvironment "Path") -split ';')
        $env:Path = ($parts | Where-Object { $_ -ne "" } | Select-Object -Unique) -join ';'
    }

    # The native build's folder is appended to PATH, so a script left earlier
    # on it, such as npm's claude.cmd, still wins until the user removes it.
    # Warn only once the native build is installed: until then the script is
    # the only working claude.
    $claude = Get-Command claude -ErrorAction SilentlyContinue
    if ($claude -and [IO.Path]::GetExtension($claude.Source) -ne ".exe" -and (Test-Path -LiteralPath (Join-Path $claudeBin "claude.exe"))) {
        Write-Detail ("WARN     {0,-20} resolves to {1}, a script a native terminal cannot start; run: npm.cmd uninstall -g @anthropic-ai/claude-code" -f "claude", $claude.Source)
        $failedInstalls += "claude"
    }

    # The tools the fleet drives publish their own skills, installed once at
    # user scope so every harness and every project sees them, by the skills
    # CLI. npm installs that CLI into a folder of the install's own, removed
    # once the skills are in, and npx runs it from that folder with --no, so
    # npx never installs a package itself. An npx that installs one holds a
    # lock on its cache folder, which npm before 11.6.3, the npm Node.js 24.13
    # ships, reports compromised (npm error code ECOMPROMISED) whenever the
    # file system answers slowly, as a busy CI runner's did on 2026-10-07 and
    # again on 2026-10-14 with a fresh npm cache (npm/cli#8710). npm's install
    # takes no such lock. The npm is the one beside the npx, so the CLI is laid
    # out the way that npx reads, and npx finds it by the folder it runs in.
    Write-Detail ""
    # Where the skills CLI may put each skill, read before it runs, so the
    # record names only the folders this install added.
    $skillFolders = foreach ($skill in @("gh-axi", "chrome-devtools-axi", "no-mistakes")) {
        foreach ($folder in @(".claude\skills", ".codex\skills", ".pi\agent\skills", ".agents\skills")) {
            Join-Path $env:USERPROFILE "$folder\$skill"
        }
    }
    $skillsBefore = @($skillFolders | Where-Object { Test-Path -LiteralPath $_ })
    # A missing npm is no failed fetch, so it is never tried again.
    $npx = Get-Command npx.cmd -ErrorAction SilentlyContinue
    $npm = if ($npx) { Join-Path (Split-Path -Parent $npx.Source) "npm.cmd" } else { "" }
    $hasNode = $npx -and (Test-Path -LiteralPath $npm)
    $skillsCli = Join-Path ([IO.Path]::GetTempPath()) ("code-goblins-skills-" + [Guid]::NewGuid().ToString("N"))
    $hasSkillsCli = $false
    if ($hasNode) {
        # The CLI comes from npm's registry, and a fetch that fails once is
        # tried once more before every skill is left out.
        New-Item -ItemType Directory -Path $skillsCli | Out-Null
        $cliArgs = @("install", "--prefix", $skillsCli, "--no-save", "--no-audit", "--no-fund", "skills@$skillsCliVersion")
        Write-Detail ("skill    {0,-20} npm {1}" -f "skills CLI", ($cliArgs -join " "))
        $code = Invoke-Logged $npm $cliArgs
        if ($code -ne 0) {
            Write-Detail ("RETRY    {0,-20} npm install exited with code {1}; trying once more" -f "skills CLI", $code)
            Start-Sleep -Seconds 2
            $code = Invoke-Logged $npm $cliArgs
        }
        if ($code -ne 0) {
            Write-Detail ("WARN     {0,-20} npm install exited with code {1}, so no skill is added" -f "skills CLI", $code)
        }
        $hasSkillsCli = $code -eq 0
    }
    foreach ($skill in @("gh-axi", "chrome-devtools-axi", "no-mistakes")) {
        if (-not $hasNode) {
            Write-Detail ("PREREQ   {0,-20} skill needs Node.js: winget install OpenJS.NodeJS.LTS" -f $skill)
            $failedInstalls += "$skill skill"
            continue
        }
        if (-not $hasSkillsCli) {
            $failedInstalls += "$skill skill"
            continue
        }
        # Only the fleet's harnesses, as copies: a symlink needs a right an
        # ordinary Windows user may not have. The skill comes from GitHub, and
        # a fetch that fails once, as one did on a hosted runner on
        # 2026-10-06, is tried once more before the skill is left out.
        $skillArgs = @("--no", "skills@$skillsCliVersion", "add", "kunchenguid/$skill", "--skill", $skill, "-g", "-y", "-a", "claude-code", "-a", "codex", "-a", "pi", "--copy")
        Write-Detail ("skill    {0,-20} npx {1}" -f $skill, ($skillArgs -join " "))
        Push-Location -LiteralPath $skillsCli
        try {
            $code = Invoke-Logged "npx.cmd" $skillArgs
            if ($code -ne 0) {
                Write-Detail ("RETRY    {0,-20} skill install exited with code {1}; trying once more" -f $skill, $code)
                Start-Sleep -Seconds 2
                $code = Invoke-Logged "npx.cmd" $skillArgs
            }
        }
        finally {
            Pop-Location
        }
        if ($code -ne 0) {
            Write-Detail ("WARN     {0,-20} skill install exited with code {1}" -f $skill, $code)
            $failedInstalls += "$skill skill"
        }
    }
    if ($hasNode) {
        Remove-Temporary $skillsCli
    }
    foreach ($folder in $skillFolders) {
        if ((Test-Path -LiteralPath $folder) -and -not ($skillsBefore -contains $folder)) {
            $addedSkills.Add($folder)
        }
    }

    # Pi's native lifecycle hooks, its extension, when pi is installed here.
    # The fleet's Claude Code and Codex sessions carry theirs in their own
    # launches, so nothing goes into the settings every Claude Code or Codex
    # session on the machine loads.
    if (Get-Command pi -ErrorAction SilentlyContinue) {
        if ((Invoke-Logged $dest @("hooks", "install", "pi")) -ne 0) {
            Write-Detail ("WARN     {0,-20} native hooks were not installed; see the line above" -f "pi")
            $failedInstalls += "pi hooks"
        }
    }

    # Every goblin carries the crawler connector (docs/crawler.md), which goblins
    # install set up above by installing the packages its lockfile pins with
    # npm ci, so a machine without Node.js has none.
    if (-not $hasNode) {
        Write-Detail ("PREREQ   {0,-20} connector needs Node.js: winget install OpenJS.NodeJS.LTS" -f "crawler")
        $failedInstalls += "crawler"
    }

    # Dictation works at the first press: the build the home now holds
    # downloads the speech engine and model it pins, keeps each only when it
    # matches its pinned SHA-256, and puts them where dictation looks; one
    # already there is not downloaded again, and one an earlier build pinned
    # is replaced. It never fails the install: the first dictation sets up
    # whatever is still missing, as it always could.
    Write-Doing "Setting up dictation"
    $dictationCode = 1
    if ($dictation) {
        $dictation.WaitForExit()
        $dictationCode = $dictation.ExitCode
        foreach ($line in ($dictationOutput.Result + $dictationErrors.Result) -split "\r?\n") {
            if ($line) {
                Write-Detail $line
            }
            if ($line.StartsWith("Note: ")) {
                Write-Host $line
            }
        }
    }
    if ($dictationCode -ne 0) {
        Write-Note "Dictation could not be set up now, so it finishes setting itself up the first time you dictate; the log says why."
    }

    # Code Goblins in the Start menu opens the app. Where this install put the
    # desktop window in the home, built or downloaded just now, the entry
    # starts that program alone so its desktop ancestry stays intact while it
    # locates the board out of sight.
    # A window the home only kept, as a release with none leaves the one from
    # before, may be from before a window started alone opened the app, so the
    # entry runs goblins --window, which opens any window, with its console
    # minimized for as long as that takes. A home with no window runs the quick
    # start in a window of its own: it starts the supervisor and the CEO when
    # they are not running and ends on a screen that offers the CEO's terminal
    # and the board. In a terminal, goblins is the quick start either way.
    # The same Code Goblins is put on the desktop, the folder Windows shows
    # there, OneDrive's where it keeps the desktop; CODE_GOBLINS_DESKTOP names
    # another, as a test's own. An install puts both back where they were
    # removed, and goblins uninstall removes both.
    $goblins = Join-Path $InstallDir "bin\goblins.exe"
    $window = Join-Path $InstallDir "bin\goblins-window.exe"
    $opensWindow = Test-Path -LiteralPath $window
    $programs = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs"
    $desktop = if ($env:CODE_GOBLINS_DESKTOP) { $env:CODE_GOBLINS_DESKTOP } else { [Environment]::GetFolderPath("Desktop") }
    foreach ($place in @(@{ Name = "Start-menu"; Folder = $programs }, @{ Name = "desktop"; Folder = $desktop })) {
        try {
            if ([string]::IsNullOrEmpty($place.Folder)) {
                throw "The $($place.Name) folder path is empty."
            }
            $shortcutPath = Join-Path $place.Folder "Code Goblins.lnk"
            New-Item -ItemType Directory -Force -Path $place.Folder -ErrorAction Stop | Out-Null
            $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut($shortcutPath)
            $shortcut.WorkingDirectory = $InstallDir
            $shortcut.Arguments = ""
            $shortcut.WindowStyle = 1
            if ($deliveredWindow) {
                $shortcut.TargetPath = $window
                $shortcut.Description = "Open Code Goblins"
            }
            elseif ($opensWindow) {
                $shortcut.TargetPath = $goblins
                $shortcut.Arguments = "--window"
                $shortcut.WindowStyle = 7
                $shortcut.Description = "Open Code Goblins"
            }
            else {
                $shortcut.TargetPath = $goblins
                $shortcut.Description = "Start Code Goblins"
            }
            $shortcut.Save()
            Write-Detail ("shortcut {0,-20} {1}" -f "Code Goblins", $shortcutPath)
            # A window this install delivered replaces the standalone entry,
            # once its own entry is saved in the Start menu.
            $earlierShortcut = Join-Path $programs "Code Goblins Window.lnk"
            if ($place.Name -eq "Start-menu" -and $deliveredWindow -and (Test-Path -LiteralPath $earlierShortcut)) {
                Remove-Item -LiteralPath $earlierShortcut -Force
                Write-Detail ("removed  {0,-20} {1}" -f "Code Goblins Window", $earlierShortcut)
            }
        }
        catch {
            Write-Detail ("WARN     {0,-20} the {1} shortcut was not made: {2}" -f "Code Goblins", $place.Name, $_.Exception.Message)
            $failedInstalls += "$($place.Name) shortcut"
        }
    }

    Write-Detail ""
    Write-Detail "Verifying the toolchain ..."
    $doctorExit = Invoke-Logged $dest @("doctor")

    # The record of what this install fetched, written once everything it
    # runs has run, the hooks and doctor included, which the uninstall reads to
    # leave or remove exactly that: it adds to what an earlier install
    # recorded, and a place an earlier install found missing stays its own.
    $fetchedFile = Join-Path $InstallDir "state\fetched.json"
    $record = [ordered]@{ tools = @(); skills = @(); path = @(); places = @() }
    if (Test-Path -LiteralPath $fetchedFile) {
        try {
            $earlier = Get-Content -Raw -LiteralPath $fetchedFile | ConvertFrom-Json
            $record.tools = @($earlier.tools | Where-Object { $_ })
            $record.skills = @($earlier.skills | Where-Object { $_ })
            $record.path = @($earlier.path | Where-Object { $_ })
            $record.places = @($earlier.places | Where-Object { $_ })
        }
        catch {
            Write-Detail "WARN     the record of what an earlier install fetched could not be read, so it starts again: $($_.Exception.Message)"
        }
    }
    foreach ($tool in $fetchedTools) {
        if (-not @($record.tools | Where-Object { $_.name -eq $tool.name })) {
            $record.tools += [pscustomobject]$tool
        }
    }
    $record.skills = @(@($record.skills) + @($addedSkills) | Select-Object -Unique)
    $record.path = @(@($record.path) + @($addedPath) | Select-Object -Unique)
    $madePlaces = @($toolPlaces | Where-Object { (Test-Path -LiteralPath $_) -and -not ($placesBefore -contains $_) })
    # A gate home NM_HOME names, which goblins install names only now, is the
    # install's when the no-mistakes it serves is and no gate home was there
    # before.
    $gateHomeAfter = Get-UserEnvironment "NM_HOME"
    if ($gateHomeAfter -and -not $hadGateHome -and @($record.tools | Where-Object { $_.name -eq "no-mistakes" -and $_.kind -eq "release" }) -and (Test-Path -LiteralPath $gateHomeAfter)) {
        $madePlaces += $gateHomeAfter
    }
    $record.places = @(@($record.places) + $madePlaces | Select-Object -Unique)
    try {
        [IO.File]::WriteAllText($fetchedFile, (ConvertTo-Json -InputObject $record -Depth 4))
        Write-Detail ("ok       {0,-20} {1}" -f "record", "what the install fetched, in $fetchedFile")
    }
    catch {
        Write-Detail "WARN     the record of what the install fetched could not be written, so the uninstall leaves those tools as they are: $($_.Exception.Message)"
    }

    # A tool that could not be installed leaves out only what needs it, so the
    # install goes on and names it in one line; the log says why.
    if ($failedInstalls.Count -gt 0) {
        Write-Note ("These could not be installed, so only what needs them is left out: {0}. The log says why." -f ($failedInstalls -join ", "))
    }

    # Last, the app: the desktop shell opens it, as Code Goblins in the Start
    # menu does. It finds the supervisor or starts it and shows the board,
    # whose first-run page starts the CEO. A home with no app, as a release
    # that ships none leaves, runs the quick start in this window instead: it
    # starts the supervisor, and where nobody can answer it, as in the setup,
    # it accepts nothing.
    Write-Step "Open Code Goblins"
    $opened = $false
    if ($opensWindow) {
        try {
            $program = [IO.File]::OpenRead($window)
            try {
                $isWindowsProgram = $program.ReadByte() -eq 0x4D -and $program.ReadByte() -eq 0x5A
            }
            finally {
                $program.Dispose()
            }
            if ($isWindowsProgram) {
                $shellWindows = [Activator]::CreateInstance([type]::GetTypeFromCLSID("9BA05972-F6A8-11CF-A442-00A0C90A8F39"))
                $hwnd = 0
                $desktop = $shellWindows.FindWindowSW([ref]$null, [ref]$null, 8, [ref]$hwnd, 1)
                if ($null -eq $desktop) {
                    throw "The desktop shell is not available."
                }
                $desktop.Document.Application.ShellExecute($window, '', $InstallDir, 'open', 1)
                $opened = $true
            }
            else {
                Write-Detail "$window is not a Windows program; opening it with Start-Process instead."
            }
        }
        catch {
            Write-Detail "The desktop shell could not open ${window}: $($_.Exception.Message)"
        }
        if (-not $opened) {
            try {
                Start-Process -FilePath $window -WorkingDirectory $InstallDir -ErrorAction Stop
                $opened = $true
            }
            catch {
                Write-Detail "$window did not start: $($_.Exception.Message)"
            }
        }
    }
    elseif (Test-Path -LiteralPath $goblins) {
        & $goblins
        $opened = $LASTEXITCODE -eq 0
    }
    if (-not $opened) {
        Write-Note "Code Goblins did not open by itself; open it from Code Goblins in the Start menu."
    }
    Complete-Removal
    Write-Plain "Done: Code Goblins is installed in $InstallDir."
    Write-Plain "The full log is $log"
    if ($Dev) {
        exit $doctorExit
    }
    $global:LASTEXITCODE = 0
} $args
