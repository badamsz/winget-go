package exclude

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"winget-go/internal/platform"
)

// Winget-AutoUpdate (WAU, github.com/Romanitho/Winget-AutoUpdate) keeps
// its own list of apps it must not upgrade. With WINGET_GO_WAU set,
// winget-go reads that list the way WAU's Get-ExcludedApps does: the
// first of these that exists wins.
//
//  1. GPO: the values of HKLM\SOFTWARE\Policies\Romanitho\Winget-AutoUpdate\BlackList
//  2. <WAU dir>\excluded_apps.txt (also where WAU syncs a WAU_ListPath list to)
//  3. <WAU dir>\config\default_excluded_apps.txt
//
// Entries are Ids matched with PowerShell -like, i.e. case-insensitive
// globs, which is what the exclusion list already does. They never get
// the "name:" treatment.
const (
	wauGPOKey    = `SOFTWARE\Policies\Romanitho\Winget-AutoUpdate\BlackList`
	wauConfigKey = `SOFTWARE\Romanitho\Winget-AutoUpdate`
	wauSetting   = "WINGET_GO_WAU"
)

// Hooks for tests; the real ones read the Windows registry.
var (
	wauGPO         = func() ([]string, bool, error) { return platform.MachineRegistryStrings(wauGPOKey) }
	wauInstallPath = func() string { return platform.MachineRegistryString(wauConfigKey, "InstallLocation") }
)

// wauMode interprets WINGET_GO_WAU: "" when off, "auto" to locate WAU,
// otherwise a WAU install directory or a list file.
func wauMode() string {
	v := strings.TrimSpace(os.Getenv(wauSetting))
	switch strings.ToLower(v) {
	case "", "0", "false", "no", "off":
		return ""
	case "1", "true", "yes", "on", "auto":
		return "auto"
	}
	return v
}

// wauDir finds the WAU install directory.
func wauDir() string {
	if d := strings.TrimSpace(wauInstallPath()); d != "" {
		return d
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		d := filepath.Join(pf, "Winget-AutoUpdate")
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return ""
}

// addWAU appends WAU's exclusions. A missing WAU install is a warning,
// not an error, so one env file can serve machines with and without WAU.
func (l *List) addWAU() error {
	mode := wauMode()
	if mode == "" {
		return nil
	}
	dir := mode
	if mode == "auto" {
		dir = wauDir()
	} else if fi, err := os.Stat(mode); err != nil {
		return fmt.Errorf("%s: %w", wauSetting, err)
	} else if !fi.IsDir() {
		ids, err := readWAUFile(mode)
		if err != nil {
			return err
		}
		return l.addIDs("WAU "+mode, ids)
	}

	// GPO wins over the files, as in WAU itself.
	if ids, ok, err := wauGPO(); err != nil {
		return fmt.Errorf("WAU GPO blacklist: %w", err)
	} else if ok {
		return l.addIDs(`WAU GPO BlackList`, ids)
	}
	if dir == "" {
		l.warnings = append(l.warnings, wauSetting+" is set but Winget-AutoUpdate was not found; no WAU exclusions apply")
		return nil
	}
	for _, f := range []string{
		filepath.Join(dir, "excluded_apps.txt"),
		filepath.Join(dir, "config", "default_excluded_apps.txt"),
	} {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		ids, err := readWAUFile(f)
		if err != nil {
			return err
		}
		return l.addIDs("WAU "+f, ids)
	}
	l.warnings = append(l.warnings, fmt.Sprintf("%s: no WAU exclusion list in %s", wauSetting, dir))
	return nil
}

// readWAUFile reads one Id (or Id glob) per line. WAU has no comment
// syntax, but Ids never contain "#", so "#" lines are skipped as well.
func readWAUFile(file string) ([]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("WAU exclusion list: %w", err)
	}
	defer f.Close()
	var ids []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF"))
		if s != "" && !strings.HasPrefix(s, "#") {
			ids = append(ids, s)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("WAU exclusion list %s: %w", file, err)
	}
	return ids, nil
}

// addIDs appends Id globs without "name:" parsing.
func (l *List) addIDs(origin string, ids []string) error {
	for _, raw := range ids {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		p := pattern{raw: raw, glob: strings.ToLower(raw), origin: origin}
		if !validGlob(p.glob) {
			return fmt.Errorf("%s: invalid exclusion pattern %q", origin, raw)
		}
		l.patterns = append(l.patterns, p)
	}
	return nil
}
