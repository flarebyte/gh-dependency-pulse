package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	maxBodyBytes   = 10 << 20
)

var (
	ErrNotFound = errors.New("release metadata not found")
	ErrInvalid  = errors.New("invalid provider response")
	ErrRequest  = errors.New("provider request failed")
)

// Client shares bounded HTTP handling across public package providers.
type Client struct {
	http *http.Client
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
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return ErrRequest
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return ErrRequest
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ErrRequest
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusOK:
	default:
		return ErrRequest
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil || ctx.Err() != nil {
		return ErrRequest
	}
	if len(body) > maxBodyBytes {
		return ErrInvalid
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return ErrInvalid
	}
	if err := json.Unmarshal(body, out); err != nil {
		return ErrInvalid
	}
	return nil
}
