package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
	"github.com/flarebyte/gh-dependency-pulse/internal/projectconfig"
	"github.com/spf13/cobra"
)

const listUsage = `Usage:
  gh dependency-pulse list <ecosystem> [--format markdown|json|table]

Lists direct npm or Go dependencies from the current directory.
`

func runList(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var format, minimumAge string
	var checked bool
	var code int
	cmd := &cobra.Command{Use: "list", SilenceErrors: true, SilenceUsage: true}
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetHelpFunc(func(*cobra.Command, []string) { code = writeExit(stdout, listUsage) })
	flags := cmd.Flags()
	flags.StringVar(&format, "format", "", "Output format")
	flags.BoolVar(&checked, "check", false, "Check listed releases")
	flags.StringVar(&minimumAge, "min-age-days", "", "Minimum age in days for checks")
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error {
		return errors.New("invalid list flags; use list --help")
	})
	cmd.RunE = func(_ *cobra.Command, args []string) error {
		if len(args) != 1 {
			return errors.New("list requires one ecosystem selector; use list --help")
		}
		descriptor, ok := ecosystem.Resolve(args[0])
		if !ok || (descriptor.Manifest != "npm" && descriptor.Manifest != "go") {
			return errors.New("list is not supported for this selector")
		}
		if checked {
			return errors.New("list --check is not supported yet")
		}
		if flags.Changed("min-age-days") {
			return errors.New("list --min-age-days requires --check")
		}
		dir, err := os.Getwd()
		if err != nil {
			return errors.New("could not determine the directory for dependency listing")
		}
		defaults, err := projectconfig.Load(dir)
		if err != nil {
			return err
		}
		if !flags.Changed("format") {
			format = defaults.Format
		}
		if format != "markdown" && format != "json" && format != "table" {
			return errors.New("list requires markdown, json, or table output")
		}
		result, err := listing.Read(dir, descriptor.Manifest)
		if err != nil {
			return err
		}
		if err := renderList(stdout, format, result); err != nil || !result.Complete {
			code = 1
		}
		return nil
	}
	if err := cmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	return code
}
