// Package selfupdate updates winget-go from its own GitHub releases.
//
// It finds the release (the latest, or a given tag), picks the asset for
// this OS and architecture, verifies it against the release's SHA256SUMS
// and GitHub's asset digest, extracts the binary, checks that it runs and
// reports the expected version, and only then hands it to setup.Update to
// replace the running copy.
package selfupdate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"winget-go/internal/config"
	"winget-go/internal/github"
	"winget-go/internal/httpx"
	"winget-go/internal/version"
)

// The repository winget-go updates itself from.
const (
	Owner = "badamsz"
	Repo  = "winget-go"
)

// Options configure Run.
type Options struct {
	Current string // running version (config.Version)
	Tag     string // release to install, "" for the latest
	Check   bool   // only report whether an update is available
	Force   bool   // reinstall the same version, downgrade, or replace a development build
	Out     io.Writer

	// Defaults: runtime.GOOS / runtime.GOARCH.
	GOOS, GOARCH string
	// Verify runs the new binary to check its version; the default runs
	// "<binary> --backend portable --version". Tests replace it.
	Verify func(ctx context.Context, binary, version string) error
	// Apply replaces the running copy with the verified binary.
	Apply func(binary, version string) error
}

// Result says what Run found or did.
type Result struct {
	Current, Available string
	Release            *github.Release
	Updated            bool
}

// IsDevBuild reports whether a version string is a local or CI build
// rather than a release (see the -X ldflags in the workflows).
func IsDevBuild(v string) bool {
	return strings.Contains(v, "-dev") || strings.HasPrefix(v, "0.0.0-")
}

// Run checks for and, unless Check is set, installs an update.
func Run(ctx context.Context, o Options) (Result, error) {
	if o.GOOS == "" {
		o.GOOS, o.GOARCH = runtime.GOOS, runtime.GOARCH
	}
	if o.Verify == nil {
		o.Verify = runVersion
	}
	res := Result{Current: o.Current}
	var rel *github.Release
	var err error
	if o.Tag != "" {
		tag := o.Tag
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		rel, err = github.ByTag(ctx, Owner, Repo, tag)
	} else {
		// Always ask GitHub (conditionally) rather than trust the hour-old
		// cache used for package lookups.
		rel, err = github.LatestWithin(ctx, Owner, Repo, 0)
	}
	if err != nil {
		return res, err
	}
	res.Release, res.Available = rel, github.TagVersion(rel.TagName)

	cmp := version.Compare(res.Available, o.Current)
	switch {
	case IsDevBuild(o.Current) && !o.Force:
		fmt.Fprintf(o.Out, "This is a development build (%s); the latest release is %s.\n", o.Current, res.Available)
		if o.Check {
			return res, nil
		}
		return res, errors.New("refusing to replace a development build; pass --force to install the release")
	case cmp == 0 && !o.Force:
		fmt.Fprintf(o.Out, "winget-go %s is up to date.\n", o.Current)
		return res, nil
	case cmp < 0 && !o.Force:
		if o.Tag == "" {
			fmt.Fprintf(o.Out, "winget-go %s is newer than the latest release (%s).\n", o.Current, res.Available)
			return res, nil
		}
		return res, fmt.Errorf("%s is older than the running %s; pass --force to downgrade", res.Available, o.Current)
	}
	if o.Check {
		fmt.Fprintf(o.Out, "winget-go %s is available (running %s): %s\nRun `winget-go self-update` to install it.\n",
			res.Available, o.Current, rel.HTMLURL)
		return res, nil
	}

	asset, sums, err := pickAssets(rel, o.GOOS, o.GOARCH)
	if err != nil {
		return res, err
	}
	if err := os.MkdirAll(config.CacheDir(), 0o755); err != nil {
		return res, err
	}
	work, err := os.MkdirTemp(config.CacheDir(), "self-update-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(work)

	fmt.Fprintf(o.Out, "Downloading winget-go %s (%s)\n", res.Available, asset.Name)
	want, err := expectedHash(ctx, sums, asset)
	if err != nil {
		return res, err
	}
	dl := filepath.Join(work, asset.Name)
	got, err := httpx.Download(ctx, asset.URL, dl, o.Out)
	if err != nil {
		return res, err
	}
	if !strings.EqualFold(got, want) {
		return res, fmt.Errorf("%s: SHA-256 %s does not match the release's %s; not updating", asset.Name, got, want)
	}

	bin := filepath.Join(work, exeName(o.GOOS))
	if strings.HasSuffix(asset.Name, ".tar.gz") {
		err = extractBinary(dl, bin)
	} else {
		// The Windows asset is the bare binary. Its winget-go-setup* name
		// would make it start as the installer, so rename it.
		err = os.Rename(dl, bin)
	}
	if err != nil {
		return res, err
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		return res, err
	}
	if err := o.Verify(ctx, bin, res.Available); err != nil {
		return res, fmt.Errorf("the downloaded binary failed its check; not updating: %w", err)
	}
	if err := o.Apply(bin, res.Available); err != nil {
		return res, err
	}
	res.Updated = true
	fmt.Fprintf(o.Out, "Updated winget-go %s -> %s.\n", o.Current, res.Available)
	return res, nil
}

func exeName(goos string) string {
	if goos == "windows" {
		return "winget-go.exe"
	}
	return "winget-go"
}

// pickAssets finds this platform's asset and SHA256SUMS. Release assets
// are named by .github/workflows/release.yml.
func pickAssets(rel *github.Release, goos, goarch string) (asset, sums *github.Asset, err error) {
	name := fmt.Sprintf("winget-go-%s-%s-%s.tar.gz", rel.TagName, goos, goarch)
	if goos == "windows" {
		name = fmt.Sprintf("winget-go-setup-%s-windows-%s.exe", rel.TagName, goarch)
	}
	for i := range rel.Assets {
		switch rel.Assets[i].Name {
		case name:
			asset = &rel.Assets[i]
		case "SHA256SUMS":
			sums = &rel.Assets[i]
		}
	}
	if asset == nil {
		return nil, nil, fmt.Errorf("release %s has no %s build (%s)", rel.TagName, goos+"/"+goarch, name)
	}
	if sums == nil {
		return nil, nil, fmt.Errorf("release %s has no SHA256SUMS; not updating", rel.TagName)
	}
	return asset, sums, nil
}

// expectedHash reads the asset's hash from SHA256SUMS. When GitHub also
// publishes a digest for the asset, both must agree.
func expectedHash(ctx context.Context, sums, asset *github.Asset) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b, err := httpx.GetBytes(ctx, sums.URL)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset.Name {
			want = strings.ToLower(f[0])
		}
	}
	if len(want) != 64 {
		return "", fmt.Errorf("SHA256SUMS has no entry for %s; not updating", asset.Name)
	}
	if d := asset.SHA256(); d != "" && d != want {
		return "", fmt.Errorf("%s: GitHub's digest %s disagrees with SHA256SUMS %s; not updating", asset.Name, d, want)
	}
	return want, nil
}

// extractBinary copies the winget-go executable out of a release tarball
// (winget-go-<tag>-<os>-<arch>/winget-go).
func extractBinary(tgz, dst string) error {
	f, err := os.Open(tgz)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s: no winget-go binary inside", filepath.Base(tgz))
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || filepath.Base(h.Name) != "winget-go" {
			continue
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, 512<<20)); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	}
}

// runVersion runs the new binary and checks the version it reports.
func runVersion(ctx context.Context, binary, want string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "--backend", "portable", "--version").Output()
	if err != nil {
		return err
	}
	if got := strings.TrimPrefix(strings.TrimSpace(string(out)), "v"); got != want {
		return fmt.Errorf("it reports version %q, expected %q", got, want)
	}
	return nil
}
