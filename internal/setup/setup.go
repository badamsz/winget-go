// Package setup installs winget-go on Windows. It puts the binary in a
// per-user or machine-wide folder and adds that folder to PATH. It can
// also add a winget.exe alias, write a winget-go.env settings file and
// register an Apps & Features entry. The same binary runs as the
// installer when its file name starts with "winget-go-setup" (see
// IsSetupName), so a release only has to ship a renamed copy.
package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"winget-go/internal/config"
	"winget-go/internal/platform"
)

// File names inside the install folder.
const (
	ExeName   = "winget-go.exe"
	SetupName = "winget-go-setup.exe" // uninstaller (hard link to ExeName)
	AliasName = "winget.exe"          // optional alias (hard link to ExeName)
	ARPKey    = "winget-go"           // Apps & Features key name
	setupStem = "winget-go-setup"
	homepage  = "https://github.com/badamsz/winget-go"
)

// IsSetupName reports whether an executable path names the installer,
// e.g. winget-go-setup.exe or winget-go-setup-v1.1.0-windows-amd64.exe.
func IsSetupName(exe string) bool {
	base := exe[strings.LastIndexAny(exe, `/\`)+1:] // either separator, on any OS
	return strings.HasPrefix(strings.ToLower(base), setupStem)
}

// System is everything outside the install folder and the settings
// file. Tests replace it; Real uses the Windows registry.
type System interface {
	IsWindows() bool
	IsElevated() bool
	Getenv(key string) string
	AddToPath(dir string, machine bool) (bool, error)
	RemoveFromPath(dir string, machine bool) (bool, error)
	WriteUninstallEntry(machine bool, key string, e platform.UninstallEntry) error
	DeleteUninstallEntry(machine bool, key string) error
	DeleteOnReboot(path string) error
	RestrictToAdmins(dir string) error
	// UninstallLocation is the InstallLocation of an Apps & Features
	// entry, or "" when there is none.
	UninstallLocation(machine bool, key string) string
}

// Real is the System backed by internal/platform.
type Real struct{}

func (Real) IsWindows() bool          { return platform.IsWindows() }
func (Real) IsElevated() bool         { return platform.IsElevated() }
func (Real) Getenv(key string) string { return os.Getenv(key) }
func (Real) AddToPath(dir string, machine bool) (bool, error) {
	return platform.AddToPath(dir, machine)
}
func (Real) RemoveFromPath(dir string, machine bool) (bool, error) {
	return platform.RemoveFromPath(dir, machine)
}
func (Real) WriteUninstallEntry(machine bool, key string, e platform.UninstallEntry) error {
	return platform.WriteUninstallEntry(machine, key, e)
}
func (Real) DeleteUninstallEntry(machine bool, key string) error {
	return platform.DeleteUninstallEntry(machine, key)
}
func (Real) DeleteOnReboot(path string) error  { return platform.DeleteOnReboot(path) }
func (Real) RestrictToAdmins(dir string) error { return platform.RestrictToAdmins(dir) }
func (Real) UninstallLocation(machine bool, key string) string {
	return platform.UninstallLocation(machine, key)
}

// Scope values.
const (
	ScopeUser    = "user"
	ScopeMachine = "machine"
)

// Layout is where one scope puts things.
type Layout struct {
	Scope   string
	Dir     string // install folder
	EnvFile string // settings file winget-go reads for this scope
}

// Machine reports whether the layout is machine-wide.
func (l Layout) Machine() bool { return l.Scope == ScopeMachine }

// Resolve picks the scope ("" means machine when elevated, else user)
// and the default folders. dir overrides the install folder.
func Resolve(sys System, scope, dir string) (Layout, error) {
	switch strings.ToLower(scope) {
	case "":
		scope = ScopeUser
		if sys.IsElevated() {
			scope = ScopeMachine
		}
	case ScopeUser, ScopeMachine:
		scope = strings.ToLower(scope)
	default:
		return Layout{}, fmt.Errorf("unknown scope %q (use user or machine)", scope)
	}
	need := func(k string) (string, error) {
		if v := sys.Getenv(k); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("%%%s%% is not set", k)
	}
	l := Layout{Scope: scope}
	if scope == ScopeMachine {
		pd, err := need("ProgramData")
		if err != nil {
			return l, err
		}
		l.EnvFile = filepath.Join(pd, "winget-go", config.EnvFileName)
		if dir == "" {
			pf, err := need("ProgramFiles")
			if err != nil {
				return l, err
			}
			dir = filepath.Join(pf, "winget-go")
		}
	} else {
		ad, err := need("APPDATA")
		if err != nil {
			return l, err
		}
		l.EnvFile = filepath.Join(ad, "winget-go", config.EnvFileName)
		if dir == "" {
			la, err := need("LOCALAPPDATA")
			if err != nil {
				return l, err
			}
			dir = filepath.Join(la, "Programs", "winget-go")
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return l, err
	}
	l.Dir = abs
	return l, nil
}

// InstallOptions configure Install.
type InstallOptions struct {
	Scope    string
	Dir      string
	Source   string    // the winget-go binary to install (normally the running setup exe)
	EnvFile  string    // settings file to install, "" for none
	Settings []setting // overrides from flags, in order
	Alias    bool      // also install winget.exe
	NoPath   bool
	DryRun   bool
	Version  string
	Out      io.Writer
}

// Install installs or reconfigures winget-go.
func Install(sys System, o InstallOptions) (Layout, error) {
	l, err := Resolve(sys, o.Scope, o.Dir)
	if err != nil {
		return l, err
	}
	if !o.DryRun {
		if !sys.IsWindows() {
			return l, errors.New("winget-go-setup installs on Windows only; on other systems copy the winget-go binary yourself (or use --dry-run)")
		}
		if l.Machine() && !sys.IsElevated() {
			return l, errors.New("a machine-wide install needs an elevated prompt; run as administrator or pass --scope user")
		}
	}
	env, err := planEnv(o.EnvFile, l.EnvFile, o.Settings)
	if err != nil {
		return l, err
	}

	exe := filepath.Join(l.Dir, ExeName)
	out := o.Out
	fmt.Fprintf(out, "Installing winget-go %s (%s scope)\n", o.Version, l.Scope)
	fmt.Fprintf(out, "  Folder:   %s\n", l.Dir)
	if o.Alias {
		fmt.Fprintf(out, "  Alias:    %s\n", filepath.Join(l.Dir, AliasName))
	}
	if o.NoPath {
		fmt.Fprintln(out, "  PATH:     unchanged (--no-path)")
	} else {
		fmt.Fprintf(out, "  PATH:     %s PATH\n", map[bool]string{true: "system", false: "user"}[l.Machine()])
	}
	if env.content != nil {
		fmt.Fprintf(out, "  Settings: %s (%s)\n", l.EnvFile, env.from)
	} else if _, err := os.Stat(l.EnvFile); err == nil {
		fmt.Fprintf(out, "  Settings: %s (kept)\n", l.EnvFile)
	}
	if o.DryRun {
		if env.content != nil {
			fmt.Fprintf(out, "\n%s would contain:\n%s", l.EnvFile, env.content)
		}
		fmt.Fprintln(out, "\nDry run: nothing was changed.")
		return l, nil
	}

	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return l, err
	}
	if l.Machine() {
		// The folder goes on the system PATH and admins and SYSTEM run
		// from it, so a standard user must not be able to write there.
		// A custom --dir would otherwise inherit e.g. C:\'s "Users may
		// modify" permission.
		if err := sys.RestrictToAdmins(l.Dir); err != nil {
			return l, fmt.Errorf("secure %s: %w", l.Dir, err)
		}
	}
	if err := installFile(sys, o.Source, exe, false); err != nil {
		return l, fmt.Errorf("install %s: %w", exe, err)
	}
	if err := installFile(sys, exe, filepath.Join(l.Dir, SetupName), true); err != nil {
		return l, fmt.Errorf("install uninstaller: %w", err)
	}
	alias := filepath.Join(l.Dir, AliasName)
	if o.Alias {
		if err := installFile(sys, exe, alias, true); err != nil {
			return l, fmt.Errorf("create alias: %w", err)
		}
	} else if err := removeFile(sys, alias); err != nil {
		// A reinstall without --alias drops an earlier alias.
		return l, fmt.Errorf("remove alias: %w", err)
	}

	if env.content != nil {
		if err := os.MkdirAll(filepath.Dir(l.EnvFile), 0o755); err != nil {
			return l, err
		}
		if l.Machine() {
			// %ProgramData% lets users create folders; one created ahead
			// of us must not let them plant machine-wide settings.
			if err := sys.RestrictToAdmins(filepath.Dir(l.EnvFile)); err != nil {
				return l, fmt.Errorf("secure %s: %w", filepath.Dir(l.EnvFile), err)
			}
		}
		if err := writeEnv(l.EnvFile, env.content); err != nil {
			return l, err
		}
	}
	if !o.NoPath {
		if _, err := sys.AddToPath(l.Dir, l.Machine()); err != nil {
			return l, fmt.Errorf("add to PATH: %w", err)
		}
	}
	if err := sys.WriteUninstallEntry(l.Machine(), ARPKey, arpEntry(l, o.Version)); err != nil {
		return l, fmt.Errorf("register in Apps & Features: %w", err)
	}

	fmt.Fprintln(out, "Done. Open a new terminal to pick up the PATH change.")
	if o.Alias {
		fmt.Fprintln(out, "`winget` now runs winget-go, which hands commands to native winget when it is installed.")
	}
	return l, nil
}

// arpEntry is the Apps & Features entry for an install.
func arpEntry(l Layout, version string) platform.UninstallEntry {
	exe := filepath.Join(l.Dir, ExeName)
	scopeArg := " uninstall --scope " + l.Scope + ` --dir "` + l.Dir + `"`
	setupExe := `"` + filepath.Join(l.Dir, SetupName) + `"`
	return platform.UninstallEntry{
		DisplayName: "winget-go", DisplayVersion: version, Publisher: "winget-go",
		InstallLocation: l.Dir, DisplayIcon: exe,
		UninstallString:      setupExe + scopeArg,
		QuietUninstallString: setupExe + scopeArg + " --silent",
		URLInfoAbout:         homepage,
		EstimatedSizeKB:      sizeKB(exe),
	}
}

// Update replaces the winget-go binary that exe belongs to with
// newBinary, for self-update. exe is the running executable (symlinks
// resolved).
//
//   - In a folder made by the installer (it holds winget-go-setup.exe),
//     winget-go.exe is replaced, the uninstaller and any winget.exe alias
//     are linked to it again, and the Apps & Features version is updated.
//     Which scope owns the folder comes from the Apps & Features entries;
//     a machine install needs an elevated prompt.
//   - Anywhere else (an unzipped or untarred copy), exe alone is replaced.
//
// Settings files are never touched.
func Update(sys System, exe, newBinary, version string) error {
	dir := filepath.Dir(exe)
	if !hasFile(dir, SetupName) || !hasFile(dir, ExeName) {
		if err := installFile(sys, newBinary, exe, false); err != nil {
			return writeHint(err)
		}
		return nil
	}
	var owner *Layout
	for _, machine := range []bool{true, false} {
		if loc := sys.UninstallLocation(machine, ARPKey); loc != "" && sameDir(loc, dir) {
			l := Layout{Scope: map[bool]string{true: ScopeMachine, false: ScopeUser}[machine], Dir: dir}
			owner = &l
			break
		}
	}
	if owner != nil && owner.Machine() && !sys.IsElevated() {
		return errors.New("winget-go is installed machine-wide; run self-update from an elevated prompt")
	}
	main := filepath.Join(dir, ExeName)
	if err := installFile(sys, newBinary, main, false); err != nil {
		return writeHint(err)
	}
	links := []string{SetupName}
	if hasFile(dir, AliasName) {
		links = append(links, AliasName)
	}
	for _, name := range links {
		if err := installFile(sys, main, filepath.Join(dir, name), true); err != nil {
			return fmt.Errorf("relink %s: %w", name, err)
		}
	}
	if owner != nil {
		if err := sys.WriteUninstallEntry(owner.Machine(), ARPKey, arpEntry(*owner, version)); err != nil {
			return fmt.Errorf("update Apps & Features entry: %w", err)
		}
	}
	return nil
}

// writeHint explains a permission error when replacing the binary.
func writeHint(err error) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w (run self-update with the rights that installed winget-go, e.g. an elevated prompt or sudo)", err)
	}
	return err
}

func sameDir(a, b string) bool {
	return strings.EqualFold(filepath.Clean(strings.TrimRight(a, `\/`)), filepath.Clean(strings.TrimRight(b, `\/`)))
}

// UninstallOptions configure Uninstall.
type UninstallOptions struct {
	Scope  string
	Dir    string
	Purge  bool // also delete the settings file
	DryRun bool
	Out    io.Writer
}

// Uninstall removes winget-go's files, PATH entry and Apps & Features
// entry. The settings file stays unless Purge is set. The cache and
// install records under %LOCALAPPDATA%\winget-go are never touched.
func Uninstall(sys System, o UninstallOptions) error {
	l, err := Resolve(sys, o.Scope, o.Dir)
	if err != nil {
		return err
	}
	if !o.DryRun {
		if !sys.IsWindows() {
			return errors.New("winget-go-setup uninstalls on Windows only")
		}
		if l.Machine() && !sys.IsElevated() {
			return errors.New("removing a machine-wide install needs an elevated prompt")
		}
	}
	out := o.Out
	fmt.Fprintf(out, "Uninstalling winget-go (%s scope) from %s\n", l.Scope, l.Dir)
	files := []string{AliasName, ExeName, SetupName}
	olds, _ := filepath.Glob(filepath.Join(l.Dir, "*.exe.old-*"))
	if o.DryRun {
		for _, f := range files {
			fmt.Fprintf(out, "  would remove %s\n", filepath.Join(l.Dir, f))
		}
		if o.Purge {
			fmt.Fprintf(out, "  would remove %s\n", l.EnvFile)
		}
		fmt.Fprintln(out, "Dry run: nothing was changed.")
		return nil
	}

	var errs []error
	if _, err := sys.RemoveFromPath(l.Dir, l.Machine()); err != nil {
		errs = append(errs, fmt.Errorf("remove from PATH: %w", err))
	}
	if err := sys.DeleteUninstallEntry(l.Machine(), ARPKey); err != nil {
		errs = append(errs, fmt.Errorf("remove Apps & Features entry: %w", err))
	}
	for _, f := range files {
		if err := removeFile(sys, filepath.Join(l.Dir, f)); err != nil {
			errs = append(errs, err)
		}
	}
	for _, f := range olds {
		_ = removeFile(sys, f)
	}
	// Only our own files were removed; a folder that still holds
	// something else (e.g. a custom --dir) is left in place.
	_ = os.Remove(l.Dir)
	if o.Purge {
		for _, f := range []string{l.EnvFile, l.EnvFile + ".bak"} {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		_ = os.Remove(filepath.Dir(l.EnvFile))
	} else if _, err := os.Stat(l.EnvFile); err == nil {
		fmt.Fprintf(out, "Kept settings %s (use --purge to remove).\n", l.EnvFile)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	fmt.Fprintln(out, "Done.")
	return nil
}

// installFile puts src at dst. With link set, it tries a hard link
// first (the alias and uninstaller cost no space and always match the
// installed binary), falling back to a copy. A dst that is in use (a
// running winget-go) is renamed out of the way first.
func installFile(sys System, src, dst string, link bool) error {
	si, err := os.Stat(src)
	if err != nil {
		return err
	}
	if di, err := os.Stat(dst); err == nil && os.SameFile(si, di) {
		return nil // already in place, e.g. setup re-run from the install folder
	}
	if link {
		if err := removeFile(sys, dst); err != nil {
			return err
		}
		if err := os.Link(src, dst); err == nil {
			return nil
		}
	}
	// Copy first, so a failed copy leaves the old file in place. Renaming
	// over dst is atomic on Unix; Windows refuses it for a running
	// executable, which removeFile then moves out of the way.
	tmp := dst + ".new"
	if err := copyFile(src, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	}
	if err := removeFile(sys, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// removeFile deletes path. Windows refuses to delete a running
// executable but lets it be renamed, so a file in use is moved to the
// temp folder (or, across volumes, next to itself as <name>.old-<n>)
// and scheduled for deletion at the next restart. That needs admin
// rights; otherwise the temp folder or a later install cleans it up.
func removeFile(sys System, path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	for _, dir := range []string{os.TempDir(), filepath.Dir(path)} {
		for n := 0; n < 100; n++ {
			old := filepath.Join(dir, fmt.Sprintf("%s.old-%d", filepath.Base(path), n))
			if _, err := os.Lstat(old); err == nil && os.Remove(old) != nil {
				continue
			}
			if os.Rename(path, old) == nil {
				_ = sys.DeleteOnReboot(old)
				return nil
			}
			break // rename itself fails here (e.g. another volume): next dir
		}
	}
	return fmt.Errorf("remove %s: %w", path, err)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// writeEnv replaces the settings file, keeping the previous one as .bak.
func writeEnv(file string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil {
		if string(old) == string(content) {
			return nil
		}
		if err := os.WriteFile(file+".bak", old, 0o644); err != nil {
			return err
		}
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, content, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func sizeKB(file string) uint32 {
	fi, err := os.Stat(file)
	if err != nil {
		return 0
	}
	return uint32((fi.Size() + 1023) / 1024)
}
