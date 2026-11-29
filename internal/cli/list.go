package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
	"github.com/flarebyte/gh-dependency-pulse/internal/projectconfig"
	"github.com/flarebyte/gh-dependency-pulse/internal/provider"
	"github.com/spf13/cobra"
)

const listUsage = `Usage:
  gh dependency-pulse list <ecosystem> [--check [--min-age-days <days>]] [--format markdown|json|table]

Lists direct npm, Go, Python, Cargo, Dart Pub, Maven, Gradle, or SwiftPM dependencies from the current directory.
`

func runList(ctx context.Context, args []string, stdout, stderr io.Writer, transport http.RoundTripper, now func() time.Time) int {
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
		if !ok || !listing.Supports(descriptor.Manifest) {
			return errors.New("list is not supported for this selector")
		}
		if !checked && flags.Changed("min-age-days") {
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
		age := defaults.MinAgeDays
		if flags.Changed("min-age-days") {
			age, err = strconv.Atoi(minimumAge)
			if err != nil || age < 0 {
				return errors.New("--min-age-days requires a nonnegative integer")
			}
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
		passed := true
		if checked {
			if len(result.Packages) > listing.MaxCheckedRows {
				if err := renderList(stdout, format, result); err != nil {
					return errors.New("could not write the plain dependency listing")
				}
				if flusher, ok := stdout.(interface{ Flush() error }); ok {
					if err := flusher.Flush(); err != nil {
						return errors.New("could not flush the plain dependency listing")
					}
				}
				return fmt.Errorf("list --check supports at most %d direct dependency rows", listing.MaxCheckedRows)
			}
			passed = checkListing(ctx, &result, descriptor, age, transport, now)
		}
		if err := renderList(stdout, format, result); err != nil || !result.Complete || !passed {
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

type batchMetadata struct {
	check.MetadataReader
	client *provider.Client
}

func (m batchMetadata) DefaultVersion(ctx context.Context, identity evidence.Identity) (string, error) {
	return m.client.LatestVersion(ctx, identity, m.MetadataReader.DefaultVersion)
}

func checkListing(ctx context.Context, result *listing.Result, descriptor ecosystem.Descriptor, age int, transport http.RoundTripper, now func() time.Time) bool {
	result.Checked = true
	client := provider.NewBatchClient(transport)
	passed := listing.Enrich(ctx, result, func(ctx context.Context, row listing.Row) check.Result {
		name, nameOK := descriptor.PackageName(row.Package)
		version, versionOK := descriptor.ExactVersion(*row.Version)
		if !nameOK || !versionOK || !descriptor.ValidRelease(name, version) {
			return check.Result{Status: "review", Reasons: []string{"EXACT_VERSION_UNKNOWN"}}
		}
		service := check.Service{
			Metadata:   batchMetadata{MetadataReader: metadataFor(client, descriptor), client: client},
			Advisories: client, Now: now,
		}
		return service.Run(ctx, check.Request{
			Identity: evidence.Identity{Ecosystem: descriptor.Ecosystem, OSVEcosystem: descriptor.OSVEcosystem, Name: name, OSVName: descriptor.AdvisoryName(name)},
			Version:  version, MinimumAgeDays: age, IncludeLatest: true,
			RequireVerifiedRelease: descriptor.RequireVerifiedRelease,
			ValidVersion:           func(v string) bool { return descriptor.ValidRelease(name, v) },
		})
	})
	result.Warnings = append(result.Warnings, client.Warnings()...)
	return passed
}
