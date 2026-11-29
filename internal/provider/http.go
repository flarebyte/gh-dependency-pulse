package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const (
	requestTimeout = 10 * time.Second
	maxBodyBytes   = 10 << 20
)

// Client shares bounded HTTP handling across public package providers.
type Client struct {
	http   *http.Client
	gate   *requestGate
	latest *latestVersions
}

func NewClient(transport http.RoundTripper) *Client {
	return &Client{http: &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (c *Client) read(ctx context.Context, method, endpoint string, payload []byte, out any) error {
	return c.readAccept(ctx, method, endpoint, payload, "application/json", out)
}

func (c *Client) readAccept(ctx context.Context, method, endpoint string, payload []byte, accept string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return evidence.ErrRequest
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return evidence.ErrRequest
	}
	req.Header.Set("Accept", accept)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.gate != nil {
		if !c.gate.admit(ctx, req.URL.Hostname()) {
			return evidence.ErrRequest
		}
		defer c.gate.release()
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return evidence.ErrRequest
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		if c.gate != nil {
			c.gate.rateLimited(req.URL.Hostname())
		}
		return evidence.ErrRequest
	case http.StatusNotFound:
		return evidence.ErrNotFound
	case http.StatusOK:
	default:
		return evidence.ErrRequest
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil || ctx.Err() != nil {
		return evidence.ErrRequest
	}
	if len(body) > maxBodyBytes {
		return evidence.ErrInvalid
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return evidence.ErrInvalid
	}
	if err := json.Unmarshal(body, out); err != nil {
		return evidence.ErrInvalid
	}
	return nil
}
