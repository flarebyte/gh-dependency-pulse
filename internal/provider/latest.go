package provider

import (
	"context"
	"sync"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

type latestVersions struct {
	mu      sync.Mutex
	entries map[evidence.Identity]*latestVersion
}

type latestVersion struct {
	done    chan struct{}
	version string
	err     error
}

// LatestVersion shares one best-effort default lookup per canonical identity.
// The first caller supplies the lookup and its deadline. Other callers can stop
// waiting under their own deadlines without affecting the shared attempt.
func (c *Client) LatestVersion(ctx context.Context, identity evidence.Identity, lookup func(context.Context, evidence.Identity) (string, error)) (string, error) {
	if ctx.Err() != nil {
		return "", evidence.ErrRequest
	}
	cache := c.latest
	if cache == nil {
		return lookup(ctx, identity)
	}
	cache.mu.Lock()
	if cache.entries == nil {
		cache.entries = make(map[evidence.Identity]*latestVersion)
	}
	entry, exists := cache.entries[identity]
	if !exists {
		entry = &latestVersion{done: make(chan struct{})}
		cache.entries[identity] = entry
	}
	cache.mu.Unlock()
	if !exists {
		version, err := lookup(ctx, identity)
		if ctx.Err() != nil {
			version, err = "", evidence.ErrRequest
		}
		entry.version, entry.err = version, err
		close(entry.done)
	}
	select {
	case <-entry.done:
		if ctx.Err() == nil {
			return entry.version, entry.err
		}
	case <-ctx.Done():
	}
	return "", evidence.ErrRequest
}
