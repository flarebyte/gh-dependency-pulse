package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

func TestBatchClientBoundsHTTPRequestsAcrossProviders(t *testing.T) {
	started := make(chan string, 6)
	release := make(chan struct{})
	client := NewBatchClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		started <- req.URL.Hostname()
		select {
		case <-release:
			return response(200, "{}"), nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer close(release)
	endpoints := []string{depsDevURL, osvQueryURL, pubPackagesURL, depsDevURL, osvQueryURL}
	done := make(chan error, len(endpoints))
	for _, endpoint := range endpoints {
		go func() {
			var out any
			done <- client.read(ctx, http.MethodGet, endpoint, nil, &out)
		}()
	}
	for range len(endpoints) {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("request did not start")
		}
	}
	sixth, cancelSixth := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelSixth()
	var out any
	if err := client.read(sixth, http.MethodGet, pubPackagesURL, nil, &out); !errors.Is(err, evidence.ErrRequest) {
		t.Fatalf("blocked request returned %v", err)
	}
	if len(started) != 0 {
		t.Fatal("a sixth request reached the HTTP transport")
	}
	cancel()
	for range len(endpoints) {
		if err := <-done; !errors.Is(err, evidence.ErrRequest) {
			t.Errorf("in-flight request after cancellation returned %v", err)
		}
	}
}

func TestBatchClientStopsOnlyRateLimitedProvider(t *testing.T) {
	siblingStarted := make(chan struct{})
	completeSibling := make(chan struct{})
	calls := make(chan string, 10)
	client := NewBatchClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		calls <- req.URL.Hostname()
		switch req.URL.Path {
		case "/v3/systems/in-flight":
			close(siblingStarted)
			select {
			case <-completeSibling:
				return response(200, "{}"), nil
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		case "/v3/systems/", "/v1/query":
			return response(429, "{}"), nil
		default:
			return response(200, "{}"), nil
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sibling := make(chan error, 1)
	go func() {
		var out any
		sibling <- client.read(ctx, http.MethodGet, depsDevURL+"in-flight", nil, &out)
	}()
	select {
	case <-siblingStarted:
	case <-ctx.Done():
		t.Fatal("sibling did not start")
	}

	var out any
	for _, endpoint := range []string{osvQueryURL, depsDevURL, depsDevURL + "later", osvQueryURL} {
		if err := client.read(ctx, http.MethodGet, endpoint, nil, &out); !errors.Is(err, evidence.ErrRequest) {
			t.Errorf("request to %s returned %v", endpoint, err)
		}
	}
	if err := client.read(ctx, http.MethodGet, pubPackagesURL, nil, &out); err != nil {
		t.Errorf("other provider request failed: %v", err)
	}
	close(completeSibling)
	if err := <-sibling; err != nil {
		t.Errorf("admitted sibling was interrupted: %v", err)
	}
	if len(calls) != 4 {
		t.Fatalf("expected one request per provider plus admitted sibling, got %d", len(calls))
	}
	warnings := client.Warnings()
	if len(warnings) != 2 || !strings.HasPrefix(warnings[0], "deps.dev ") || !strings.HasPrefix(warnings[1], "OSV ") {
		t.Errorf("expected rate limit warnings in fixed provider order, got %v", warnings)
	}
	if warnings := NewClient(nil).Warnings(); len(warnings) != 0 {
		t.Errorf("unexpected standalone warnings: %v", warnings)
	}
}
