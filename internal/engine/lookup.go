package engine

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"winget-go/internal/github"
	"winget-go/internal/manifest"
	"winget-go/internal/source"
)

// AppQuery is an application found outside winget's world (for example a
// Mac app) to look for in the sources by name.
type AppQuery struct {
	// Key is echoed back so callers can pair results with their apps.
	Key       string `json:"key"`
	Name      string `json:"name"`
	Publisher string `json:"publisher,omitempty"`
}

// AppMatch is a package that may be the same product.
type AppMatch struct {
	Source  string `json:"source"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// MatchedBy is "name" (the package name equals the app name, ignoring
	// case) or "normalizedName" (winget's display-name normalization).
	MatchedBy string `json:"matchedBy"`

	// Filled from the latest manifest when details are requested.
	Publisher        string `json:"publisher,omitempty"`
	PublisherURL     string `json:"publisherUrl,omitempty"`
	Homepage         string `json:"homepage,omitempty"`
	ReleaseNotesURL  string `json:"releaseNotesUrl,omitempty"`
	GitHubRepository string `json:"githubRepository,omitempty"`
	// GitHubTagPrefix is the part of the release tag before the version
	// ("v", "desktop-v"), for repositories that release several products.
	GitHubTagPrefix string `json:"githubTagPrefix,omitempty"`
}

// AppLookup is the result for one query.
type AppLookup struct {
	Key     string     `json:"key"`
	Matches []AppMatch `json:"matches"`
}

// appIndex is the part of a source that lookups need.
type appIndex interface {
	Search(q source.Query) ([]source.Result, error)
	ByNormalizedName(name, publisher string) ([]*source.Package, error)
}

// manifestFunc returns a package's latest manifest.
type manifestFunc func(ctx context.Context, p *source.Package) (*manifest.Manifest, error)

// LookupApps finds packages for application names across every source.
// With details, each match's latest manifest is read for its publisher,
// URLs and GitHub repository. limit caps matches per query (0 = 3).
func (e *Engine) LookupApps(ctx context.Context, queries []AppQuery, details bool, limit int) []AppLookup {
	indexes := make([]namedIndex, 0, len(e.Sources))
	for _, s := range e.Sources {
		indexes = append(indexes, namedIndex{name: s.Config.Name, index: s})
	}
	fetch := func(ctx context.Context, p *source.Package) (*manifest.Manifest, error) {
		m, _, err := p.Manifest(ctx, "")
		return m, err
	}
	return lookupApps(ctx, indexes, queries, details, limit, fetch)
}

type namedIndex struct {
	name  string
	index appIndex
}

func lookupApps(ctx context.Context, indexes []namedIndex, queries []AppQuery, details bool, limit int, fetch manifestFunc) []AppLookup {
	if limit <= 0 {
		limit = 3
	}
	out := make([]AppLookup, len(queries))
	type pending struct {
		result, match int
		pkg           *source.Package
	}
	var work []pending

	for qi, q := range queries {
		out[qi] = AppLookup{Key: q.Key, Matches: []AppMatch{}}
		name := strings.TrimSpace(q.Name)
		if name == "" {
			continue
		}
		seen := map[string]bool{}
		add := func(src string, p *source.Package, by string) {
			if len(out[qi].Matches) >= limit || seen[src+"\x00"+p.ID] {
				return
			}
			seen[src+"\x00"+p.ID] = true
			out[qi].Matches = append(out[qi].Matches, AppMatch{
				Source: src, ID: p.ID, Name: p.Name, Version: p.LatestVersion, MatchedBy: by,
			})
			work = append(work, pending{qi, len(out[qi].Matches) - 1, p})
		}
		for _, ix := range indexes {
			if rs, err := ix.index.Search(source.Query{Term: name, Fields: []source.Field{source.FieldName}, Exact: true}); err == nil {
				for _, r := range rs {
					add(ix.name, r.Package, "name")
				}
			}
		}
		for _, ix := range indexes {
			if ps, err := ix.index.ByNormalizedName(name, q.Publisher); err == nil {
				for _, p := range ps {
					add(ix.name, p, "normalizedName")
				}
			}
		}
	}

	if !details || fetch == nil {
		return out
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, 8)
	for _, w := range work {
		wg.Add(1)
		go func(w pending) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			m, err := fetch(ctx, w.pkg)
			if err != nil || m == nil {
				return
			}
			mu.Lock()
			fillDetails(&out[w.result].Matches[w.match], m)
			mu.Unlock()
		}(w)
	}
	wg.Wait()
	return out
}

func fillDetails(a *AppMatch, m *manifest.Manifest) {
	l := m.Localized("en-US")
	a.Publisher = strings.TrimSpace(l.Publisher)
	a.PublisherURL = strings.TrimSpace(l.PublisherUrl)
	a.Homepage = strings.TrimSpace(l.PackageUrl)
	a.ReleaseNotesURL = strings.TrimSpace(l.ReleaseNotesUrl)
	if m.PackageVersion != "" {
		a.Version = m.PackageVersion
	}
	for _, inst := range m.Installers {
		if ref, ok := github.ParseReleaseURL(inst.InstallerUrl); ok {
			a.GitHubRepository = ref.Owner + "/" + ref.Repo
			a.GitHubTagPrefix = tagPrefix(ref.Tag)
			return
		}
	}
	for _, u := range []string{a.Homepage, a.ReleaseNotesURL, a.PublisherURL} {
		if repo := repositoryOf(u); repo != "" {
			a.GitHubRepository = repo
			return
		}
	}
}

// tagPrefix returns the part of a tag before its first digit.
func tagPrefix(tag string) string {
	if i := strings.IndexAny(tag, "0123456789"); i >= 0 {
		return tag[:i]
	}
	return ""
}

// repositoryOf returns "owner/repo" for a github.com URL, or "".
func repositoryOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Host, "github.com") {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	switch strings.ToLower(parts[0]) {
	case "orgs", "users", "sponsors", "apps", "marketplace", "settings", "features", "topics":
		return ""
	}
	return parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
}
