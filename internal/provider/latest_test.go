package provider

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

func TestBatchLatestSharesAttemptAndIndependentWaitDeadline(t *testing.T) {
	client := NewBatchClient(nil)
	identity := evidence.Identity{Ecosystem: "npm", OSVEcosystem: "npm", Name: "example"}
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	lookup := func(ctx context.Context, _ evidence.Identity) (string, error) {
		if calls.Add(1) != 1 {
			return "", errors.New("duplicate lookup")
		}
		close(entered)
		select {
		case <-release:
			return "2.0.0", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner := make(chan error, 1)
	go func() {
		version, err := client.LatestVersion(ctx, identity, lookup)
		if err == nil && version != "2.0.0" {
			err = errors.New("unexpected default version")
		}
		owner <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("latest request did not start")
	}

	short, cancelShort := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelShort()
	if version, err := client.LatestVersion(short, identity, lookup); version != "" || !errors.Is(err, evidence.ErrRequest) {
		t.Errorf("timed out waiter returned %q, %v", version, err)
	}
	close(release)
	if err := <-owner; err != nil {
		t.Fatal(err)
	}
	if version, err := client.LatestVersion(ctx, identity, lookup); version != "2.0.0" || err != nil || calls.Load() != 1 {
		t.Errorf("cached latest returned %q, %v after %d calls", version, err, calls.Load())
	}
}

func TestBatchLatestDoesNotRetryFailedOwner(t *testing.T) {
	client := NewBatchClient(nil)
	identity := evidence.Identity{Ecosystem: "npm", Name: "example"}
	owner, cancel := context.WithCancel(t.Context())
	_, err := client.LatestVersion(owner, identity, func(ctx context.Context, _ evidence.Identity) (string, error) {
		cancel()
		return "", evidence.ErrRequest
	})
	if !errors.Is(err, evidence.ErrRequest) {
		t.Fatalf("cancelled lookup returned %v", err)
	}
	lookup := func(context.Context, evidence.Identity) (string, error) {
		t.Error("unexpected retry of failed lookup")
		return "", nil
	}
	if _, err := client.LatestVersion(t.Context(), identity, lookup); !errors.Is(err, evidence.ErrRequest) {
		t.Errorf("cached failure returned %v", err)
	}
	if _, err := client.LatestVersion(owner, evidence.Identity{}, lookup); !errors.Is(err, evidence.ErrRequest) {
		t.Errorf("cancelled caller returned %v", err)
	}
	if got, err := client.LatestVersion(t.Context(), evidence.Identity{Ecosystem: "pypi", Name: identity.Name},
		func(context.Context, evidence.Identity) (string, error) { return "4.0.0", nil }); got != "4.0.0" || err != nil {
		t.Errorf("independent identity returned %q, %v", got, err)
	}
}
