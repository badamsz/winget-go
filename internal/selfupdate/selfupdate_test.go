package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"winget-go/internal/github"
)

// fakeRelease serves a GitHub release API and its assets offline.
type fakeRelease struct {
	tag    string
	assets map[string][]byte // name -> content
	sums   string            // SHA256SUMS override; "" computes it
	digest map[string]string // asset -> GitHub digest override
	hits   map[string]int
}

func tarball(t *testing.T, dir string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string][]byte{dir + "/README.md": []byte("readme"), dir + "/winget-go": content} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(body)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func hashOf(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func newRelease(t *testing.T, tag string) *fakeRelease {
	return &fakeRelease{
		tag: tag,
		assets: map[string][]byte{
			"winget-go-setup-" + tag + "-windows-amd64.exe": []byte("windows binary " + tag),
			"winget-go-" + tag + "-linux-amd64.tar.gz":      tarball(t, "winget-go-"+tag+"-linux-amd64", []byte("linux binary "+tag)),
			"winget-go-" + tag + "-windows-amd64.zip":       []byte("zip"),
			"winget-go-" + tag + "-darwin-arm64.tar.gz":     tarball(t, "winget-go-"+tag+"-darwin-arm64", []byte("mac binary "+tag)),
		},
		digest: map[string]string{},
		hits:   map[string]int{},
	}
}

// serve starts the server and points the GitHub client and cache at it.
func (f *fakeRelease) serve(t *testing.T) {
	t.Helper()
	t.Setenv("WINGET_GO_HOME", t.TempDir())
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits[r.URL.Path]++
		rel := github.Release{TagName: f.tag, HTMLURL: "https://github.com/badamsz/winget-go/releases/tag/" + f.tag}
		var sums strings.Builder
		for name, b := range f.assets {
			d := "sha256:" + hashOf(b)
			if o, ok := f.digest[name]; ok {
				d = o
			}
			rel.Assets = append(rel.Assets, github.Asset{Name: name, URL: srv.URL + "/dl/" + name, Digest: d})
			fmt.Fprintf(&sums, "%s  %s\n", hashOf(b), name)
		}
		rel.Assets = append(rel.Assets, github.Asset{Name: "SHA256SUMS", URL: srv.URL + "/dl/SHA256SUMS"})
		switch {
		case r.URL.Path == "/repos/badamsz/winget-go/releases/latest",
			r.URL.Path == "/repos/badamsz/winget-go/releases/tags/"+f.tag:
			json.NewEncoder(w).Encode(rel)
		case r.URL.Path == "/dl/SHA256SUMS":
			if f.sums != "" {
				fmt.Fprint(w, f.sums)
				return
			}
			fmt.Fprint(w, sums.String())
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			b, ok := f.assets[strings.TrimPrefix(r.URL.Path, "/dl/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := github.APIBase
	github.APIBase = srv.URL
	t.Cleanup(func() { github.APIBase = old })
}

// run calls Run with a recording Apply and a Verify that accepts anything.
func run(t *testing.T, o Options) (Result, string, error) {
	t.Helper()
	var applied string
	var out bytes.Buffer
	o.Out = &out
	if o.GOOS == "" {
		o.GOOS, o.GOARCH = "linux", "amd64"
	}
	if o.Verify == nil {
		o.Verify = func(context.Context, string, string) error { return nil }
	}
	o.Apply = func(binary, version string) error {
		b, err := os.ReadFile(binary)
		applied = string(b)
		return err
	}
	res, err := Run(context.Background(), o)
	if testing.Verbose() {
		t.Log(out.String())
	}
	return res, applied, err
}

func TestUpToDateAndNewer(t *testing.T) {
	f := newRelease(t, "v1.1.0")
	f.serve(t)
	for _, cur := range []string{"1.1.0", "1.2.0"} {
		res, applied, err := run(t, Options{Current: cur})
		if err != nil || res.Updated || applied != "" {
			t.Fatalf("current %s: %+v %q %v", cur, res, applied, err)
		}
	}
	if f.hits["/dl/SHA256SUMS"] != 0 {
		t.Error("nothing should be downloaded when there is no update")
	}
}

func TestCheckOnly(t *testing.T) {
	f := newRelease(t, "v1.2.0")
	f.serve(t)
	res, applied, err := run(t, Options{Current: "1.1.0", Check: true})
	if err != nil || res.Available != "1.2.0" || res.Updated || applied != "" {
		t.Fatalf("%+v %q %v", res, applied, err)
	}
}

func TestUpdateFromTarball(t *testing.T) {
	f := newRelease(t, "v1.2.0")
	f.serve(t)
	var verified string
	res, applied, err := run(t, Options{Current: "1.1.0", Verify: func(_ context.Context, bin, v string) error {
		verified = v
		if !strings.HasSuffix(bin, "winget-go") {
			return errors.New("unexpected binary name " + bin)
		}
		return nil
	}})
	if err != nil || !res.Updated || applied != "linux binary v1.2.0" || verified != "1.2.0" {
		t.Fatalf("%+v applied=%q verified=%q %v", res, applied, verified, err)
	}
}

func TestUpdateWindowsExe(t *testing.T) {
	f := newRelease(t, "v1.2.0")
	f.serve(t)
	var bin string
	_, applied, err := run(t, Options{Current: "1.1.0", GOOS: "windows", GOARCH: "amd64",
		Verify: func(_ context.Context, b, _ string) error { bin = b; return nil }})
	if err != nil || applied != "windows binary v1.2.0" {
		t.Fatalf("%q %v", applied, err)
	}
	if !strings.HasSuffix(bin, "winget-go.exe") {
		t.Errorf("the setup-named asset must be renamed before it runs: %s", bin)
	}
}

func TestVerificationFailures(t *testing.T) {
	cases := map[string]func(f *fakeRelease){
		"hash mismatch": func(f *fakeRelease) {
			f.assets["winget-go-v1.2.0-linux-amd64.tar.gz"] = tarball(t, "x", []byte("tampered"))
			f.sums = hashOf([]byte("original")) + "  winget-go-v1.2.0-linux-amd64.tar.gz\n"
		},
		"no SHA256SUMS entry": func(f *fakeRelease) { f.sums = "abc  other.zip\n" },
		"digest disagrees": func(f *fakeRelease) {
			f.digest["winget-go-v1.2.0-linux-amd64.tar.gz"] = "sha256:" + strings.Repeat("0", 64)
		},
		"no build for platform": func(f *fakeRelease) { delete(f.assets, "winget-go-v1.2.0-linux-amd64.tar.gz") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newRelease(t, "v1.2.0")
			mutate(f)
			f.serve(t)
			res, applied, err := run(t, Options{Current: "1.1.0"})
			if err == nil || res.Updated || applied != "" {
				t.Fatalf("must not update: %+v %q %v", res, applied, err)
			}
		})
	}
	t.Run("binary fails its check", func(t *testing.T) {
		f := newRelease(t, "v1.2.0")
		f.serve(t)
		_, applied, err := run(t, Options{Current: "1.1.0",
			Verify: func(context.Context, string, string) error { return errors.New("exec format error") }})
		if err == nil || applied != "" {
			t.Fatalf("must not update: %q %v", applied, err)
		}
	})
}

func TestDevBuildsAndDowngrades(t *testing.T) {
	f := newRelease(t, "v1.1.0")
	f.serve(t)
	if _, applied, err := run(t, Options{Current: "0.1.0-dev"}); err == nil || applied != "" {
		t.Fatalf("a development build must not be replaced without --force: %v", err)
	}
	if _, _, err := run(t, Options{Current: "0.0.0-abc1234", Check: true}); err != nil {
		t.Fatalf("--check on a development build should only report: %v", err)
	}
	if res, _, err := run(t, Options{Current: "0.1.0-dev", Force: true}); err != nil || !res.Updated {
		t.Fatalf("--force: %+v %v", res, err)
	}
	if _, _, err := run(t, Options{Current: "1.2.0", Tag: "1.1.0"}); err == nil {
		t.Fatal("an explicit older --version must need --force")
	}
	if res, _, err := run(t, Options{Current: "1.2.0", Tag: "v1.1.0", Force: true}); err != nil || !res.Updated {
		t.Fatalf("forced downgrade: %+v %v", res, err)
	}
	if f.hits["/repos/badamsz/winget-go/releases/tags/v1.1.0"] == 0 {
		t.Error("--version should look the tag up")
	}
	if _, _, err := run(t, Options{Current: "1.0.0", Tag: "v9.9.9"}); err == nil {
		t.Fatal("an unknown tag must fail")
	}
}

func TestIsDevBuild(t *testing.T) {
	for v, want := range map[string]bool{"0.1.0-dev": true, "0.0.0-1a2b3c4": true, "1.1.0": false, "1.2.0-rc1": false} {
		if IsDevBuild(v) != want {
			t.Errorf("IsDevBuild(%s) != %v", v, want)
		}
	}
}
