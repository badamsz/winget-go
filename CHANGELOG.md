# Changelog

All notable changes to winget-go are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/). The release workflow publishes the
section for each tag as its GitHub release notes.

## [Unreleased]

## [1.2.2] - 2027-01-01

### Fixed

- **Systems without AppX/MSIX support, such as LiberNT.**
  - `list` and other commands no longer print a `Get-AppxPackage` error when
    that cmdlet does not exist.
  - `install` and `upgrade` skip MSIX installers there and use another
    installer type if the package has one. If not, they stop before
    downloading anything. `upgrade --migrate` no longer uninstalls a working
    MSI copy to replace it with an MSIX that cannot be installed.
- `list` reads the installed apps once instead of twice, so it is faster and
  no longer repeats warnings.

## [1.2.1] - 2026-12-13

This release fixes a bug that could make `list` and `upgrade` match
installed apps to the wrong package. Update with `winget-go self-update`.

### Fixed

- **Apps credited to the wrong package after an install or upgrade.**
  winget-go recorded every Apps & Features entry that changed while an
  installer ran. Any other software updating at the same moment was also
  recorded under the package being installed: a self-updating browser or
  launcher, or Windows Update servicing a .NET runtime. As a result:
  - `list` showed those apps under the wrong Id, for example Epic Games
    Launcher as `Microsoft.VisualStudioCode`.
  - `upgrade` could run the wrong installer over them.
  - Exclusions on their real Id no longer applied.

  Now an entry is recorded only if one of these is true:
  - it already belonged to the package;
  - its key is a product code that the manifest declares;
  - its name matches the package name or an Apps & Features name that the
    manifest declares.

### Notes

- Records written by earlier versions are not corrected automatically. If
  `winget-go list` shows an app under an Id that clearly isn't it, open
  `%LOCALAPPDATA%\winget-go\installed.json`, find the package with the wrong
  Id, and remove that app's key from the package's `arpKeys`. The key is
  usually the app's `{GUID}`. The app is then matched by product code and
  name again.

## [1.2.0] - 2026-12-07

winget-go can now update itself. From this release on, `winget-go
self-update` installs new versions straight from GitHub.

### Added

- **`self-update`** downloads the latest winget-go release for your system
  and replaces the running copy.
  - `--check` only reports whether a newer release exists. `--version
    v1.2.0` installs a specific release, and `--force` reinstalls or
    downgrades.
  - The download must match the release's `SHA256SUMS` and GitHub's
    checksum, and the new binary must start and report the expected
    version before anything is replaced.
  - Installs made with `winget-go-setup` stay consistent: the `winget.exe`
    alias, the uninstaller and the version shown in Apps & Features are
    updated, and your settings are kept. A machine-wide install needs an
    elevated prompt; a copy in a system folder on macOS or Linux needs
    `sudo`.
  - Set `GITHUB_TOKEN` if you reach GitHub's API rate limit.

### Changed

- Updated the SQLite library (`modernc.org/sqlite`) to v1.64.0.

### Notes

- v1.1.0 and earlier have no `self-update`, so update to v1.2.0 the usual
  way once: re-run the installer (`winget-go-setup-v1.2.0-windows-<arch>.exe`,
  which keeps your settings) or replace the binary from the archive. Later
  releases can then be installed with `winget-go self-update`.

## [1.1.0] - 2026-12-06

This release adds a Windows installer, support for Winget-AutoUpdate's
exclusion lists and a `lookup` command for tools on other platforms. Every
new feature is opt-in, so existing setups behave exactly as before.

### Added

- **Windows installer.** Download
  `winget-go-setup-v1.1.0-windows-<arch>.exe` and run it. It installs
  winget-go per user (`%LOCALAPPDATA%\Programs\winget-go`) or, from an
  elevated prompt or as SYSTEM, machine-wide (`%ProgramFiles%\winget-go`).
  It adds winget-go to `PATH` and registers it in Apps & Features, so you
  can uninstall it from there.
  - `--alias` also installs `winget.exe`, so scripts that call `winget`
    work on machines without App Installer (Windows Server, LTSC, SYSTEM).
    Where native winget exists, commands are still handed to it.
  - Settings: pass a `winget-go.env` with `--env-file`, or place one next
    to the installer, e.g. on a deployment share. Flags change single
    settings: `--backend`, `--exclude`, `--exclude-file`, `--wau`,
    `--github`, `--locale`, `--autoupdate-minutes` and `--set KEY=VALUE`.
    Invalid settings stop the install before anything changes.
  - Running it again updates winget-go and keeps your settings unless you
    pass new ones. `--dry-run` shows what would happen, `--silent`
    suppresses output, and `uninstall [--purge]` removes winget-go.
  - Machine-wide installs restrict the program folder and the machine
    settings to administrators.
- **Winget-AutoUpdate exclusions.** Set `WINGET_GO_WAU=1` to skip the apps
  that [Winget-AutoUpdate](https://github.com/Romanitho/Winget-AutoUpdate)
  skips. winget-go reads WAU's list the way WAU does: the GPO blacklist
  first, then `excluded_apps.txt`, then `config\default_excluded_apps.txt`.
  You can also point it at a WAU folder or a list file. These entries
  combine with your other exclusions, and `--no-exclude` turns them off.
- **`lookup`** finds the winget package for an application name and prints
  JSON. With `--details` it adds each match's publisher, homepage,
  release-notes URL and GitHub repository. Names come from arguments or a
  JSON file (`--input`). It is meant for tools on other platforms, such as
  Mac Update Manager. Versions in the output are Windows package versions.

### Fixed

- winget-go no longer takes a `winget.exe` in its own folder, or a hard
  link to itself, for native winget.

### Notes

- The installer is not code-signed, so SmartScreen may warn the first time
  it runs.
- If you installed v1.0.0 from a zip and add winget-go to `PATH` yourself,
  remove that copy after running the installer, so only one winget-go is on
  `PATH`.

## [1.0.0] - 2026-11-20

First stable release. winget-go is a single static binary that speaks
winget's commands and flags. With native winget installed, it passes commands
straight through. Without it (Windows Server, LTSC, Sandbox, `SYSTEM`
contexts, or macOS/Linux), it does the work itself against the same
community repository.

### Commands

- `search`, `show`, `list`, `install`, `upgrade`, `uninstall`, `download`,
  `hash`, `export`, `import` and `source` (`list`, `update`, `add`, `export`,
  `remove`, `reset`), with winget's flags.
- Reads the winget community source (the pre-indexed `source2.msix`). The
  index refreshes automatically, and manifests are verified by SHA-256.
- Installs MSI/WiX, MSIX, EXE (Inno, Nullsoft, Burn), portable and zip
  packages. It follows dependencies, elevates through UAC when needed, and
  tracks what it installed.
- Lists installed apps from Apps & Features and MSIX packages, matched to
  winget Ids by product code, package family name or normalized name. Ids
  match native winget's format (`ARP\Machine\X64\…`, `MSIX\…`).
- On macOS/Linux: `search`, `show`, `download` (hash-verified) and `hash`,
  for example to stage offline installs.

### Beyond winget

- `--github`: use a newer GitHub release of a GitHub-hosted package before
  its manifest is updated, verified by GitHub's published asset digest.
- Exclusion lists (`--exclude`, `--exclude-file`, `WINGET_GO_EXCLUDE`) that
  keep packages out of `upgrade`, `import` and bulk uninstalls. A
  `winget-go.env` settings file is found automatically.
- `uninstall --old-versions[=major|minor|all]`: remove outdated
  side-by-side versions, keeping the newest in each version line. Supports
  `--keep N` and `--dry-run`.
- Wildcard queries for `uninstall` and `upgrade`, e.g.
  `upgrade "Microsoft.VCRedist.*"`.
- Upgrades keep the installed copy's install technology (MSI, MSIX, EXE,
  portable), as winget does. `upgrade --migrate` switches technology when a
  publisher changes it (e.g. PowerShell 7.7 moving from MSI to MSIX): the
  new installer is verified first, then the old copy is replaced.
- `--backend auto|native|portable`. Auto picks the Go implementation for
  features native winget lacks.

### Known limitations

- No `configure` (DSC), `pin`, `repair` or `settings` in the Go
  implementation. No Microsoft Store (`msstore`) or REST sources.
- MSIX handling is per-user. MSIX versions are shown raw and are not
  offered as upgrades.
- The signature of `source2.msix` itself is not verified. Manifests are
  verified against the hashes in the index.
- Install and uninstall flows have had limited testing on real Windows
  machines. Please report problems.

[Unreleased]: https://github.com/badamsz/winget-go/compare/v1.2.2...HEAD
[1.2.2]: https://github.com/badamsz/winget-go/compare/v1.2.1...v1.2.2
[1.2.1]: https://github.com/badamsz/winget-go/compare/v1.2.0...v1.2.1
[1.2.0]: https://github.com/badamsz/winget-go/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/badamsz/winget-go/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/badamsz/winget-go/releases/tag/v1.0.0
