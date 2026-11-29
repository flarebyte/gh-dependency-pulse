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
	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
	"github.com/flarebyte/gh-dependency-pulse/internal/install"
	"github.com/flarebyte/gh-dependency-pulse/internal/projectconfig"
	"github.com/flarebyte/gh-dependency-pulse/internal/provider"
	"github.com/spf13/cobra"
)

// Version is set by the release build.
var Version string

const usage = `Usage:
  gh dependency-pulse check <ecosystem> <package> [--version <exact>] [--min-age-days <days>] [--format markdown|json] [--json]
  gh dependency-pulse install <ecosystem> <package> [--version <exact>] [--min-age-days <days>]
  gh dependency-pulse list <ecosystem> [--check [--min-age-days <days>]] [--format markdown|json|table]
  gh dependency-pulse --help
  gh dependency-pulse --version
`

const checkUsage = `Usage:
  gh dependency-pulse check <ecosystem> <package> [--version <exact>] [--min-age-days <days>] [--format markdown|json] [--json]

Selectors: npm, javascript, js, typescript, ts, go, golang, pypi, python, py, uv,
           cargo, rust, maven, java, mvn, gradle, kotlin, kt, dart, pub, swift, swiftpm, spm.
Maven and Gradle checks take a group:artifact coordinate. Swift checks take a public GitHub HTTPS URL.
`

const installUsage = `Usage:
  gh dependency-pulse install <ecosystem> <package> [--version <exact>] [--min-age-days <days>]

Installs through npm, Cargo, uv, Go, Dart Pub, Gradle, or SwiftPM after the exact release passes its check.
`

// Run executes the CLI and returns its process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunContext(context.Background(), args, stdout, stderr)
}

// RunContext executes the CLI with cancellation from the caller.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return run(ctx, args, os.Stdin, stdout, stderr, nil, time.Now)
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, transport http.RoundTripper, now func() time.Time) int {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h")) {
		return writeExit(stdout, usage)
	}
	if len(args) == 1 && args[0] == "--version" {
		if Version != "" {
			return writeExit(stdout, "gh-dependency-pulse "+Version+"\n")
		}
		return writeExit(stdout, "gh-dependency-pulse (development build)\n")
	}
	switch args[0] {
	case "check", "install":
		return runPackageCommand(ctx, args, stdin, stdout, stderr, transport, now)
	case "list":
		return runList(ctx, args[1:], stdout, stderr, transport, now)
	default:
		io.WriteString(stderr, "unsupported command or arguments; use --help\n")
		return 2
	}
}

type packageOptions struct {
	version    string
	minimumAge string
	format     string
	json       bool
}

const unsupportedInstall = "native install is not supported for this selector\n" +
	"Use gh dependency-pulse check <ecosystem> <package> to check a release.\n" +
	"To install manually, use your project's package manager."

func runPackageCommand(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, transport http.RoundTripper, now func() time.Time) int {
	operation := args[0]
	installing := operation == "install"
	help := checkUsage
	if installing {
		help = installUsage
	}
	var code int
	var opts packageOptions
	cmd := &cobra.Command{Use: operation, SilenceErrors: true, SilenceUsage: true}
	cmd.SetArgs(append([]string{}, args[1:]...))
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetHelpFunc(func(*cobra.Command, []string) { code = writeExit(stdout, help) })
	flags := cmd.Flags()
	flags.StringVar(&opts.version, "version", "", "Exact release version")
	flags.StringVar(&opts.minimumAge, "min-age-days", "", "Minimum age in days")
	if !installing {
		flags.StringVar(&opts.format, "format", "", "Output format")
		flags.BoolVar(&opts.json, "json", false, "Emit JSON")
	}
	// Flag errors can embed unchecked command-line text.
	cmd.SetFlagErrorFunc(func(*cobra.Command, error) error {
		return fmt.Errorf("invalid %s flags; use %s --help", operation, operation)
	})
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		const invalidCoordinates = "%s requires a supported ecosystem and valid public package coordinates; use %s --help"
		if len(args) != 2 {
			return fmt.Errorf(invalidCoordinates, operation, operation)
		}
		descriptor, supported := ecosystem.Resolve(args[0])
		var manager install.Manager
		if installing {
			manager, supported = install.Resolve(descriptor.Manager)
			if !supported {
				return fmt.Errorf(unsupportedInstall)
			}
			if err := manager.ValidateEnvironment(); err != nil {
				return err
			}
		}
		if !supported {
			return fmt.Errorf(invalidCoordinates, operation, operation)
		}
		name, valid := descriptor.PackageName(args[1])
		if !valid || (installing && !manager.ValidateOperand(name)) {
			return fmt.Errorf(invalidCoordinates, operation, operation)
		}

		request, defaults, err := opts.prepareCheck(cmd, descriptor, name)
		if err != nil {
			return err
		}
		format := ""
		if !installing {
			request.IncludeLatest = true
			format, err = opts.checkFormat(cmd, defaults.Format)
			if err != nil {
				return err
			}
		}

		result := checkRelease(cmd.Context(), descriptor, request, transport, now)
		if installing {
			code = finishInstall(result, stderr, func(name, version string) int {
				return manager.Run(cmd.Context(), name, version, stdin, stdout, stderr)
			})
			return nil
		}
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

func (o packageOptions) prepareCheck(cmd *cobra.Command, descriptor ecosystem.Descriptor, name string) (check.Request, projectconfig.Defaults, error) {
	request := check.Request{
		Identity: evidence.Identity{
			Ecosystem: descriptor.Ecosystem, OSVEcosystem: descriptor.OSVEcosystem,
			Name: name, OSVName: descriptor.AdvisoryName(name),
		},
		RequireVerifiedRelease: descriptor.RequireVerifiedRelease,
		ValidVersion:           func(v string) bool { return descriptor.ValidRelease(name, v) },
	}
	if cmd.Flags().Changed("version") {
		version, ok := descriptor.ExactVersion(o.version)
		if !ok || !request.ValidVersion(version) {
			return request, projectconfig.Defaults{}, fmt.Errorf("--version requires an exact release version for the package")
		}
		request.Version = version
	}
	cwd, err := os.Getwd()
	if err != nil {
		return request, projectconfig.Defaults{}, fmt.Errorf("could not determine the working directory for project defaults")
	}
	defaults, err := projectconfig.Load(cwd)
	if err != nil {
		return request, defaults, err
	}
	request.MinimumAgeDays = defaults.MinAgeDays
	if cmd.Flags().Changed("min-age-days") {
		age, err := strconv.Atoi(o.minimumAge)
		if err != nil || age < 0 {
			return request, defaults, fmt.Errorf("--min-age-days requires a nonnegative integer")
		}
		request.MinimumAgeDays = age
	}
	return request, defaults, nil
}

func (o packageOptions) checkFormat(cmd *cobra.Command, defaultFormat string) (string, error) {
	if !cmd.Flags().Changed("format") {
		if o.json {
			return "json", nil
		}
		return defaultFormat, nil
	}
	if (o.format != "json" && o.format != "markdown") || (o.json && o.format != "json") {
		return "", fmt.Errorf("check requires markdown or json output with compatible formatting flags")
	}
	return o.format, nil
}

func checkRelease(ctx context.Context, descriptor ecosystem.Descriptor, request check.Request, transport http.RoundTripper, now func() time.Time) check.Result {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := provider.NewClient(transport)
	service := check.Service{Metadata: metadataFor(client, descriptor), Advisories: client, Now: now}
	return service.Run(ctx, request)
}

func metadataFor(client *provider.Client, descriptor ecosystem.Descriptor) check.MetadataReader {
	switch descriptor.Ecosystem {
	case "pub":
		return provider.NewPub(client)
	case "swift":
		return provider.NewSwift(client)
	default:
		return provider.NewDepsDev(client, descriptor.DepsSystem)
	}
}

func finishInstall(result check.Result, stderr io.Writer, launch func(name, version string) int) int {
	if result.Status != "pass" || result.Version == nil {
		fmt.Fprintln(stderr, "Dependency check blocked installation.")
		_ = renderCheck(stderr, "markdown", result)
		return 1
	}
	return launch(result.Package, *result.Version)
}

func writeExit(w io.Writer, value string) int {
	if _, err := io.WriteString(w, value); err != nil {
		return 1
	}
	return 0
}
