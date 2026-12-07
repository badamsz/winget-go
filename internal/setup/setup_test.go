package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"winget-go/internal/config"
	"winget-go/internal/exclude"
	"winget-go/internal/platform"
)

// fakeSys records what would happen to the registry.
type fakeSys struct {
	windows, elevated bool
	env               map[string]string
	path              map[bool][]string // machine -> entries
	arp               map[bool]*platform.UninstallEntry
	secured           []string
}

func newFakeSys(t *testing.T) *fakeSys {
	root := t.TempDir()
	env := map[string]string{}
	for _, k := range []string{"ProgramFiles", "ProgramData", "APPDATA", "LOCALAPPDATA"} {
		env[k] = filepath.Join(root, k)
	}
	return &fakeSys{windows: true, env: env, path: map[bool][]string{}, arp: map[bool]*platform.UninstallEntry{}}
}

func (f *fakeSys) IsWindows() bool          { return f.windows }
func (f *fakeSys) IsElevated() bool         { return f.elevated }
func (f *fakeSys) Getenv(key string) string { return f.env[key] }
func (f *fakeSys) AddToPath(dir string, machine bool) (bool, error) {
	if slices.Contains(f.path[machine], dir) {
		return false, nil
	}
	f.path[machine] = append(f.path[machine], dir)
	return true, nil
}
func (f *fakeSys) RemoveFromPath(dir string, machine bool) (bool, error) {
	n := len(f.path[machine])
	f.path[machine] = slices.DeleteFunc(f.path[machine], func(p string) bool { return p == dir })
	return n != len(f.path[machine]), nil
}
func (f *fakeSys) WriteUninstallEntry(machine bool, key string, e platform.UninstallEntry) error {
	f.arp[machine] = &e
	return nil
}
func (f *fakeSys) DeleteUninstallEntry(machine bool, key string) error {
	delete(f.arp, machine)
	return nil
}
func (f *fakeSys) DeleteOnReboot(string) error { return nil }
func (f *fakeSys) UninstallLocation(machine bool, key string) string {
	if e := f.arp[machine]; e != nil {
		return e.InstallLocation
	}
	return ""
}
func (f *fakeSys) RestrictToAdmins(dir string) error {
	f.secured = append(f.secured, dir)
	return nil
}

// fakeBinary stands in for the winget-go executable being installed.
func fakeBinary(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeFile(t *testing.T, p, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	if err1 != nil || err2 != nil {
		t.Fatalf("stat: %v %v", err1, err2)
	}
	return os.SameFile(ai, bi)
}

// settingsOf loads an env file the way winget-go does.
func settingsOf(t *testing.T, file string) map[string]string {
	t.Helper()
	pairs, err := config.ParseEnvFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, kv := range pairs {
		m[kv[0]] = kv[1]
	}
	return m
}

func TestIsSetupName(t *testing.T) {
	for name, want := range map[string]bool{
		`C:\x\winget-go-setup.exe`:                       true,
		`C:\dl\WINGET-GO-SETUP-v1.1.0-windows-amd64.exe`: true,
		"/tmp/winget-go-setup":                           true,
		`C:\x\winget-go.exe`:                             false,
		`C:\x\winget.exe`:                                false,
	} {
		if got := IsSetupName(name); got != want {
			t.Errorf("IsSetupName(%s) = %v", name, got)
		}
	}
}

func TestResolve(t *testing.T) {
	sys := newFakeSys(t)
	l, err := Resolve(sys, "", "")
	if err != nil || l.Scope != ScopeUser ||
		l.Dir != filepath.Join(sys.env["LOCALAPPDATA"], "Programs", "winget-go") ||
		l.EnvFile != filepath.Join(sys.env["APPDATA"], "winget-go", "winget-go.env") {
		t.Fatalf("user default: %+v %v", l, err)
	}
	sys.elevated = true
	l, err = Resolve(sys, "", "")
	if err != nil || l.Scope != ScopeMachine ||
		l.Dir != filepath.Join(sys.env["ProgramFiles"], "winget-go") ||
		l.EnvFile != filepath.Join(sys.env["ProgramData"], "winget-go", "winget-go.env") {
		t.Fatalf("machine default: %+v %v", l, err)
	}
	custom := t.TempDir()
	if l, _ = Resolve(sys, "User", custom); l.Scope != ScopeUser || l.Dir != custom {
		t.Fatalf("explicit: %+v", l)
	}
	if _, err := Resolve(sys, "global", ""); err == nil {
		t.Error("unknown scope must fail")
	}
}

func TestInstallUserScopeWithAlias(t *testing.T) {
	sys := newFakeSys(t)
	src := fakeBinary(t, "winget-go-setup-v9.9.9-windows-amd64.exe", "binary v1")
	var out bytes.Buffer
	l, err := Install(sys, InstallOptions{
		Source: src, Alias: true, Version: "9.9.9", Out: &out,
		Settings: []setting{{"WINGET_GO_BACKEND", "portable"}, {"WINGET_GO_EXCLUDE", "Microsoft.Edge*\nGoogle.Chrome"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(l.Dir, ExeName)
	if read(t, exe) != "binary v1" {
		t.Fatal("binary not installed")
	}
	for _, link := range []string{SetupName, AliasName} {
		if !sameFile(t, exe, filepath.Join(l.Dir, link)) {
			t.Errorf("%s should be a hard link to %s", link, ExeName)
		}
	}
	if len(sys.secured) != 0 {
		t.Errorf("user-scope folders must keep their permissions: %v", sys.secured)
	}
	if !slices.Equal(sys.path[false], []string{l.Dir}) || len(sys.path[true]) != 0 {
		t.Errorf("PATH: %v", sys.path)
	}
	e := sys.arp[false]
	if e == nil || e.DisplayVersion != "9.9.9" || e.InstallLocation != l.Dir ||
		!strings.Contains(e.UninstallString, SetupName+`" uninstall --scope user`) ||
		!strings.HasSuffix(e.QuietUninstallString, " --silent") {
		t.Fatalf("ARP entry: %+v", e)
	}

	s := settingsOf(t, l.EnvFile)
	if s["WINGET_GO_BACKEND"] != "portable" || s["WINGET_GO_EXCLUDE"] != "Microsoft.Edge*\nGoogle.Chrome" {
		t.Fatalf("settings: %q", s)
	}
	ex := &exclude.List{}
	if err := ex.Add("t", exclude.Split(s["WINGET_GO_EXCLUDE"])...); err != nil || ex.Len() != 2 {
		t.Fatalf("exclusions from the written file: %v %v", ex.Patterns(), err)
	}
	if !strings.Contains(out.String(), "Alias:") {
		t.Errorf("summary should mention the alias:\n%s", out.String())
	}
}

func TestReinstallKeepsSettingsAndDropsAlias(t *testing.T) {
	sys := newFakeSys(t)
	l, err := Install(sys, InstallOptions{
		Source: fakeBinary(t, "s.exe", "v1"), Alias: true, Out: &bytes.Buffer{},
		Settings: []setting{{"WINGET_GO_LOCALE", "de-DE"}, {"WINGET_GO_GITHUB", "1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// No settings flags: the file is left exactly as it is.
	before := read(t, l.EnvFile)
	if _, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v2"), Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(l.Dir, ExeName)) != "v2" || read(t, l.EnvFile) != before {
		t.Fatal("upgrade must replace the binary and keep the settings")
	}
	if exists(filepath.Join(l.Dir, AliasName)) {
		t.Error("reinstall without --alias must remove winget.exe")
	}
	if len(sys.path[false]) != 1 {
		t.Errorf("PATH must not be added twice: %v", sys.path[false])
	}

	// A flag changes one key; the others survive, an empty value removes one.
	if _, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v2"), Out: &bytes.Buffer{},
		Settings: []setting{{"WINGET_GO_LOCALE", "fr-FR"}, {"WINGET_GO_GITHUB", ""}}}); err != nil {
		t.Fatal(err)
	}
	s := settingsOf(t, l.EnvFile)
	if s["WINGET_GO_LOCALE"] != "fr-FR" || len(s) != 1 {
		t.Fatalf("merged settings: %q", s)
	}
	if read(t, l.EnvFile+".bak") == read(t, l.EnvFile) {
		t.Error("the previous settings should be kept as .bak")
	}
}

func TestInstallFromInstalledSetup(t *testing.T) {
	// Re-running the installed winget-go-setup.exe (a hard link to the
	// installed binary) must not fail on copying a file onto itself.
	sys := newFakeSys(t)
	l, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), Out: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(l.Dir, SetupName)
	if _, err := Install(sys, InstallOptions{Source: self, Alias: true, Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(l.Dir, AliasName)) != "v1" {
		t.Error("alias missing")
	}
}

func TestSuppliedEnvFile(t *testing.T) {
	sys := newFakeSys(t)
	supplied := writeFile(t, filepath.Join(t.TempDir(), "winget-go.env"),
		"# company settings\nWINGET_GO_BACKEND=portable\nWINGET_GO_EXCLUDE=\"\n  Mozilla.Firefox*  # self-updating\n\"\n")
	l, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), EnvFile: supplied, Out: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, l.EnvFile) != read(t, supplied) {
		t.Fatal("a supplied file without overrides must be copied verbatim")
	}

	// With an override the file is re-rendered with the supplied values.
	if _, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), EnvFile: supplied, Out: &bytes.Buffer{},
		Settings: []setting{{"WINGET_GO_BACKEND", "auto"}}}); err != nil {
		t.Fatal(err)
	}
	s := settingsOf(t, l.EnvFile)
	if s["WINGET_GO_BACKEND"] != "auto" || !strings.Contains(s["WINGET_GO_EXCLUDE"], "Mozilla.Firefox*") {
		t.Fatalf("settings: %q", s)
	}
}

func TestSettingsValidation(t *testing.T) {
	sys := newFakeSys(t)
	src := fakeBinary(t, "s.exe", "v1")
	bad := [][]setting{
		{{"PATH", `C:\evil`}},
		{{"WINGET_GO_BACKEND", "docker"}},
		{{"WINGET_GO_AUTOUPDATE_MINUTES", "-5"}},
		{{"WINGET_GO_EXCLUDE", "ok.*, bad["}},
		{{"WINGET_GO_ENV_FILE", `C:\x.env`}},
	}
	for _, s := range bad {
		if _, err := Install(sys, InstallOptions{Source: src, Settings: s, Out: &bytes.Buffer{}}); err == nil {
			t.Errorf("%v should be rejected", s)
		}
	}
	supplied := writeFile(t, filepath.Join(t.TempDir(), "x.env"), "HTTP_PROXY=http://x\n")
	if _, err := Install(sys, InstallOptions{Source: src, EnvFile: supplied, Out: &bytes.Buffer{}}); err == nil {
		t.Error("a supplied file with foreign keys should be rejected")
	}
	if exists(filepath.Join(sys.env["LOCALAPPDATA"], "Programs", "winget-go")) {
		t.Error("nothing may be installed when the settings are invalid")
	}
}

func TestRenderRoundTrip(t *testing.T) {
	in := []setting{
		{"WINGET_GO_EXCLUDE_FILE", `C:\new\list.txt;\\server\share\t.txt`},
		{"WINGET_GO_EXCLUDE", "A.*\nname:Say \"hi\"\n"},
		{"GITHUB_TOKEN", "ghp_x#y"},
	}
	f := writeFile(t, filepath.Join(t.TempDir(), "r.env"), render(in))
	got := settingsOf(t, f)
	for _, s := range in {
		if got[s.key] != s.value {
			t.Errorf("%s: got %q, want %q", s.key, got[s.key], s.value)
		}
	}
}

func TestMerge(t *testing.T) {
	got := merge(
		[]setting{{"WINGET_GO_BACKEND", "native"}, {"WINGET_GO_EXCLUDE", "A"}, {"WINGET_GO_BACKEND", "portable"}, {"WINGET_GO_EXCLUDE", "B"}},
		[]setting{{"WINGET_GO_LOCALE", "en-GB"}},
	)
	want := []setting{{"WINGET_GO_BACKEND", "native"}, {"WINGET_GO_EXCLUDE", "A\nB"}, {"WINGET_GO_LOCALE", "en-GB"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestInstallGuards(t *testing.T) {
	sys := newFakeSys(t)
	src := fakeBinary(t, "s.exe", "v1")
	if _, err := Install(sys, InstallOptions{Scope: ScopeMachine, Source: src, Out: &bytes.Buffer{}}); err == nil {
		t.Error("machine scope without elevation must fail")
	}
	sys.windows = false
	if _, err := Install(sys, InstallOptions{Source: src, Out: &bytes.Buffer{}}); err == nil {
		t.Error("installing off Windows must fail")
	}
	var out bytes.Buffer
	l, err := Install(sys, InstallOptions{Scope: ScopeMachine, Source: src, DryRun: true, Out: &out,
		Settings: []setting{{"WINGET_GO_BACKEND", "portable"}}})
	if err != nil {
		t.Fatal(err)
	}
	if exists(l.Dir) || exists(l.EnvFile) || len(sys.arp) != 0 {
		t.Error("dry run changed something")
	}
	if !strings.Contains(out.String(), `WINGET_GO_BACKEND="portable"`) {
		t.Errorf("dry run should print the settings file:\n%s", out.String())
	}
}

func TestUninstall(t *testing.T) {
	sys := newFakeSys(t)
	sys.elevated = true
	l, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), Alias: true, Out: &bytes.Buffer{},
		Settings: []setting{{"WINGET_GO_BACKEND", "portable"}}})
	if err != nil || l.Scope != ScopeMachine {
		t.Fatal(l, err)
	}
	if !slices.Equal(sys.secured, []string{l.Dir, filepath.Dir(l.EnvFile)}) {
		t.Errorf("machine folders must be restricted to admins: %v", sys.secured)
	}
	var out bytes.Buffer
	if err := Uninstall(sys, UninstallOptions{Out: &out}); err != nil {
		t.Fatal(err)
	}
	if exists(l.Dir) || len(sys.path[true]) != 0 || sys.arp[true] != nil {
		t.Fatalf("leftovers: dir=%v path=%v arp=%v", exists(l.Dir), sys.path, sys.arp)
	}
	if !exists(l.EnvFile) || !strings.Contains(out.String(), "--purge") {
		t.Error("settings must be kept without --purge")
	}
	if err := Uninstall(sys, UninstallOptions{Purge: true, Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if exists(l.EnvFile) {
		t.Error("--purge must remove the settings file")
	}
}

func TestUninstallKeepsForeignFiles(t *testing.T) {
	sys := newFakeSys(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "other-tool.exe"), "x")
	if _, err := Install(sys, InstallOptions{Dir: dir, Source: fakeBinary(t, "s.exe", "v1"), Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(sys, UninstallOptions{Dir: dir, Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(dir, "other-tool.exe")) || exists(filepath.Join(dir, ExeName)) {
		t.Error("only winget-go's own files may be removed")
	}
}

func TestCLI(t *testing.T) {
	sys := newFakeSys(t)
	share := t.TempDir()
	self := writeFile(t, filepath.Join(share, "winget-go-setup-v1.2.3-windows-amd64.exe"), "bin")
	writeFile(t, filepath.Join(share, "winget-go.env"), "WINGET_GO_LOCALE=nl-NL\n")
	var stdout, stderr bytes.Buffer
	paused := false
	e := Env{Sys: sys, Self: self, Stdout: &stdout, Stderr: &stderr, Pause: func() { paused = true }}

	code := Run(e, []string{"--alias", "--exclude", "A.*", "--exclude", "B.B", "--wau", "--github", "--backend", "portable", "--set", "GITHUB_TOKEN=t"})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !paused {
		t.Error("an interactive run should pause")
	}
	l, _ := Resolve(sys, "", "")
	s := settingsOf(t, l.EnvFile)
	want := map[string]string{
		"WINGET_GO_LOCALE": "nl-NL", "WINGET_GO_EXCLUDE": "A.*\nB.B", "WINGET_GO_WAU": "1",
		"WINGET_GO_GITHUB": "1", "WINGET_GO_BACKEND": "portable", "GITHUB_TOKEN": "t",
	}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %q, want %q", k, s[k], v)
		}
	}
	if !strings.Contains(stdout.String(), "Using settings from") || !exists(filepath.Join(l.Dir, AliasName)) {
		t.Errorf("output:\n%s", stdout.String())
	}

	// The installed uninstaller finds its own folder; --silent prints nothing.
	stdout.Reset()
	paused = false
	e.Self = filepath.Join(l.Dir, SetupName)
	if code := Run(e, []string{"uninstall", "--silent"}); code != 0 {
		t.Fatalf("uninstall exit %d: %s", code, stderr.String())
	}
	if exists(l.Dir) || stdout.Len() != 0 || paused {
		t.Errorf("silent uninstall: dir=%v out=%q paused=%v", exists(l.Dir), stdout.String(), paused)
	}

	if code := Run(e, []string{"--set", "NOPE"}); code != 1 || !strings.Contains(stderr.String(), "KEY=VALUE") {
		t.Errorf("bad --set: exit %d, %s", code, stderr.String())
	}
}

func TestUpdateStandaloneCopy(t *testing.T) {
	sys := newFakeSys(t)
	exe := writeFile(t, filepath.Join(t.TempDir(), "winget-go"), "old")
	if err := Update(sys, exe, fakeBinary(t, "new", "new"), "1.2.0"); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new" || len(sys.arp) != 0 {
		t.Fatalf("content=%q arp=%v", read(t, exe), sys.arp)
	}
	// Windows has no execute bit (Go reports 0666); elsewhere it must stay set.
	if fi, _ := os.Stat(exe); runtime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0 {
		t.Error("the new binary must stay executable")
	}
}

func TestUpdateInstalledLayout(t *testing.T) {
	sys := newFakeSys(t)
	l, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), Alias: true, Version: "1.1.0", Out: &bytes.Buffer{},
		Settings: []setting{{"WINGET_GO_LOCALE", "de-DE"}}})
	if err != nil {
		t.Fatal(err)
	}
	settings := read(t, l.EnvFile)
	// Running through the alias must update the whole install.
	if err := Update(sys, filepath.Join(l.Dir, AliasName), fakeBinary(t, "new.exe", "v2"), "1.2.0"); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(l.Dir, ExeName)
	for _, name := range []string{ExeName, SetupName, AliasName} {
		if got := read(t, filepath.Join(l.Dir, name)); got != "v2" {
			t.Errorf("%s = %q after update", name, got)
		}
	}
	if !sameFile(t, exe, filepath.Join(l.Dir, SetupName)) || !sameFile(t, exe, filepath.Join(l.Dir, AliasName)) {
		t.Error("uninstaller and alias must be linked to the new binary")
	}
	if e := sys.arp[false]; e == nil || e.DisplayVersion != "1.2.0" || e.InstallLocation != l.Dir {
		t.Fatalf("Apps & Features entry: %+v", e)
	}
	if read(t, l.EnvFile) != settings {
		t.Error("self-update must not touch the settings")
	}
}

func TestUpdateMachineInstallNeedsElevation(t *testing.T) {
	sys := newFakeSys(t)
	sys.elevated = true
	l, err := Install(sys, InstallOptions{Source: fakeBinary(t, "s.exe", "v1"), Version: "1.1.0", Out: &bytes.Buffer{}})
	if err != nil || !l.Machine() {
		t.Fatal(l, err)
	}
	sys.elevated = false
	if err := Update(sys, filepath.Join(l.Dir, ExeName), fakeBinary(t, "new.exe", "v2"), "1.2.0"); err == nil {
		t.Fatal("updating a machine install without elevation must fail")
	}
	if read(t, filepath.Join(l.Dir, ExeName)) != "v1" || sys.arp[true].DisplayVersion != "1.1.0" {
		t.Error("nothing may change when the update is refused")
	}
}
