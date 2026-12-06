package setup

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"winget-go/internal/config"
	"winget-go/internal/platform"
)

// Env is what the installer's command line runs against.
type Env struct {
	Sys    System
	Self   string // path of the running executable
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Pause waits for Enter before exiting, so a window opened by
	// double-clicking the installer does not vanish. Nil never pauses.
	Pause func()
}

// Main runs the installer with the real system and returns the exit code.
func Main(args []string) int {
	self, _ := os.Executable()
	e := Env{Sys: Real{}, Self: self, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	if platform.OwnsConsole() {
		e.Pause = func() {
			fmt.Fprint(os.Stdout, "\nPress Enter to close this window.")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}
	return Run(e, args)
}

// Run parses args and installs or uninstalls.
func Run(e Env, args []string) int {
	var silent bool
	root := newRoot(e, &silent)
	root.SetArgs(args)
	root.SetOut(e.Stdout)
	root.SetErr(e.Stderr)
	err := root.Execute()
	if err != nil {
		fmt.Fprintln(e.Stderr, "Error:", err)
	}
	if e.Pause != nil && !silent {
		e.Pause()
	}
	if err != nil {
		return 1
	}
	return 0
}

func newRoot(e Env, silent *bool) *cobra.Command {
	var (
		o                      InstallOptions
		set, excludes, exFiles []string
		backend, wau, locale   string
		autoupdate             string
		github, noEnvFile      bool
	)
	root := &cobra.Command{
		Use:   "winget-go-setup [flags]",
		Short: "Install or reconfigure winget-go on Windows",
		Long: `Installs winget-go, adds it to PATH and registers it in Apps & Features.
Running it again updates the binary and applies new settings.

Settings go into a winget-go.env file that winget-go reads on every run:
%ProgramData%\winget-go\winget-go.env for --scope machine, or
%APPDATA%\winget-go\winget-go.env for --scope user. Pass a ready-made
file with --env-file, or place a winget-go.env next to the installer.
Use flags to change single settings.`,
		Example: `  winget-go-setup --scope machine --alias
  winget-go-setup --env-file \\server\share\winget-go.env --silent
  winget-go-setup --exclude "Microsoft.Edge*" --exclude Google.Chrome --wau
  winget-go-setup --set WINGET_GO_LOCALE=de-DE --dry-run
  winget-go-setup uninstall --scope machine`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f := cmd.Flags()
			add := func(k, v string) { o.Settings = append(o.Settings, setting{k, v}) }
			if f.Changed("backend") {
				add("WINGET_GO_BACKEND", backend)
			}
			if f.Changed("exclude") {
				add("WINGET_GO_EXCLUDE", strings.Join(excludes, "\n"))
			}
			if f.Changed("exclude-file") {
				add("WINGET_GO_EXCLUDE_FILE", strings.Join(exFiles, string(os.PathListSeparator)))
			}
			if f.Changed("wau") {
				add("WINGET_GO_WAU", wau)
			}
			if f.Changed("github") {
				add("WINGET_GO_GITHUB", map[bool]string{true: "1", false: ""}[github])
			}
			if f.Changed("locale") {
				add("WINGET_GO_LOCALE", locale)
			}
			if f.Changed("autoupdate-minutes") {
				add("WINGET_GO_AUTOUPDATE_MINUTES", autoupdate)
			}
			for _, a := range set {
				s, err := parseSet(a)
				if err != nil {
					return err
				}
				o.Settings = append(o.Settings, s)
			}
			o.Source, o.Version = e.Self, config.Version
			o.Out = e.Stdout
			if *silent {
				o.Out = io.Discard
			}
			if o.EnvFile == "" && !noEnvFile {
				o.EnvFile = siblingEnvFile(e.Self, o.Out)
			}
			_, err := Install(e.Sys, o)
			return err
		},
	}
	f := root.Flags()
	f.StringVar(&o.Scope, "scope", "", "user or machine (default: machine when elevated, otherwise user)")
	f.StringVar(&o.Dir, "dir", "", `Install folder (default: %ProgramFiles%\winget-go or %LOCALAPPDATA%\Programs\winget-go)`)
	f.BoolVar(&o.Alias, "alias", false, "Also install winget.exe, so the winget command runs winget-go (which hands off to native winget when present)")
	f.BoolVar(&o.NoPath, "no-path", false, "Do not add the install folder to PATH")
	f.StringVar(&o.EnvFile, "env-file", "", "winget-go.env settings file to install (copied as is unless other settings flags are given)")
	f.BoolVar(&noEnvFile, "no-env-file", false, "Ignore a winget-go.env file next to the installer")
	f.StringArrayVar(&set, "set", nil, "Set a setting, KEY=VALUE (empty VALUE removes it); repeatable")
	f.StringVar(&backend, "backend", "", "Set WINGET_GO_BACKEND: auto, native or portable")
	f.StringArrayVar(&excludes, "exclude", nil, "Set WINGET_GO_EXCLUDE (pattern; repeatable, replaces the installed list)")
	f.StringArrayVar(&exFiles, "exclude-file", nil, "Set WINGET_GO_EXCLUDE_FILE; repeatable")
	f.StringVar(&wau, "wau", "", "Set WINGET_GO_WAU: read Winget-AutoUpdate's exclusions (1, a WAU folder or a list file; 0 = off)")
	f.Lookup("wau").NoOptDefVal = "1"
	f.BoolVar(&github, "github", false, "Set WINGET_GO_GITHUB=1 (use newer GitHub releases by default)")
	f.StringVar(&locale, "locale", "", "Set WINGET_GO_LOCALE, e.g. en-US")
	f.StringVar(&autoupdate, "autoupdate-minutes", "", "Set WINGET_GO_AUTOUPDATE_MINUTES (0 = never refresh the source automatically)")
	f.BoolVar(&o.DryRun, "dry-run", false, "Show what would be installed and the settings file, change nothing")
	root.PersistentFlags().BoolVarP(silent, "silent", "s", false, "No output except errors, and no pause")

	var u UninstallOptions
	un := &cobra.Command{
		Use:   "uninstall [flags]",
		Short: "Remove winget-go (Apps & Features runs this)",
		Long: `Removes winget-go's files, its PATH entry and its Apps & Features entry.
The settings file stays unless you pass --purge. The source cache and
install records in %LOCALAPPDATA%\winget-go are left alone, and so are
packages installed with winget-go.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(*cobra.Command, []string) error {
			if u.Dir == "" && IsSetupName(e.Self) && hasFile(filepath.Dir(e.Self), ExeName) {
				u.Dir = filepath.Dir(e.Self)
			}
			u.Out = e.Stdout
			if *silent {
				u.Out = io.Discard
			}
			return Uninstall(e.Sys, u)
		},
	}
	uf := un.Flags()
	uf.StringVar(&u.Scope, "scope", "", "user or machine (default: machine when elevated, otherwise user)")
	uf.StringVar(&u.Dir, "dir", "", "Install folder (default: the folder of this uninstaller, else the scope's default)")
	uf.BoolVar(&u.Purge, "purge", false, "Also delete the scope's winget-go.env settings file")
	uf.BoolVar(&u.DryRun, "dry-run", false, "Show what would be removed, change nothing")
	root.AddCommand(un)
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetHelpCommand(&cobra.Command{Hidden: true})
	return root
}

// siblingEnvFile returns a winget-go.env next to the installer, so a
// deployment share can hold the installer and its settings together.
// The installed uninstaller's folder is skipped: an env file there is
// winget-go's own lowest-precedence settings file, not a deployment.
func siblingEnvFile(self string, out io.Writer) string {
	if self == "" {
		return ""
	}
	dir := filepath.Dir(self)
	if hasFile(dir, ExeName) && strings.EqualFold(filepath.Base(self), SetupName) {
		return ""
	}
	if f := filepath.Join(dir, config.EnvFileName); hasFile(dir, config.EnvFileName) {
		fmt.Fprintf(out, "Using settings from %s (pass --no-env-file to ignore it)\n", f)
		return f
	}
	return ""
}

func hasFile(dir, name string) bool {
	fi, err := os.Stat(filepath.Join(dir, name))
	return err == nil && !fi.IsDir()
}
