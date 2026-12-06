package exclude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWAU replaces the registry hooks for one test.
func fakeWAU(t *testing.T, gpo []string, gpoExists bool, installDir string) {
	t.Helper()
	oldGPO, oldDir := wauGPO, wauInstallPath
	wauGPO = func() ([]string, bool, error) { return gpo, gpoExists, nil }
	wauInstallPath = func() string { return installDir }
	t.Cleanup(func() { wauGPO, wauInstallPath = oldGPO, oldDir })
	t.Setenv("WINGET_GO_EXCLUDE", "")
	t.Setenv("WINGET_GO_EXCLUDE_FILE", "")
	t.Setenv("ProgramFiles", t.TempDir())
}

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func excluded(t *testing.T, l *List, id string) bool {
	t.Helper()
	_, ok := l.Match(id, "")
	return ok
}

// wauInstall creates a WAU directory with both list files.
func wauInstall(t *testing.T, local bool) string {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config", "default_excluded_apps.txt"), "Google.Chrome*\r\nMicrosoft.Edge*\r\n")
	if local {
		write(t, filepath.Join(dir, "excluded_apps.txt"), "\uFEFFMozilla.Firefox*\r\n  Git.Git  \r\n\r\n")
	}
	return dir
}

func TestWAUOffByDefault(t *testing.T) {
	fakeWAU(t, []string{"Gpo.App"}, true, wauInstall(t, true))
	for _, v := range []string{"", "0", "off"} {
		t.Setenv("WINGET_GO_WAU", v)
		l, err := Load(Options{})
		if err != nil || l.Len() != 0 || Configured() {
			t.Fatalf("WINGET_GO_WAU=%q: len=%d err=%v configured=%v", v, l.Len(), err, Configured())
		}
	}
}

func TestWAULocalFileBeatsDefault(t *testing.T) {
	fakeWAU(t, nil, false, wauInstall(t, true))
	t.Setenv("WINGET_GO_WAU", "1")
	if !Configured() {
		t.Fatal("WINGET_GO_WAU=1 must count as configured exclusions")
	}
	l, err := Load(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !excluded(t, l, "mozilla.firefox.ESR") || !excluded(t, l, "Git.Git") {
		t.Errorf("local list not applied: %v", l.Patterns())
	}
	if excluded(t, l, "Google.Chrome") {
		t.Error("default list must be ignored when excluded_apps.txt exists")
	}
	if !strings.Contains(l.Patterns()[0], "excluded_apps.txt") {
		t.Errorf("origin should name the file: %v", l.Patterns())
	}
}

func TestWAUDefaultFile(t *testing.T) {
	fakeWAU(t, nil, false, wauInstall(t, false))
	t.Setenv("WINGET_GO_WAU", "auto")
	l, err := Load(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !excluded(t, l, "Google.Chrome.Beta") || !excluded(t, l, "Microsoft.Edge") || l.Len() != 2 {
		t.Errorf("default list not applied: %v", l.Patterns())
	}
}

func TestWAUGPOWins(t *testing.T) {
	fakeWAU(t, []string{" Gpo.App ", "Other.*"}, true, wauInstall(t, true))
	t.Setenv("WINGET_GO_WAU", "true")
	l, err := Load(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !excluded(t, l, "gpo.app") || !excluded(t, l, "Other.Thing") || excluded(t, l, "Git.Git") {
		t.Errorf("GPO list must replace the files: %v", l.Patterns())
	}
	// An empty BlackList key still wins, as in WAU.
	fakeWAU(t, nil, true, wauInstall(t, true))
	if l, _ = Load(Options{}); l.Len() != 0 {
		t.Errorf("empty GPO key should yield no patterns: %v", l.Patterns())
	}
}

func TestWAUProgramFilesFallback(t *testing.T) {
	fakeWAU(t, nil, false, "")
	pf := t.TempDir()
	t.Setenv("ProgramFiles", pf)
	write(t, filepath.Join(pf, "Winget-AutoUpdate", "excluded_apps.txt"), "Pf.App\n")
	t.Setenv("WINGET_GO_WAU", "1")
	l, err := Load(Options{})
	if err != nil || !excluded(t, l, "Pf.App") {
		t.Fatalf("fallback not used: %v %v", l.Patterns(), err)
	}
}

func TestWAUNotFoundWarns(t *testing.T) {
	fakeWAU(t, nil, false, "")
	t.Setenv("WINGET_GO_WAU", "1")
	l, err := Load(Options{})
	if err != nil || l.Len() != 0 || len(l.Warnings()) != 1 {
		t.Fatalf("len=%d warnings=%v err=%v", l.Len(), l.Warnings(), err)
	}
}

func TestWAUExplicitPath(t *testing.T) {
	dir := wauInstall(t, false)
	fakeWAU(t, []string{"Gpo.App"}, true, "")

	// A file is used as is, without looking at the GPO.
	file := filepath.Join(t.TempDir(), "excluded_apps.txt")
	write(t, file, "Share.App\nname:Literal\n")
	t.Setenv("WINGET_GO_WAU", file)
	l, err := Load(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !excluded(t, l, "Share.App") || excluded(t, l, "Gpo.App") {
		t.Errorf("explicit file: %v", l.Patterns())
	}
	if _, ok := l.Match("x", "Literal"); ok {
		t.Error(`WAU entries are Ids; "name:" must not switch to name matching`)
	}

	// A directory is searched like a WAU install, GPO first.
	t.Setenv("WINGET_GO_WAU", dir)
	if l, _ = Load(Options{}); !excluded(t, l, "Gpo.App") {
		t.Errorf("explicit dir should still honour the GPO: %v", l.Patterns())
	}
	fakeWAU(t, nil, false, "")
	if l, _ = Load(Options{}); !excluded(t, l, "Google.Chrome") {
		t.Errorf("explicit dir: %v", l.Patterns())
	}

	t.Setenv("WINGET_GO_WAU", filepath.Join(dir, "missing"))
	if _, err := Load(Options{}); err == nil {
		t.Error("a missing explicit path must be an error")
	}
	if l, err := Load(Options{Disable: true}); err != nil || l.Len() != 0 {
		t.Error("--no-exclude must also drop WAU exclusions")
	}
}
