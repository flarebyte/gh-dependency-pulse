package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const osvQueryURL = "https://api.osv.dev/v1/query"

// AdvisoryPage returns confirmed records from a partially invalid page along
// with the error, so callers can preserve evidence they have already read.
func (c *Client) AdvisoryPage(ctx context.Context, identity evidence.Identity, version, token string) (evidence.AdvisoryPage, error) {
	name := identity.OSVName
	if name == "" {
		name = identity.Name
	}
	query := struct {
		Package   map[string]string `json:"package"`
		Version   string            `json:"version"`
		PageToken string            `json:"page_token,omitempty"`
	}{
		Package:   map[string]string{"ecosystem": identity.OSVEcosystem, "name": name},
		Version:   version,
		PageToken: token,
	}
	payload, err := json.Marshal(query)
	if err != nil {
		return evidence.AdvisoryPage{}, evidence.ErrRequest
	}
	var result struct {
		Records json.RawMessage `json:"vulns"`
		Next    json.RawMessage `json:"next_page_token"`
	}
	if err := c.read(ctx, http.MethodPost, osvQueryURL, payload, &result); err != nil {
		return evidence.AdvisoryPage{}, err
	}
	var page evidence.AdvisoryPage
	var invalid error
	if len(result.Next) > 0 && (result.Next[0] != '"' || json.Unmarshal(result.Next, &page.Next) != nil) {
		invalid = evidence.ErrInvalid
	}
	var records []json.RawMessage
	if len(result.Records) > 0 && (result.Records[0] != '[' || json.Unmarshal(result.Records, &records) != nil) {
		invalid = evidence.ErrInvalid
	}
	for _, record := range records {
		var advisory struct {
			ID        string          `json:"id"`
			Summary   json.RawMessage `json:"summary"`
			Withdrawn *time.Time      `json:"withdrawn"`
		}
		if err := json.Unmarshal(record, &advisory); err != nil || advisory.ID == "" {
			invalid = evidence.ErrInvalid
			continue
		}
		var title string
		if len(advisory.Summary) > 0 {
			_ = json.Unmarshal(advisory.Summary, &title)
		}
		page.Records = append(page.Records, evidence.AdvisoryRecord{
			ID: advisory.ID, Title: title, Withdrawn: advisory.Withdrawn != nil,
		})
	}
	return page, invalid
}
