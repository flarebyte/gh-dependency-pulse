// Package cli implements the command-line entry point.
package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/flarebyte/gh-dependency-pulse/internal/projectconfig"
	"github.com/flarebyte/gh-dependency-pulse/internal/provider"
	"github.com/spf13/cobra"
)

const usage = `Usage:
  gh dependency-pulse check <ecosystem> <package> [--version <exact>] [--min-age-days <days>] [--format markdown|json] [--json]
  gh dependency-pulse install <ecosystem> <package> [--version <exact>] [--min-age-days <days>]
  gh dependency-pulse --help
  gh dependency-pulse --version
`

const checkUsage = `Usage:
  gh dependency-pulse check <ecosystem> <package> [--version <exact>] [--min-age-days <days>] [--format markdown|json] [--json]

Selectors: npm, javascript, js, typescript, ts, go, golang, pypi, python, py, uv,
           cargo, rust, maven, java, mvn, gradle, kotlin, kt.
Maven and Gradle checks take a group:artifact coordinate.
`

// Run executes the CLI and returns its process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunContext(context.Background(), args, stdout, stderr)
}

// RunContext executes the CLI with cancellation from the caller.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return run(ctx, args, stdout, stderr, nil, time.Now)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, transport http.RoundTripper, now func() time.Time) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		return writeExit(stdout, usage)
	}
	if len(args) == 1 && args[0] == "--version" {
		return writeExit(stdout, "gh-dependency-pulse (development build)\n")
	}
	switch args[0] {
	case "check":
		return runCheck(ctx, args[1:], stdout, stderr, transport, now)
	case "install":
		fmt.Fprintln(stderr, "install is not implemented yet")
		fmt.Fprintln(stderr, "Use gh dependency-pulse check <ecosystem> <package> to check a release.")
		fmt.Fprintln(stderr, "To install manually, use your project's package manager.")
	default:
		io.WriteString(stderr, "unsupported command or arguments; use --help\n")
	}
	return 2
}

func runCheck(ctx context.Context, args []string, stdout, stderr io.Writer, transport http.RoundTripper, now func() time.Time) int {
	var version, format, minimumAge string
	var code int
	var jsonAlias bool
	cmd := &cobra.Command{
		Use: "check", SilenceErrors: true, SilenceUsage: true,
	}
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetHelpFunc(func(*cobra.Command, []string) { code = writeExit(stdout, checkUsage) })
	flags := cmd.Flags()
	flags.StringVar(&version, "version", "", "Exact release version")
	flags.StringVar(&format, "format", "", "Output format")
	flags.StringVar(&minimumAge, "min-age-days", "", "Minimum age in days")
	flags.BoolVar(&jsonAlias, "json", false, "Emit JSON")
	// Flag errors can embed unchecked command-line text.
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error {
		return fmt.Errorf("invalid check flags; use check --help")
	})
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		const invalidCoordinates = "check requires a supported ecosystem and valid public package coordinates; use check --help"
		if len(args) != 2 {
			return fmt.Errorf(invalidCoordinates)
		}
		descriptor, supported := ecosystem.Resolve(args[0])
		if !supported {
			return fmt.Errorf(invalidCoordinates)
		}
		name, valid := descriptor.PackageName(args[1])
		if !valid {
			return fmt.Errorf(invalidCoordinates)
		}
		if flags.Changed("version") {
			version, valid = descriptor.ExactVersion(version)
			if !valid || !descriptor.ValidRelease(name, version) {
				return fmt.Errorf("--version requires an exact release version for the package")
			}
		}
		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("could not determine the working directory for project defaults")
		}
		defaults, err := projectconfig.Load(cwd)
		if err != nil {
			return err
		}
		age := defaults.MinAgeDays
		if flags.Changed("min-age-days") {
			age, err = strconv.Atoi(minimumAge)
			if err != nil || age < 0 {
				return fmt.Errorf("--min-age-days requires a nonnegative integer")
			}
		}
		if jsonAlias && !flags.Changed("format") {
			format = "json"
		} else if !flags.Changed("format") {
			format = defaults.Format
		}
		if (format != "json" && format != "markdown") || (jsonAlias && format != "json") {
			return fmt.Errorf("check requires markdown or json output with compatible formatting flags")
		}

		checkCtx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		client := provider.NewClient(transport)
		service := check.Service{Metadata: client, Advisories: client, Now: now}
		result := service.Run(checkCtx, check.Request{
			Identity: provider.Identity{
				Ecosystem: descriptor.Ecosystem, DepsSystem: descriptor.DepsSystem, OSVEcosystem: descriptor.OSVEcosystem,
				Name: name,
			},
			Version: version, MinimumAgeDays: age, IncludeLatest: true,
			RequireVerifiedRelease: descriptor.RequireVerifiedRelease,
			ValidVersion:           func(v string) bool { return descriptor.ValidRelease(name, v) },
		})
		if err := renderCheck(stdout, format, result); err != nil || result.Status != "pass" {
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

func writeExit(w io.Writer, value string) int {
	if _, err := io.WriteString(w, value); err != nil {
		return 1
	}
	return 0
}
