package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
)

func renderCheck(out io.Writer, format string, result check.Result) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(result)
	}

	var markdown strings.Builder
	fmt.Fprintf(&markdown, "## %s %s\n\n", escapeMarkdown(result.Ecosystem), escapeMarkdown(result.Package))
	fmt.Fprintf(&markdown, "- Status: %s\n- Version: %s\n- Latest version: %s\n",
		result.Status, displayText(result.Version), displayText(result.LatestVersion))
	age := "—"
	if result.AgeDays != nil {
		age = strconv.FormatInt(*result.AgeDays, 10)
	}
	fmt.Fprintf(&markdown, "- Age (days): %s\n- Coverage: %s\n", age, escapeMarkdown(result.Coverage))
	if len(result.Reasons) > 0 {
		fmt.Fprintln(&markdown, "- Reasons:")
		for _, reason := range result.Reasons {
			fmt.Fprintf(&markdown, "  - %s\n", escapeMarkdown(reason))
		}
	}
	if len(result.Advisories) > 0 {
		fmt.Fprintln(&markdown, "- Advisories:")
		for _, advisory := range result.Advisories {
			fmt.Fprintf(&markdown, "  - %s", escapeMarkdown(advisory.ID))
			if advisory.Title != nil {
				fmt.Fprintf(&markdown, ": %s", displayText(advisory.Title))
			}
			markdown.WriteByte('\n')
		}
	}
	_, err := io.WriteString(out, markdown.String())
	return err
}

func displayText(value *string) string {
	if value == nil {
		return "—"
	}
	return escapeMarkdown(*value)
}

func escapeMarkdown(value string) string {
	var escaped strings.Builder
	for _, r := range value {
		if strings.ContainsRune("\\`*_{}[]<>()#+-.!|&~", r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}
