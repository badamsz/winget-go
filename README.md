# winget-go

A Go implementation of the Windows Package Manager client ([winget](https://github.com/microsoft/winget-cli)).

* **On Windows with winget**, it passes your command straight to the native `winget.exe`.
* **On Windows without winget** (Server, LTSC, Sandbox, Server Core, `SYSTEM` contexts), it installs, upgrades, lists and uninstalls packages itself, using the same community repository.
* **On macOS/Linux**, it can search, show and download Windows installers (verified by SHA-256), for example to stage offline installs.
* **Optionally**, with `--github`, it uses the latest GitHub release of GitHub-hosted packages when that release is newer than the winget manifest.

It ships as a single static binary with no runtime dependencies.

## Install

### Windows installer

Download `winget-go-setup-<version>-windows-<arch>.exe` from the [releases](../../releases) page and run it. It installs winget-go and adds it to `PATH`, and it registers winget-go in Apps & Features so you can uninstall it there. Run it from a normal prompt for a per-user install, or from an elevated one (or as SYSTEM, e.g. from Intune) for a machine-wide install:

```powershell
winget-go-setup.exe                                  # per user: %LOCALAPPDATA%\Programs\winget-go
winget-go-setup.exe --scope machine --alias          # machine-wide, and `winget` runs winget-go
winget-go-setup.exe --env-file \\server\share\winget-go.env --silent
winget-go-setup.exe --exclude "Microsoft.Edge*" --exclude Google.Chrome --wau --backend portable
winget-go-setup.exe --set WINGET_GO_LOCALE=de-DE --dry-run   # show what would happen
```

* `--alias` also installs `winget.exe`, so scripts that call `winget` work on machines without App Installer (Windows Server, LTSC, SYSTEM). Where native winget exists, winget-go hands commands on to it as usual.
* Settings go into the scope's [`winget-go.env`](winget-go.env.example): `%APPDATA%\winget-go\` for a user install, `%ProgramData%\winget-go\` for a machine-wide one. Pass a ready-made file with `--env-file`, or put a `winget-go.env` next to the installer, e.g. on a deployment share. A file with no other flags is copied as is. Flags such as `--backend`, `--exclude`, `--exclude-file`, `--wau`, `--github`, `--locale`, `--autoupdate-minutes` and `--set KEY=VALUE` change single settings, and `--set KEY=` removes one. Invalid settings stop the install before anything changes.
* Running the installer again updates winget-go and keeps your settings unless you pass new ones. The old file is saved as `winget-go.env.bak`.
* Machine-wide installs are locked down so only administrators can change the program folder and the machine settings.
* Uninstall from Apps & Features, or run `winget-go-setup.exe uninstall --scope user|machine [--purge]`. `--purge` also deletes the settings file. The source cache and the packages you installed with winget-go are left alone.

The installer is winget-go itself under another name: any copy of `winget-go.exe` renamed to `winget-go-setup*.exe` acts as the installer.

### Binaries

Download a zip from the [releases](../../releases) page, or build it:

```sh
go build -o winget-go ./cmd/winget-go          # host
GOOS=windows GOARCH=amd64 go build -o winget-go.exe ./cmd/winget-go
```

## Usage

The commands and flags match winget's:

```sh
winget-go search 7zip
winget-go show --id 7zip.7zip -e
winget-go install --id 7zip.7zip -e --silent
winget-go list --upgrade-available
winget-go upgrade --all
winget-go uninstall 7zip.7zip
winget-go uninstall "Microsoft.DotNet.Runtime.*"
winget-go uninstall python --old-versions=minor --dry-run
winget-go download --id jqlang.jq -e -d ./installers -a arm64
winget-go export -o packages.json && winget-go import -i packages.json
winget-go source update
```

Unlike winget, `-h` means `--silent`, so use `--help` for help.

### Choosing a backend

| | |
|---|---|
| `--backend auto` (default) | Native winget if it is found; otherwise the Go implementation |
| `--backend native` | Always native winget (error if missing) |
| `--backend portable` | Always the Go implementation |

You can also set the backend with `WINGET_GO_BACKEND`. `WINGET_GO_DEBUG=1` prints which backend was chosen. Passing `--github` selects the Go implementation automatically.

### Looking up applications by name

`lookup` finds the winget package for an application you know by name and prints JSON. Tools on other platforms use it, for example Mac Update Manager to find the publisher, homepage and GitHub repository of a Mac app:

```sh
winget-go lookup MakeMKV VeraCrypt --details
winget-go lookup --input apps.json --details      # [{"key": "...", "name": "...", "publisher": "..."}]
```

Versions in the output are the Windows package versions. `lookup` is a winget-go command, so it always uses the Go implementation.

### Updating winget-go

```sh
winget-go self-update --check        # is there a newer release?
winget-go self-update                # install it
winget-go self-update --version v1.1.0 --force   # reinstall or downgrade to a release
```

`self-update` downloads the release for your system from GitHub, checks it against the release's checksums and that it starts, and then replaces the running copy. If you installed with `winget-go-setup`, the `winget.exe` alias, the uninstaller and the version in Apps & Features are updated too, and your settings are kept. A machine-wide install needs an elevated prompt. A copy in a system folder on macOS or Linux needs `sudo`. Development builds are only replaced with `--force`.

### GitHub releases

```sh
winget-go show --id jqlang.jq -e --github     # show latest release info
winget-go install --id Foo.Bar -e --github    # install a newer GitHub release if one exists
winget-go upgrade --github                    # include GitHub releases in upgrade checks
```

The installer hash comes from GitHub's published asset digest. If GitHub has no digest for an asset, winget-go refuses to install it unless you pass `--ignore-security-hash`. Set `GITHUB_TOKEN` to raise the API rate limit.

### Upgrading with wildcards

`upgrade` accepts the same wildcard patterns as `uninstall`. Every matching package that has an upgrade is upgraded, and excluded packages are skipped:

```sh
winget-go upgrade "Microsoft.VCRedist.*"
winget-go upgrade "Microsoft.DotNet.*" --migrate
```

### Changing install technology

An upgrade keeps the technology of the installed copy (MSI, MSIX, EXE-style or portable), as native winget does. Sometimes a publisher switches technology. For example, PowerShell 7.7 ships only as an MSIX, while 7.6 was an MSI. Installing the MSIX would just put a second copy beside the old one, so the upgrade stops and explains why. To switch anyway:

```sh
winget-go upgrade Microsoft.PowerShell --migrate   # uninstall the MSI, install the MSIX
winget-go upgrade --all --migrate
```

The new installer is downloaded and its hash checked before anything is removed. Then the old copy is uninstalled and the new version installed. If that final install fails, winget-go tells you the old copy is already gone and prints the downloaded installer's path and the command to retry. To keep both copies instead, use `--installer-type msix`.

### Uninstalling with wildcards

`uninstall` accepts a wildcard pattern (`*`, `?`, `[...]`, case-insensitive). The pattern must match the whole package Id or the whole display name:

```sh
winget-go uninstall "Microsoft.DotNet.Runtime.*"     # every .NET runtime
winget-go uninstall --name "Python 3.1?.* (64-bit)"  # Python 3.10–3.19, 64-bit
winget-go uninstall "*Toolbar*" --disable-interactivity
```

MSIX packages (frameworks such as `Microsoft.WindowsAppRuntime.*`, `Microsoft.UI.Xaml.*`, `Microsoft.VCLibs.*`, and Store apps) are included and are removed for the current user. To clear out old side-by-side runtimes but keep the newest, combine a pattern with `--old-versions`:

```sh
winget-go uninstall "Microsoft.WindowsAppRuntime.*" --old-versions=all --dry-run
```

Quote the pattern so your shell doesn't expand it. If several packages match, winget-go lists them and asks you to confirm. In scripts, pass `--disable-interactivity`; without a terminal winget-go refuses rather than guess. Patterns skip anything on the exclusion list. Native winget doesn't support wildcards, so a wildcard `uninstall` or `upgrade` always uses the Go implementation.

### Removing old versions

Some products leave older versions installed side by side (Python, .NET runtimes, Java, Visual C++ runtimes, …). `uninstall --old-versions` removes the outdated ones and keeps the newest in each version line:

```sh
winget-go uninstall --old-versions --dry-run          # preview, all products
winget-go uninstall python --old-versions             # keep newest 3.x (and newest 2.x)
winget-go uninstall python --old-versions=minor       # keep newest 3.11.x, 3.12.x, …
winget-go uninstall dotnet --old-versions=all         # keep only the newest overall
winget-go uninstall java --old-versions --keep 2      # keep the two newest per line
```

| Value | Version line | Installed 3.11.4, 3.11.9, 3.12.1 → removed |
|---|---|---|
| `major` (default) | `3` | 3.11.4, 3.11.9 |
| `minor` | `3.11`, `3.12` | 3.11.4 |
| `all` | everything | 3.11.4, 3.11.9 |

Put the value after `=` (`--old-versions=minor`). Without the `=`, the word would be read as a package query, so winget-go refuses it.

Entries count as the same product only if they share a package Id (or display name and publisher), the same architecture, and the same per-user or per-machine scope. Only versions strictly older than every version being kept are removed. Entries with no version are left alone. Without a query, every installed product is checked and the exclusion list applies. On a terminal you are asked to confirm. `--disable-interactivity` skips the prompt and is required when there is no terminal. The query can be a wildcard pattern, e.g. `"Microsoft.DotNet.*"`.

### Exclusions

You can stop specific packages from being upgraded. `upgrade`, `upgrade --all`, `list --upgrade-available` and `import` all skip excluded packages:

```sh
winget-go upgrade --all --exclude "Microsoft.Edge*" --exclude Google.Chrome
winget-go upgrade --all --exclude-file ./exclusions.txt
winget-go upgrade --all --no-exclude          # ignore every exclusion for this run
```

Exclusions also protect packages from `uninstall --old-versions` and from wildcard `uninstall` patterns.

Patterns are case-insensitive wildcards (`*`, `?`, `[...]`) matched against the package Id. Start a pattern with `name:` to match the display name instead, e.g. `name:Visual Studio *`. An excluded package still appears in `list` (marked `(excluded)`) and in a footer after `upgrade`. Asking to upgrade it by name fails until you pass `--no-exclude`.

To avoid passing flags on every run, put the list in a **`winget-go.env`** file. winget-go finds it automatically; see [`winget-go.env.example`](winget-go.env.example):

```sh
WINGET_GO_EXCLUDE="
  Microsoft.Edge*
  Google.Chrome*   # updates itself
"
```

The files are searched in this order (highest precedence first):

1. The user config folder: `%APPDATA%\winget-go\`, `~/Library/Application Support/winget-go/` or `~/.config/winget-go/`
2. The machine-wide folder: `%ProgramData%\winget-go\` or `/etc/winget-go/`
3. The folder next to the `winget-go` executable

Set `WINGET_GO_ENV_FILE` to use exactly one file instead. Exclusions from every file, the environment and the flags are combined. For other settings, a real environment variable beats the file. Env files may only set `WINGET_GO_*`, `GITHUB_TOKEN` and `GH_TOKEN`. To see which files were loaded and which patterns are active, run `winget-go --backend portable --info`.

If you also run [Winget-AutoUpdate](https://github.com/Romanitho/Winget-AutoUpdate) (WAU), set `WINGET_GO_WAU=1` to skip the same apps WAU skips. winget-go reads WAU's list the way WAU does: first the GPO blacklist, then `excluded_apps.txt` in the WAU folder, then WAU's `config\default_excluded_apps.txt`. You can also set `WINGET_GO_WAU` to a WAU folder or directly to a list file. These entries are combined with your other exclusions, and `--no-exclude` turns them off too.

Native winget doesn't support exclusions. So when exclusions are configured, `upgrade`, `import` and `list --upgrade-available` use the Go implementation even if winget is installed. Forcing `--backend native` prints a warning that the exclusions are being ignored.

### Environment

| Variable | Purpose |
|---|---|
| `WINGET_GO_BACKEND` | `auto`, `native` or `portable` |
| `WINGET_GO_EXCLUDE` | Exclusion patterns (comma-, semicolon- or newline-separated) |
| `WINGET_GO_EXCLUDE_FILE` | Exclusion list file(s), separated by `;` on Windows or `:` elsewhere |
| `WINGET_GO_WAU` | Also read Winget-AutoUpdate's exclusions: `1` to find WAU, or a WAU folder or list file |
| `WINGET_GO_ENV_FILE` | Load exactly this settings file instead of searching |
| `WINGET_GO_GITHUB=1` | Turn on `--github` by default |
| `WINGET_GO_AUTOUPDATE_MINUTES` | Source refresh interval (default 15; 0 turns it off) |
| `WINGET_GO_HOME` | Move the cache, config and data directories |
| `WINGET_GO_LOCALE` | Preferred installer/metadata locale |
| `GITHUB_TOKEN` / `GH_TOKEN` | GitHub API authentication |

## Documentation

* [Architecture](docs/ARCHITECTURE.md): design, data formats, install pipeline and known gaps. Update it with every structural change.
* [Changelog](CHANGELOG.md): what changed in each release.

## Development

```sh
go test ./...                 # offline; uses a fake source server
GOOS=windows go vet ./...     # check the Windows build
```

CI runs on Linux, Windows and macOS and builds binaries for every target. To release, add a `## [x.y.z]` section to `CHANGELOG.md`, then push a `vx.y.z` tag. The release workflow builds and publishes it, using that section as the notes. Renovate keeps Go modules, the toolchain and Actions up to date.

## License

[MIT](LICENSE)
