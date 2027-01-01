//go:build !windows

package platform

import "context"

// IsElevated is always false off Windows.
func IsElevated() bool { return false }

// Run is unsupported off Windows.
func Run(ctx context.Context, exe, args string, elevate bool) (int64, error) {
	return -1, ErrUnsupported
}

// ReadARP returns no entries off Windows.
func ReadARP() ([]ARPEntry, error) { return nil, nil }

// AddToUserPath is unsupported off Windows.
func AddToUserPath(dir string) (bool, error) { return false, ErrUnsupported }

// FindNativeWinget never finds anything off Windows.
func FindNativeWinget() string { return "" }

// ReadMSIX returns no packages off Windows.
func ReadMSIX(ctx context.Context) ([]MSIXPackage, error) { return nil, nil }

// MSIXSupported is always true off Windows, where the target is assumed
// to be a regular Windows system.
func MSIXSupported() bool { return true }

// RemoveMSIX is unsupported off Windows.
func RemoveMSIX(ctx context.Context, fullName string) error { return ErrUnsupported }

// MachineRegistryStrings finds no registry off Windows.
func MachineRegistryStrings(path string) ([]string, bool, error) { return nil, false, nil }

// MachineRegistryString finds no registry off Windows.
func MachineRegistryString(path, name string) string { return "" }

// AddToPath is unsupported off Windows.
func AddToPath(dir string, machine bool) (bool, error) { return false, ErrUnsupported }

// RemoveFromPath is unsupported off Windows.
func RemoveFromPath(dir string, machine bool) (bool, error) { return false, ErrUnsupported }

// WriteUninstallEntry is unsupported off Windows.
func WriteUninstallEntry(machine bool, keyName string, e UninstallEntry) error { return ErrUnsupported }

// DeleteUninstallEntry is unsupported off Windows.
func DeleteUninstallEntry(machine bool, keyName string) error { return ErrUnsupported }

// DeleteOnReboot is unsupported off Windows.
func DeleteOnReboot(path string) error { return ErrUnsupported }

// OwnsConsole is always false off Windows.
func OwnsConsole() bool { return false }

// RestrictToAdmins is unsupported off Windows.
func RestrictToAdmins(dir string) error { return ErrUnsupported }

// UninstallLocation finds nothing off Windows.
func UninstallLocation(machine bool, keyName string) string { return "" }
