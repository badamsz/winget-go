package installed

import (
	"strings"

	"winget-go/internal/platform"
	"winget-go/internal/source"
)

// Expect describes what a package's installer is expected to register in
// Apps & Features. It is built from the manifest being installed.
type Expect struct {
	Names        []string // PackageName and AppsAndFeaturesEntries display names
	Publishers   []string // manifest and AppsAndFeaturesEntries publishers
	ProductCodes []string // installer and AppsAndFeaturesEntries product codes
	PriorKeys    []string // ARP keys already recorded for this package
}

// minNameMatch is the shortest normalized name that may match by prefix,
// so that short names ("Go", "Git") only ever match exactly.
const minNameMatch = 5

// Attribute filters the ARP entries that changed while an installer ran
// (see Diff) down to the ones that belong to the package being installed.
//
// Other software can create or update ARP entries at the same time
// (self-updating browsers and launchers, Windows Update servicing .NET
// runtimes, ...). Recording those against the package makes List
// report them under the wrong Id, and upgrade then runs this package's
// installer for them. An entry left out here is not lost: List still
// correlates it by product code or name like any other installed app.
// So the filter is deliberately strict: an entry is kept only when its
// key was already ours, its product code is declared by the manifest, or
// its display name matches a name the manifest declares.
func Attribute(diff []platform.ARPEntry, x Expect) []platform.ARPEntry {
	prior := map[string]bool{}
	for _, k := range x.PriorKeys {
		prior[strings.ToLower(platform.LegacyARPKey(k))] = true
	}
	codes := map[string]bool{}
	for _, c := range x.ProductCodes {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			codes[c] = true
		}
	}
	var pubs []string
	for _, p := range x.Publishers {
		if n := source.NormalizePublisher(p); n != "" {
			pubs = append(pubs, n)
		}
	}
	var names []string
	for _, n := range x.Names {
		names = append(names, nameForms(n, pubs)...)
	}

	var out []platform.ARPEntry
	for _, e := range diff {
		switch {
		case prior[strings.ToLower(e.Key)]:
		case codes[strings.ToLower(e.KeyName)]:
		case nameMatches(nameForms(e.DisplayName, pubs), names):
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}

// nameForms returns the normalized forms of a display name, also with a
// leading publisher removed, so "Microsoft Visual Studio Code" and
// "Visual Studio Code" by Microsoft compare equal.
func nameForms(name string, pubs []string) []string {
	var out []string
	for _, n := range source.NormalizeName(name) {
		out = append(out, n)
		for _, p := range pubs {
			if rest := strings.TrimPrefix(n, p); rest != n && len(rest) >= minNameMatch {
				out = append(out, rest)
			}
		}
	}
	return out
}

// nameMatches reports whether any form of an ARP name equals, or starts
// with, any form of an expected name ("idriveversion" starts with
// "idrive"), or the reverse. Prefixes must be at least minNameMatch long.
func nameMatches(got, want []string) bool {
	for _, g := range got {
		for _, w := range want {
			if g == "" || w == "" {
				continue
			}
			if g == w {
				return true
			}
			short, long := g, w
			if len(short) > len(long) {
				short, long = long, short
			}
			if len(short) >= minNameMatch && strings.HasPrefix(long, short) {
				return true
			}
		}
	}
	return false
}
