package setup

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"winget-go/internal/config"
	"winget-go/internal/exclude"
)

// setting is one KEY=VALUE pair of a winget-go.env file.
type setting struct{ key, value string }

// envPlan is what the installer does with the settings file. content is
// nil when the file is left alone.
type envPlan struct {
	content []byte
	from    string // description for the summary
}

// planEnv works out the settings file to write.
//
//   - supplied only: the file is copied verbatim, comments included.
//   - overrides: they are applied on top of the supplied file or, if
//     none, the file already installed, and the result is rendered anew.
//   - neither: the installed file (if any) is kept as it is.
//
// An override with an empty value removes the key.
func planEnv(supplied, existing string, overrides []setting) (envPlan, error) {
	var base []setting
	from := ""
	if supplied != "" {
		raw, err := os.ReadFile(supplied)
		if err != nil {
			return envPlan{}, fmt.Errorf("settings file: %w", err)
		}
		if base, err = parseEnv(supplied); err != nil {
			return envPlan{}, err
		}
		if err := validate(supplied, base); err != nil {
			return envPlan{}, err
		}
		if len(overrides) == 0 {
			return envPlan{content: raw, from: "copied from " + supplied}, nil
		}
		from = supplied + " plus command-line settings"
	} else {
		if len(overrides) == 0 {
			return envPlan{}, nil
		}
		from = "command-line settings"
		if _, err := os.Stat(existing); err == nil {
			if base, err = parseEnv(existing); err != nil {
				return envPlan{}, err
			}
			from = "the installed settings plus command-line settings"
		}
	}
	merged := merge(base, overrides)
	if err := validate("settings", merged); err != nil {
		return envPlan{}, err
	}
	return envPlan{content: []byte(render(merged)), from: from}, nil
}

func parseEnv(file string) ([]setting, error) {
	pairs, err := config.ParseEnvFile(file)
	if err != nil {
		return nil, err
	}
	out := make([]setting, len(pairs))
	for i, kv := range pairs {
		out[i] = setting{kv[0], kv[1]}
	}
	return out, nil
}

// merge folds duplicate keys the way winget-go reads them (the first
// scalar wins, list values combine) and applies the overrides in order.
func merge(base, overrides []setting) []setting {
	var out []setting
	idx := map[string]int{}
	for _, s := range base {
		if i, ok := idx[s.key]; ok {
			if config.IsListKey(s.key) {
				out[i].value += "\n" + s.value
			}
			continue
		}
		idx[s.key] = len(out)
		out = append(out, s)
	}
	for _, o := range overrides {
		if i, ok := idx[o.key]; ok {
			out[i].value = o.value
			continue
		}
		idx[o.key] = len(out)
		out = append(out, o)
	}
	kept := out[:0]
	for _, s := range out {
		if s.value != "" {
			kept = append(kept, s)
		}
	}
	return kept
}

// validate rejects settings winget-go would ignore or fail on later, so
// a deployment fails at install time rather than on every run.
func validate(origin string, settings []setting) error {
	var errs []error
	for _, s := range settings {
		if !config.AllowedKey(s.key) {
			errs = append(errs, fmt.Errorf("%s: %s is not a winget-go setting (only WINGET_GO_*, GITHUB_TOKEN and GH_TOKEN)", origin, s.key))
			continue
		}
		v := strings.TrimSpace(s.value)
		switch s.key {
		case "WINGET_GO_ENV_FILE":
			errs = append(errs, fmt.Errorf("%s: WINGET_GO_ENV_FILE only works as a real environment variable", origin))
		case "WINGET_GO_BACKEND":
			switch strings.ToLower(v) {
			case "auto", "native", "portable":
			default:
				errs = append(errs, fmt.Errorf("%s: WINGET_GO_BACKEND=%q: use auto, native or portable", origin, s.value))
			}
		case "WINGET_GO_AUTOUPDATE_MINUTES":
			if n, err := strconv.Atoi(v); err != nil || n < 0 {
				errs = append(errs, fmt.Errorf("%s: WINGET_GO_AUTOUPDATE_MINUTES=%q: use a whole number of minutes (0 = never)", origin, s.value))
			}
		case "WINGET_GO_EXCLUDE":
			if err := (&exclude.List{}).Add(origin, exclude.Split(s.value)...); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// render writes settings in the format config.ParseEnvFile reads.
// Values are double-quoted; new lines stay literal so lists remain
// readable.
func render(settings []setting) string {
	var b strings.Builder
	b.WriteString("# winget-go settings, written by winget-go-setup.\n")
	b.WriteString("# See winget-go.env.example in the release for every setting.\n")
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	for _, s := range settings {
		fmt.Fprintf(&b, "%s=\"%s\"\n", s.key, esc.Replace(s.value))
	}
	return b.String()
}

// parseSet parses a --set KEY=VALUE argument.
func parseSet(arg string) (setting, error) {
	k, v, ok := strings.Cut(arg, "=")
	k = strings.TrimSpace(k)
	if !ok || k == "" || strings.ContainsAny(k, " \t") {
		return setting{}, fmt.Errorf("--set %q: expected KEY=VALUE", arg)
	}
	return setting{k, v}, nil
}
