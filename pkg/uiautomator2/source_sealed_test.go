package uiautomator2

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const sealedError = `{"value":{"error":"unknown error","message":"java.lang.IllegalStateException: Cannot set AccessibilityNodeInfo's field 'mSealed' to 'true'"}}`

// sealedServer fails the first `failures` page-source reads with the mSealed
// error, then answers a hierarchy.
func sealedServer(t *testing.T, failures int32) (*Client, *atomic.Int32, func()) {
	t.Helper()
	var calls atomic.Int32
	client, server := newTestClientWithSession(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= failures {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(sealedError))
			return
		}
		_, _ = w.Write([]byte(`{"value":"<hierarchy><node/></hierarchy>"}`))
	})
	prev := sourceSealedRetry
	sourceSealedRetry = 10 * time.Millisecond
	return client, &calls, func() { sourceSealedRetry = prev; server.Close() }
}

func TestSourceRetriesOnceOnSealedNode(t *testing.T) {
	client, calls, done := sealedServer(t, 1)
	defer done()
	source, err := client.Source()
	if err != nil || !strings.Contains(source, "<hierarchy>") {
		t.Fatalf("Source = %q, %v", source, err)
	}
	if calls.Load() != 2 {
		t.Errorf("source read %d times, want 2", calls.Load())
	}
}

func TestSourceRetriesWhileTheTreeKeepsChanging(t *testing.T) {
	client, calls, done := sealedServer(t, sourceSealedRetries)
	defer done()
	source, err := client.Source()
	if err != nil || !strings.Contains(source, "<hierarchy>") {
		t.Fatalf("Source = %q, %v", source, err)
	}
	if calls.Load() != sourceSealedRetries+1 {
		t.Errorf("source read %d times, want %d", calls.Load(), sourceSealedRetries+1)
	}
}

func TestSourceSealedPastTheRetriesFails(t *testing.T) {
	client, calls, done := sealedServer(t, sourceSealedRetries+1)
	defer done()
	if _, err := client.Source(); err == nil || !strings.Contains(err.Error(), "mSealed") {
		t.Fatalf("Source error = %v, want the mSealed error", err)
	}
	if calls.Load() != sourceSealedRetries+1 {
		t.Errorf("source read %d times, want %d", calls.Load(), sourceSealedRetries+1)
	}
}

func TestSourceOtherErrorIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	client, server := newTestClientWithSession(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"value":{"error":"unknown error","message":"boom"}}`))
	})
	defer server.Close()
	if _, err := client.Source(); err == nil {
		t.Fatal("Source succeeded")
	}
	if calls.Load() != 1 {
		t.Errorf("source read %d times, want 1", calls.Load())
	}
}

func TestSourceStopsRetryingPastItsBudget(t *testing.T) {
	var calls atomic.Int32
	client, server := newTestClientWithSession(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// Each failing read is slow, as UiAutomator2's is while the screen animates.
		time.Sleep(40 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(sealedError))
	})
	prevRetry, prevBudget := sourceSealedRetry, sourceSealedBudget
	sourceSealedRetry, sourceSealedBudget = 10*time.Millisecond, 100*time.Millisecond
	defer func() { sourceSealedRetry, sourceSealedBudget = prevRetry, prevBudget; server.Close() }()
	started := time.Now()
	if _, err := client.Source(); err == nil || !strings.Contains(err.Error(), "mSealed") {
		t.Fatalf("Source error = %v, want the mSealed error", err)
	}
	if n := calls.Load(); n < 2 || n >= sourceSealedRetries+1 {
		t.Errorf("source read %d times, want more than once and fewer than %d", n, sourceSealedRetries+1)
	}
	if elapsed := time.Since(started); elapsed > 300*time.Millisecond {
		t.Errorf("Source took %s, past its budget", elapsed)
	}
}
