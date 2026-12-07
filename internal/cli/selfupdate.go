package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"winget-go/internal/config"
	"winget-go/internal/selfupdate"
	"winget-go/internal/setup"
)

// selfUpdateCmd updates winget-go from its GitHub releases. It is a
// winget-go command, so it never goes to native winget.
func selfUpdateCmd(o Options) *cobra.Command {
	var check, force bool
	var tag string
	cmd := &cobra.Command{
		Use:   "self-update",
		Short: "Update winget-go itself from its GitHub releases",
		Long: "Downloads the latest winget-go release (or --version) for this system, verifies it\n" +
			"against the release's SHA256SUMS and GitHub's digest, checks that it runs, and\n" +
			"replaces this copy. In a folder made by winget-go-setup, the uninstaller, the\n" +
			"winget.exe alias and the Apps & Features version are updated too. Settings are\n" +
			"kept. Set GITHUB_TOKEN if the GitHub API rate limit is reached.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if real, err := filepath.EvalSymlinks(exe); err == nil {
				exe = real
			}
			_, err = selfupdate.Run(cmd.Context(), selfupdate.Options{
				Current: config.Version, Tag: tag, Check: check, Force: force, Out: o.Stdout,
				Apply: func(binary, version string) error {
					return setup.Update(setup.Real{}, exe, binary, version)
				},
			})
			if err != nil {
				return fmt.Errorf("self-update: %w", err)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&check, "check", false, "Only report whether a newer release exists")
	f.StringVar(&tag, "version", "", "Install this release tag (e.g. v1.1.0) instead of the latest")
	f.BoolVar(&force, "force", false, "Reinstall the same version, downgrade, or replace a development build")
	return cmd
}
