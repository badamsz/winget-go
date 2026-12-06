package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"winget-go/internal/manifest"
	"winget-go/internal/source"
)

type fakeIndex struct {
	byName       map[string][]*source.Package // exact, lowercased
	byNormalized map[string][]*source.Package // lowercased name
}

func (f fakeIndex) Search(q source.Query) ([]source.Result, error) {
	var out []source.Result
	for _, p := range f.byName[strings.ToLower(q.Term)] {
		out = append(out, source.Result{Package: p, Field: source.FieldName, MatchType: source.MatchCaseInsensitive})
	}
	return out, nil
}

func (f fakeIndex) ByNormalizedName(name, _ string) ([]*source.Package, error) {
	return f.byNormalized[strings.ToLower(name)], nil
}

func TestLookupApps(t *testing.T) {
	makemkv := &source.Package{ID: "GuinpinSoft.MakeMKV", Name: "MakeMKV", LatestVersion: "1.18.3"}
	moolticute := &source.Package{ID: "Mooltipass.Moolticute", Name: "Moolticute", LatestVersion: "1.04.0"}
	other := &source.Package{ID: "Someone.MakeMKVHelper", Name: "MakeMKV Helper", LatestVersion: "0.1"}
	idx := fakeIndex{
		byName: map[string][]*source.Package{"makemkv": {makemkv}, "moolticute": {moolticute}},
		// Normalized lookups find the exact match again plus a weaker one.
		byNormalized: map[string][]*source.Package{"makemkv": {makemkv, other}},
	}
	manifests := map[string]*manifest.Manifest{
		"GuinpinSoft.MakeMKV": {PackageVersion: "1.18.4", Locale: manifest.Locale{
			Publisher: "GuinpinSoft inc", PackageUrl: "https://www.makemkv.com/", ReleaseNotesUrl: "https://www.makemkv.com/download/history.html",
		}},
		"Mooltipass.Moolticute": {PackageVersion: "1.04.0", Locale: manifest.Locale{Publisher: "Mooltipass"},
			Installers: []manifest.Installer{{InstallerUrl: "https://github.com/mooltipass/moolticute/releases/download/v1.04.0/moolticute_setup.exe"}}},
	}
	fetch := func(_ context.Context, p *source.Package) (*manifest.Manifest, error) {
		if m, ok := manifests[p.ID]; ok {
			return m, nil
		}
		return nil, errors.New("offline")
	}
	queries := []AppQuery{
		{Key: "/Applications/MakeMKV.app", Name: "MakeMKV"},
		{Key: "/Applications/Moolticute.app", Name: "Moolticute"},
		{Key: "/Applications/Nothing.app", Name: "Nothing Here"},
		{Key: "blank", Name: "  "},
	}
	got := lookupApps(context.Background(), []namedIndex{{"winget", idx}}, queries, true, 0, fetch)

	if len(got) != 4 || got[0].Key != "/Applications/MakeMKV.app" {
		t.Fatalf("results not in query order: %+v", got)
	}
	mk := got[0].Matches
	if len(mk) != 2 || mk[0].ID != "GuinpinSoft.MakeMKV" || mk[0].MatchedBy != "name" || mk[1].MatchedBy != "normalizedName" {
		t.Fatalf("MakeMKV matches: %+v", mk)
	}
	if mk[0].Version != "1.18.4" || mk[0].Publisher != "GuinpinSoft inc" || mk[0].ReleaseNotesURL == "" {
		t.Errorf("MakeMKV details: %+v", mk[0])
	}
	if mk[1].Publisher != "" {
		t.Errorf("a failed manifest fetch leaves the match without details: %+v", mk[1])
	}
	mo := got[1].Matches
	if len(mo) != 1 || mo[0].GitHubRepository != "mooltipass/moolticute" || mo[0].GitHubTagPrefix != "v" {
		t.Errorf("Moolticute: %+v", mo)
	}
	if len(got[2].Matches) != 0 || got[2].Matches == nil {
		t.Errorf("no match must be an empty list, not null: %+v", got[2])
	}

	// Without details no manifest is read.
	plain := lookupApps(context.Background(), []namedIndex{{"winget", idx}}, queries[:1], false, 1, fetch)
	if len(plain[0].Matches) != 1 || plain[0].Matches[0].Publisher != "" || plain[0].Matches[0].Version != "1.18.3" {
		t.Errorf("plain lookup: %+v", plain[0])
	}
}

func TestRepositoryOf(t *testing.T) {
	cases := map[string]string{
		"https://github.com/mooltipass/moolticute": "mooltipass/moolticute",
		"https://github.com/owner/repo.git":        "owner/repo",
		"https://github.com/owner/repo/releases":   "owner/repo",
		"https://github.com/sponsors/someone":      "",
		"https://owner.github.io/repo":             "",
		"https://example.com/owner/repo":           "",
	}
	for in, want := range cases {
		if got := repositoryOf(in); got != want {
			t.Errorf("repositoryOf(%q) = %q, want %q", in, got, want)
		}
	}
	if tagPrefix("desktop-v2026.11.0") != "desktop-v" || tagPrefix("1.5.3") != "" || tagPrefix("nightly") != "" {
		t.Error("tagPrefix")
	}
}
