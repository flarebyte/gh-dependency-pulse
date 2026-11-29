package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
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
	if result.Checked {
		headers = append(headers, "Status", "Reasons", "Age (days)", "Latest version", "Advisories")
	}
	if format == "markdown" {
		fmt.Fprintf(&body, "| %s |\n", strings.Join(headers, " | "))
		fmt.Fprintln(&body, "|"+strings.Repeat(" --- |", len(headers)))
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
	cells := []string{row.Package, listCell(row.Requirement), listCell(row.Version),
		row.VersionSource, row.Scope, listCell(row.NativeScope)}
	if row.RowCheck == nil {
		return cells
	}
	status := "Review"
	switch row.Status {
	case "pass":
		status = "Pass"
	case "fail":
		status = "Fail"
	}
	age := "—"
	if row.AgeDays != nil {
		age = strconv.FormatInt(*row.AgeDays, 10)
	}
	reasons := "—"
	if len(row.Reasons) > 0 {
		reasons = strings.Join(row.Reasons, ", ")
	}
	advisories := "—"
	if len(row.Advisories) > 0 {
		labels := make([]string, 0, len(row.Advisories))
		for _, advisory := range row.Advisories {
			label := advisory.ID
			if advisory.Title != nil {
				label += ": " + *advisory.Title
			}
			labels = append(labels, label)
		}
		advisories = strings.Join(labels, ", ")
	}
	return append(cells, status, reasons, age, listCell(row.LatestVersion), advisories)
}

func listCell(value *string) string {
	if value == nil {
		return "—"
	}
	return *value
}
