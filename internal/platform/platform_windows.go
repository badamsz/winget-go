//go:build windows

package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// isLocalSystem reports whether the process runs as NT AUTHORITY\SYSTEM.
func isLocalSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sys, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return false
	}
	return windows.EqualSid(u.User.Sid, sys)
}

// IsElevated reports whether the process token is elevated.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func quote(s string) string {
	if strings.ContainsAny(s, " \t\"") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

// Run starts exe with a raw argument string (passed verbatim, so switches
// like /D=C:\Program Files\X keep their exact form) and waits for it.
// With elevate set (or when Windows reports ERROR_ELEVATION_REQUIRED) it
// relaunches through UAC.
func Run(ctx context.Context, exe, args string, elevate bool) (int64, error) {
	if elevate && !IsElevated() {
		return runElevated(exe, args)
	}
	cmd := exec.CommandContext(ctx, exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: strings.TrimSpace(quote(exe) + " " + args)}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exitErr):
		return int64(uint32(exitErr.ExitCode())), nil
	case errors.Is(err, windows.ERROR_ELEVATION_REQUIRED):
		return runElevated(exe, args)
	}
	return -1, err
}

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	swShowNormal          = 1
)

var (
	shell32            = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteEx = shell32.NewProc("ShellExecuteExW")
	user32             = windows.NewLazySystemDLL("user32.dll")
	procSendMsgTimeout = user32.NewProc("SendMessageTimeoutW")

	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcList = kernel32.NewProc("GetConsoleProcessList")

	advapi32           = windows.NewLazySystemDLL("advapi32.dll")
	procRegDeleteKeyEx = advapi32.NewProc("RegDeleteKeyExW")
)

func runElevated(exe, args string) (int64, error) {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return -1, err
	}
	params, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return -1, err
	}
	info := shellExecuteInfo{
		fMask: seeMaskNoCloseProcess | seeMaskNoAsync, lpVerb: verb,
		lpFile: file, lpParameters: params, nShow: swShowNormal,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, e := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(e, windows.ERROR_CANCELLED) {
			return -1, errors.New("elevation was cancelled by the user")
		}
		return -1, fmt.Errorf("elevate %s: %w", exe, e)
	}
	if info.hProcess == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(info.hProcess)
	if _, err := windows.WaitForSingleObject(info.hProcess, windows.INFINITE); err != nil {
		return -1, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return -1, err
	}
	return int64(code), nil
}

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

// ReadARP enumerates Apps & Features entries from HKLM (64- and 32-bit
// views) and HKCU, skipping system components and update entries.
func ReadARP() ([]ARPEntry, error) {
	type loc struct {
		root  registry.Key
		name  string
		view  uint32
		scope string
	}
	locs := []loc{
		// Key prefixes follow native winget's ARP\<scope>\<arch>\ Ids.
		{registry.LOCAL_MACHINE, `Machine\X64`, registry.WOW64_64KEY, "machine"},
		{registry.LOCAL_MACHINE, `Machine\X86`, registry.WOW64_32KEY, "machine"},
		{registry.CURRENT_USER, `User\X64`, 0, "user"},
	}
	seen := map[string]bool{}
	var out []ARPEntry
	for _, l := range locs {
		k, err := registry.OpenKey(l.root, uninstallKey, registry.READ|l.view)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		for _, n := range names {
			sk, err := registry.OpenKey(k, n, registry.QUERY_VALUE|l.view)
			if err != nil {
				continue
			}
			str := func(v string) string { s, _, _ := sk.GetStringValue(v); return s }
			num := func(v string) uint64 { d, _, _ := sk.GetIntegerValue(v); return d }
			e := ARPEntry{
				Key: l.name + `\` + n, KeyName: n,
				DisplayName: str("DisplayName"), DisplayVersion: str("DisplayVersion"),
				Publisher: str("Publisher"), UninstallString: str("UninstallString"),
				QuietUninstallString: str("QuietUninstallString"), InstallLocation: str("InstallLocation"),
				WindowsInstaller: num("WindowsInstaller") == 1, Scope: l.scope,
			}
			skip := e.DisplayName == "" || num("SystemComponent") == 1 || str("ParentKeyName") != "" || str("ReleaseType") == "Update"
			sk.Close()
			dedupe := strings.ToLower(n + "|" + e.DisplayName + "|" + e.DisplayVersion)
			if skip || seen[dedupe] {
				continue
			}
			seen[dedupe] = true
			out = append(out, e)
		}
		k.Close()
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName) })
	return out, nil
}

// AddToUserPath appends dir to the user's PATH (HKCU\Environment) if it
// is not already present and notifies running programs. It returns true
// when PATH was changed.
func AddToUserPath(dir string) (bool, error) { return AddToPath(dir, false) }

const machineEnvKey = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`

// AddToPath appends dir to the user's PATH (HKCU\Environment) or, with
// machine set, the system PATH, unless it is already there. Running
// programs are notified. It returns true when PATH was changed.
func AddToPath(dir string, machine bool) (bool, error) {
	return editPath(machine, func(parts []string) ([]string, bool) {
		for _, p := range parts {
			if samePathEntry(p, dir) {
				return parts, false
			}
		}
		return append(parts, dir), true
	})
}

// RemoveFromPath drops every occurrence of dir from the user's or the
// system PATH. It returns true when PATH was changed.
func RemoveFromPath(dir string, machine bool) (bool, error) {
	return editPath(machine, func(parts []string) ([]string, bool) {
		out := parts[:0:0]
		for _, p := range parts {
			if !samePathEntry(p, dir) {
				out = append(out, p)
			}
		}
		return out, len(out) != len(parts)
	})
}

func samePathEntry(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, `\`), strings.TrimRight(b, `\`))
}

// editPath rewrites the Path value, keeping its registry type (REG_SZ or
// REG_EXPAND_SZ) so %VAR% references in other entries keep working.
func editPath(machine bool, edit func([]string) ([]string, bool)) (bool, error) {
	root, path := registry.CURRENT_USER, "Environment"
	if machine {
		root, path = registry.LOCAL_MACHINE, machineEnvKey
	}
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	cur, typ, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, err
	}
	var parts []string
	for _, p := range strings.Split(cur, ";") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	parts, changed := edit(parts)
	if !changed {
		return false, nil
	}
	next := strings.Join(parts, ";")
	if typ == registry.SZ {
		err = k.SetStringValue("Path", next)
	} else {
		err = k.SetExpandStringValue("Path", next)
	}
	if err != nil {
		return false, err
	}
	env, _ := windows.UTF16PtrFromString("Environment")
	const hwndBroadcast, wmSettingChange, smtoAbortIfHung = 0xffff, 0x001A, 0x0002
	var res uintptr
	procSendMsgTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(env)), smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&res)))
	return true, nil
}

// uninstallRoot is the Uninstall key for a scope. Machine entries go to
// the 64-bit view, so 32- and 64-bit builds register the same key.
func uninstallRoot(machine bool) (registry.Key, uint32) {
	if machine {
		return registry.LOCAL_MACHINE, registry.WOW64_64KEY
	}
	return registry.CURRENT_USER, 0
}

// WriteUninstallEntry creates or replaces an Apps & Features entry named
// keyName under the user's or the machine's Uninstall key.
func WriteUninstallEntry(machine bool, keyName string, e UninstallEntry) error {
	root, view := uninstallRoot(machine)
	k, _, err := registry.CreateKey(root, uninstallKey+`\`+keyName, registry.SET_VALUE|view)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range map[string]string{
		"DisplayName": e.DisplayName, "DisplayVersion": e.DisplayVersion,
		"Publisher": e.Publisher, "InstallLocation": e.InstallLocation,
		"DisplayIcon": e.DisplayIcon, "UninstallString": e.UninstallString,
		"QuietUninstallString": e.QuietUninstallString, "URLInfoAbout": e.URLInfoAbout,
	} {
		if v == "" {
			continue
		}
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": e.EstimatedSizeKB} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// UninstallLocation returns the InstallLocation of an Apps & Features
// entry written by WriteUninstallEntry, or "".
func UninstallLocation(machine bool, keyName string) string {
	root, view := uninstallRoot(machine)
	k, err := registry.OpenKey(root, uninstallKey+`\`+keyName, registry.QUERY_VALUE|view)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue("InstallLocation")
	return s
}

// DeleteUninstallEntry removes an Apps & Features entry; a missing entry
// is not an error.
func DeleteUninstallEntry(machine bool, keyName string) error {
	root, view := uninstallRoot(machine)
	p, err := windows.UTF16PtrFromString(uninstallKey + `\` + keyName)
	if err != nil {
		return err
	}
	// registry.DeleteKey has no view parameter; RegDeleteKeyExW does.
	r, _, _ := procRegDeleteKeyEx.Call(uintptr(root), uintptr(unsafe.Pointer(p)), uintptr(view), 0)
	if r == 0 || syscall.Errno(r) == syscall.ERROR_FILE_NOT_FOUND {
		return nil
	}
	return syscall.Errno(r)
}

// DeleteOnReboot asks Windows to delete a file at the next restart. It
// needs administrator rights.
func DeleteOnReboot(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
}

// OwnsConsole reports whether this process is alone on its console,
// i.e. it was started from Explorer rather than from a terminal.
func OwnsConsole() bool {
	var ids [2]uint32
	n, _, _ := procGetConsoleProcList.Call(uintptr(unsafe.Pointer(&ids[0])), 2)
	return n == 1
}

// FindNativeWinget locates winget.exe: on PATH, via the App Execution
// Alias, or (as SYSTEM only, where no alias exists) inside the App
// Installer package directory. It never returns the current executable.
func FindNativeWinget() string {
	self, _ := os.Executable()
	var cands []string
	if p, err := exec.LookPath("winget.exe"); err == nil {
		cands = append(cands, p)
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		cands = append(cands, filepath.Join(la, "Microsoft", "WindowsApps", "winget.exe"))
	}
	pf := os.Getenv("ProgramW6432")
	if pf == "" {
		pf = os.Getenv("ProgramFiles")
	}
	// Executing from the package directory only works for LocalSystem.
	// Any other account (including an elevated admin for whom App
	// Installer was never registered) gets "Access is denied"; those
	// accounts reach winget through the App Execution Alias above, or
	// have no usable winget at all.
	if pf != "" && isLocalSystem() {
		matches, _ := filepath.Glob(filepath.Join(pf, "WindowsApps", "Microsoft.DesktopAppInstaller_*__8wekyb3d8bbwe", "winget.exe"))
		sort.Sort(sort.Reverse(sort.StringSlice(matches))) // newest version first
		cands = append(cands, matches...)
	}
	selfInfo, _ := os.Stat(self)
	for _, c := range cands {
		if self != "" && strings.EqualFold(filepath.Clean(c), filepath.Clean(self)) {
			continue
		}
		// The installer's winget.exe alias is a hard link to winget-go
		// (or a copy next to it); passing through to it would loop back.
		if self != "" && strings.EqualFold(filepath.Dir(filepath.Clean(c)), filepath.Dir(filepath.Clean(self))) {
			continue
		}
		if fi, err := os.Stat(c); err == nil && selfInfo != nil && os.SameFile(fi, selfInfo) {
			continue
		}
		// App execution aliases are zero-byte reparse points; Lstat
		// succeeds for them even though Stat may not.
		if _, err := os.Lstat(c); err == nil {
			return c
		}
	}
	return ""
}

// powershell runs a Windows PowerShell 5.1 script (the Appx module is
// native there) and returns stdout. The script is passed with
// -EncodedCommand, so no quoting is involved.
func powershell(ctx context.Context, script string) ([]byte, error) {
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(exe); err != nil {
		exe = "powershell.exe"
	}
	u := utf16.Encode([]rune(script))
	buf := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(buf[2*i:], c)
	}
	cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(buf))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := DecodeCLIXML(stderr.String()); msg != "" {
			err = errors.New(msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// MSIXSupported reports whether this system can install MSIX/AppX
// packages. Windows-compatible systems such as LiberNT, and stripped-down
// Windows images, have no Appx PowerShell module (or no PowerShell). If
// the check itself fails, support is assumed, so that the actual
// operation reports the error. The result is cached.
var MSIXSupported = sync.OnceValue(func() bool {
	out, err := powershell(context.Background(), `$ProgressPreference = 'SilentlyContinue'
[bool](Get-Command Add-AppxPackage -ErrorAction SilentlyContinue)`)
	if err != nil {
		return !errors.Is(err, exec.ErrNotFound)
	}
	return !strings.EqualFold(strings.TrimSpace(string(out)), "false")
})

// appxListScript prints nothing when the Appx module does not exist.
const appxListScript = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
if (-not (Get-Command Get-AppxPackage -ErrorAction SilentlyContinue)) { exit 0 }
$p = @(Get-AppxPackage | Where-Object { -not $_.IsResourcePackage -and -not $_.IsBundle } | ForEach-Object {
  [pscustomobject]@{
    Name = $_.Name; FullName = $_.PackageFullName; FamilyName = $_.PackageFamilyName
    Version = [string]$_.Version; Architecture = [string]$_.Architecture; Publisher = $_.Publisher
    InstallLocation = $_.InstallLocation; IsFramework = [bool]$_.IsFramework
    NonRemovable = [bool]$_.NonRemovable; SignatureKind = [string]$_.SignatureKind
  }
})
ConvertTo-Json -InputObject $p -Compress -Depth 2`

// ReadMSIX lists the MSIX/AppX packages registered for the current user
// (main and framework packages; resource packages and bundles are left
// out, as in winget) with display names resolved from their manifests. A
// system without AppX support (see MSIXSupported) has no such packages;
// that is not an error.
func ReadMSIX(ctx context.Context) ([]MSIXPackage, error) {
	out, err := powershell(ctx, appxListScript)
	if errors.Is(err, exec.ErrNotFound) {
		return nil, nil // no PowerShell, hence no Appx module
	}
	if err != nil {
		return nil, fmt.Errorf("Get-AppxPackage: %w", err)
	}
	pkgs, err := ParseAppxJSON(out)
	if err != nil {
		return nil, fmt.Errorf("Get-AppxPackage output: %w", err)
	}
	for i := range pkgs {
		resolveManifestNames(&pkgs[i])
	}
	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].DisplayName) < strings.ToLower(pkgs[j].DisplayName)
	})
	return pkgs, nil
}

var (
	shlwapi                  = windows.NewLazySystemDLL("shlwapi.dll")
	procSHLoadIndirectString = shlwapi.NewProc("SHLoadIndirectString")
)

// resolveManifestNames reads DisplayName/PublisherDisplayName from the
// package's AppxManifest.xml and resolves ms-resource references.
func resolveManifestNames(p *MSIXPackage) {
	if p.InstallLocation == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(p.InstallLocation, "AppxManifest.xml"))
	if err != nil {
		return
	}
	var m struct {
		Properties struct {
			DisplayName          string
			PublisherDisplayName string
		}
	}
	if xml.Unmarshal(b, &m) != nil {
		return
	}
	if v := resolveManifestString(p, strings.TrimSpace(m.Properties.DisplayName)); v != "" {
		p.DisplayName = v
	}
	if v := resolveManifestString(p, strings.TrimSpace(m.Properties.PublisherDisplayName)); v != "" {
		p.PublisherDisplayName = v
	}
}

func resolveManifestString(p *MSIXPackage, v string) string {
	uri := MSResourceURI(p.Name, v)
	if uri == "" {
		return v // a literal
	}
	src, err := windows.UTF16PtrFromString("@{" + p.FullName + "?" + uri + "}")
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	if hr, _, _ := procSHLoadIndirectString.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0); hr != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// RemoveMSIX uninstalls an MSIX package for the current user. Failures
// are returned as *MSIXError. A package that is already gone (e.g. a
// framework Windows removed together with its last dependent) counts as
// success.
func RemoveMSIX(ctx context.Context, fullName string) error {
	// Catch the exception in the script and print "0x<HRESULT>" plus the
	// message, so we never have to read PowerShell's CLIXML error stream.
	script := `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
try { Remove-AppxPackage -Package '` + strings.ReplaceAll(fullName, "'", "''") + `' }
catch { [Console]::Out.WriteLine(('0x{0:X8}' -f $_.Exception.HResult)); [Console]::Out.Write($_.Exception.Message); exit 1 }`
	out, err := powershell(ctx, script)
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(string(out))
	var hr uint32
	if first, rest, ok := strings.Cut(text, "\n"); ok || strings.HasPrefix(text, "0x") {
		if n, perr := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(first), "0x"), 16, 32); perr == nil {
			hr, text = uint32(n), rest
		}
	}
	if strings.TrimSpace(text) == "" {
		text = err.Error() // PowerShell itself failed (e.g. not available)
	}
	me := ParseMSIXError(text, hr)
	if me.HResult == HResultPackageNotFound {
		return nil
	}
	return me
}

// MachineRegistryStrings returns the string values of an HKLM key (64-bit
// view), in registry order. exists is false when the key is missing.
func MachineRegistryStrings(path string) (values []string, exists bool, err error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil, true, err
	}
	for _, n := range names {
		if s, _, err := k.GetStringValue(n); err == nil {
			values = append(values, s)
		}
	}
	return values, true, nil
}

// MachineRegistryString reads one string value from an HKLM key, trying
// the 64-bit view and then the 32-bit (WOW6432Node) view.
func MachineRegistryString(path, name string) string {
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		s, _, err := k.GetStringValue(name)
		k.Close()
		if err == nil && s != "" {
			return s
		}
	}
	return ""
}

// adminOnlySDDL: owned by Administrators, not inheriting from the
// parent; SYSTEM and Administrators get full control, Users read and
// execute. Applied to machine-wide folders that are on the system PATH
// or hold machine settings, so a standard user cannot swap files there.
const adminOnlySDDL = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)"

// RestrictToAdmins replaces a folder's permissions with adminOnlySDDL.
// Existing files inside inherit the new permissions.
func RestrictToAdmins(dir string) error {
	sd, err := windows.SecurityDescriptorFromString(adminOnlySDDL)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil)
}
