package check

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/provider"
)

const (
	maxAdvisoryPages = 10
	maxIDRunes       = 256
	maxTitleRunes    = 512
)

type Advisory struct {
	ID    string  `json:"id"`
	Title *string `json:"title"`
}

func (s Service) collectAdvisories(ctx context.Context, identity provider.Identity, version string, result *Result) bool {
	items := make(map[string]*string)
	seenTokens := make(map[string]bool)
	complete := false
	valid := true
	token := ""
	for range maxAdvisoryPages {
		if ctx.Err() != nil {
			break
		}
		page, err := s.Advisories.AdvisoryPage(ctx, identity, version, token)
		for _, item := range page.Records {
			if item.Withdrawn {
				continue
			}
			id := advisoryID(item.ID)
			if id == "" {
				valid = false
				continue
			}
			title := advisoryTitle(item.Title)
			previous := items[id]
			switch {
			case title != nil && (previous == nil || *title < *previous):
				items[id] = title
			case previous == nil:
				items[id] = nil
			}
		}
		if err != nil {
			valid = false
		}
		if ctx.Err() != nil {
			break
		}
		if page.Next == "" {
			complete = valid
			break
		}
		if seenTokens[page.Next] {
			break
		}
		token = page.Next
		seenTokens[token] = true
	}

	for id := range items {
		result.AdvisoryIDs = append(result.AdvisoryIDs, id)
	}
	slices.Sort(result.AdvisoryIDs)
	for _, id := range result.AdvisoryIDs {
		result.Advisories = append(result.Advisories, Advisory{ID: id, Title: items[id]})
	}
	return complete
}

func unsafeRune(r rune) bool {
	return !unicode.IsPrint(r) || r == utf8.RuneError
}

func advisoryID(raw string) string {
	if strings.TrimSpace(raw) == "" || strings.Contains(raw, "://") || strings.ContainsRune(raw, '@') {
		return ""
	}
	var out strings.Builder
	count := 0
	for _, r := range raw {
		if count == maxIDRunes {
			out.WriteRune('…')
			break
		}
		count++
		switch {
		case unsafeRune(r):
			escaped := strconv.QuoteRuneToASCII(r)
			out.WriteString(escaped[1 : len(escaped)-1])
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(":_.-", r):
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, `\u{%x}`, r)
		}
	}
	return out.String()
}

func advisoryTitle(raw string) *string {
	if len(raw) > 4*maxTitleRunes || utf8.RuneCountInString(raw) > maxTitleRunes || strings.ContainsFunc(raw, unsafeRune) {
		return nil
	}
	title := strings.TrimSpace(raw)
	if title == "" || unsafeTitleURL(title) {
		return nil
	}
	return &title
}

var titleURL = regexp.MustCompile(`(?:[A-Za-z][A-Za-z0-9+.-]*:)?//[^[:space:]<>]+`)

func unsafeTitleURL(title string) bool {
	for _, candidate := range titleURL.FindAllString(title, -1) {
		parsed, err := url.Parse(strings.TrimRight(candidate, ").,;]"))
		// Credentials can be present in URL userinfo, queries or fragments.
		if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return true
		}
	}
	return false
}
