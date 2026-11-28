package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

const osvQueryURL = "https://api.osv.dev/v1/query"

type AdvisoryRecord struct {
	ID        string
	Title     string
	Withdrawn bool
}

type AdvisoryPage struct {
	Records []AdvisoryRecord
	Next    string
}

// AdvisoryPage returns confirmed records from a partially invalid page along
// with the error, so callers can preserve evidence they have already read.
func (c *Client) AdvisoryPage(ctx context.Context, identity Identity, version, token string) (AdvisoryPage, error) {
	query := struct {
		Package   map[string]string `json:"package"`
		Version   string            `json:"version"`
		PageToken string            `json:"page_token,omitempty"`
	}{
		Package:   map[string]string{"ecosystem": identity.OSVEcosystem, "name": identity.Name},
		Version:   version,
		PageToken: token,
	}
	payload, err := json.Marshal(query)
	if err != nil {
		return AdvisoryPage{}, ErrRequest
	}
	var result struct {
		Records json.RawMessage `json:"vulns"`
		Next    json.RawMessage `json:"next_page_token"`
	}
	if err := c.read(ctx, http.MethodPost, osvQueryURL, payload, &result); err != nil {
		return AdvisoryPage{}, err
	}
	var page AdvisoryPage
	var invalid error
	if len(result.Next) > 0 && (result.Next[0] != '"' || json.Unmarshal(result.Next, &page.Next) != nil) {
		invalid = ErrInvalid
	}
	var records []json.RawMessage
	if len(result.Records) > 0 && (result.Records[0] != '[' || json.Unmarshal(result.Records, &records) != nil) {
		invalid = ErrInvalid
	}
	for _, record := range records {
		var advisory struct {
			ID        string          `json:"id"`
			Summary   json.RawMessage `json:"summary"`
			Withdrawn *time.Time      `json:"withdrawn"`
		}
		if err := json.Unmarshal(record, &advisory); err != nil || advisory.ID == "" {
			invalid = ErrInvalid
			continue
		}
		var title string
		if len(advisory.Summary) > 0 {
			_ = json.Unmarshal(advisory.Summary, &title)
		}
		page.Records = append(page.Records, AdvisoryRecord{
			ID: advisory.ID, Title: title, Withdrawn: advisory.Withdrawn != nil,
		})
	}
	return page, invalid
}
