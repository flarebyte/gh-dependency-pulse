package provider

import (
	"context"
	"net/http"
	"sync"
)

const maxBatchRequests = 5

// NewBatchClient shares limits, rate-limit warnings, and latest lookups across
// one checked listing. Standalone checks use NewClient.
func NewBatchClient(transport http.RoundTripper) *Client {
	client := NewClient(transport)
	client.gate = &requestGate{
		slots:   make(chan struct{}, maxBatchRequests),
		limited: make(map[string]bool),
	}
	client.latest = &latestVersions{}
	return client
}

type requestGate struct {
	slots   chan struct{}
	mu      sync.Mutex
	limited map[string]bool
}

func (g *requestGate) admit(ctx context.Context, host string) bool {
	if g.isLimited(host) {
		return false
	}
	select {
	case g.slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	// Waiting requests must recheck the circuit in case an admitted request
	// observed a 429 while they waited for a slot.
	if ctx.Err() != nil || g.isLimited(host) {
		g.release()
		return false
	}
	return true
}

func (g *requestGate) release() {
	<-g.slots
}

func (g *requestGate) isLimited(host string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limited[host]
}

func (g *requestGate) rateLimited(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limited[host] = true
}

// Warnings returns one deterministic diagnostic per rate-limited provider.
func (c *Client) Warnings() []string {
	if c.gate == nil {
		return nil
	}
	c.gate.mu.Lock()
	defer c.gate.mu.Unlock()
	var warnings []string
	for _, provider := range []struct{ host, name string }{
		{"api.deps.dev", "deps.dev"},
		{"api.github.com", "GitHub"},
		{"api.osv.dev", "OSV"},
		{"pub.dev", "pub.dev"},
	} {
		if c.gate.limited[provider.host] {
			warnings = append(warnings, provider.name+" rate limit reached. Further requests to this provider are disabled for this listing.")
		}
	}
	return warnings
}
