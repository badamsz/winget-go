package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"winget-go/internal/engine"
)

// lookupCmd finds packages for application names and prints JSON. It is a
// winget-go command (native winget has no equivalent), used by tools on
// other platforms, such as Mac Update Manager, to find the winget package,
// publisher, homepage and GitHub repository of an app they know by name.
func lookupCmd(o Options) *cobra.Command {
	var input, publisher, src string
	var details bool
	var limit int
	cmd := &cobra.Command{
		Use:   "lookup [name...]",
		Short: "Find packages for application names (JSON output)",
		Long: "Finds packages whose name matches an application name, exactly or after winget's\n" +
			"display-name normalization, and prints the matches as JSON.\n\n" +
			"Names come from the arguments, or with --input from a JSON array of\n" +
			"{\"key\": ..., \"name\": ..., \"publisher\": ...} objects (\"-\" reads stdin).\n" +
			"--details reads each match's latest manifest for its publisher, homepage,\n" +
			"release notes and GitHub repository.",
		RunE: func(cmd *cobra.Command, args []string) error {
			var queries []engine.AppQuery
			for _, name := range args {
				queries = append(queries, engine.AppQuery{Key: name, Name: name, Publisher: publisher})
			}
			if input != "" {
				var r io.Reader = os.Stdin
				if input != "-" {
					f, err := os.Open(input)
					if err != nil {
						return err
					}
					defer f.Close()
					r = f
				}
				var more []engine.AppQuery
				if err := json.NewDecoder(r).Decode(&more); err != nil {
					return fmt.Errorf("read %s: %w", input, err)
				}
				queries = append(queries, more...)
			}
			if len(queries) == 0 {
				return errors.New("give application names or --input")
			}
			e, err := openEngine(cmd.Context(), o, src)
			if err != nil {
				return err
			}
			defer e.Close()
			results := e.LookupApps(cmd.Context(), queries, details, limit)
			enc := json.NewEncoder(o.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(struct {
				Results []engine.AppLookup `json:"results"`
			}{results})
		},
	}
	f := cmd.Flags()
	f.StringVar(&input, "input", "", "Read queries from a JSON file (\"-\" for stdin)")
	f.StringVar(&publisher, "publisher", "", "Publisher for names given as arguments (narrows normalized matches)")
	f.BoolVar(&details, "details", false, "Read each match's manifest for publisher, URLs and GitHub repository")
	f.IntVar(&limit, "limit", 3, "Matches per name")
	f.StringVarP(&src, "source", "s", "", "Use only this source")
	return cmd
}
