package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func renderList(out io.Writer, format string, result listing.Result) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(result)
	}

	var body strings.Builder
	if format == "markdown" {
		fmt.Fprintf(&body, "## %s dependencies from %s\n", escapeMarkdown(result.Ecosystem), escapeMarkdown(result.Manifest))
	} else {
		fmt.Fprintf(&body, "%s dependencies from %s\n", result.Ecosystem, result.Manifest)
	}
	if !result.Complete {
		fmt.Fprintln(&body, "Partial listing.")
	}
	for _, warning := range result.Warnings {
		if format == "markdown" {
			warning = escapeMarkdown(warning)
		}
		fmt.Fprintln(&body, warning)
	}
	fmt.Fprintln(&body)

	headers := []string{"Package", "Requirement", "Version", "Version source", "Scope", "Native scope"}
	if format == "markdown" {
		fmt.Fprintf(&body, "| %s |\n", strings.Join(headers, " | "))
		fmt.Fprintln(&body, "| --- | --- | --- | --- | --- | --- |")
		for _, row := range result.Packages {
			cells := listCells(row)
			for i := range cells {
				cells[i] = escapeMarkdown(cells[i])
			}
			fmt.Fprintf(&body, "| %s |\n", strings.Join(cells, " | "))
		}
	} else {
		table := tabwriter.NewWriter(&body, 0, 4, 2, ' ', 0)
		fmt.Fprintln(table, strings.Join(headers, "\t"))
		for _, row := range result.Packages {
			fmt.Fprintln(table, strings.Join(listCells(row), "\t"))
		}
		if err := table.Flush(); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, body.String())
	return err
}

func listCells(row listing.Row) []string {
	return []string{row.Package, listCell(row.Requirement), listCell(row.Version),
		row.VersionSource, row.Scope, listCell(row.NativeScope)}
}

func listCell(value *string) string {
	if value == nil {
		return "—"
	}
	return *value
}
