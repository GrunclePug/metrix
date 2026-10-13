package provider

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
)

// A failed creation must release its pool and stay cached until the backoff expires.
func TestRegistryFailedInitIsCachedAndReleased(t *testing.T) {
	const dsn = "u:p@tcp(127.0.0.1:1)/x?timeout=200ms"
	reg := NewRegistry()
	defer reg.Close()

	before := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := reg.Get(context.Background(), 1, "mysql", dsn, nil); err == nil {
				t.Error("expected connection error")
			}
		})
	}
	wg.Wait()

	first := reg.cache[1]
	if _, err := reg.Get(context.Background(), 1, "mysql", dsn, nil); err == nil {
		t.Fatal("expected cached connection error")
	}
	if reg.cache[1] != first {
		t.Error("failed init was retried before its backoff expired")
	}

	time.Sleep(100 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Errorf("goroutines grew from %d to %d after failed provider init", before, after)
	}
}

func TestRegistryGetHonorsCallerContext(t *testing.T) {
	reg := NewRegistry()
	defer reg.Close()

	// Occupy the entry with an in-flight init that never finishes.
	reg.cache[1] = &cachedEntry{pType: "json_api", dsn: "x", ready: make(chan struct{})}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := reg.Get(ctx, 1, "json_api", "x", nil); err != context.DeadlineExceeded {
		t.Fatalf("expected deadline exceeded while waiting on init, got %v", err)
	}
	close(reg.cache[1].ready)
}
