package server

import (
	"testing"
	"time"
)

// TestRateLimiterEvictsLeastConsumedAtCap verifies that when maxKeys is reached,
// the bucket with the lowest consumption is evicted rather than an arbitrary
// (possibly limit-reaching) bucket. Regression guard for MED-01.
func TestRateLimiterEvictsLeastConsumedAtCap(t *testing.T) {
	lim := newWindowLimiter(2, 10*time.Second, 2)
	t0 := time.Unix(4000, 0)

	// "heavy" reaches its limit (count=2).
	for i := 0; i < 2; i++ {
		if ok, _ := lim.Allow("heavy", t0); !ok {
			t.Fatalf("heavy attempt %d denied unexpectedly", i+1)
		}
	}
	if ok, _ := lim.Allow("heavy", t0); ok {
		t.Fatal("heavy should be at limit")
	}

	// "light" consumes 1.
	if ok, _ := lim.Allow("light", t0); !ok {
		t.Fatal("light denied unexpectedly")
	}

	// Now at cap (2 keys). Insert "new"; least-consumed "light" must be evicted.
	if ok, _ := lim.Allow("new", t0); !ok {
		t.Fatal("new key denied unexpectedly at cap")
	}

	// "heavy" (limit reached) must still be denied (not evicted/reset).
	if ok, _ := lim.Allow("heavy", t0); ok {
		t.Fatal("heavy bucket was evicted/reset at cap (limit bypass)")
	}
	// "light" was evicted, so it starts a fresh window and is allowed.
	if ok, _ := lim.Allow("light", t0); !ok {
		t.Fatal("evicted light bucket did not reset")
	}
}
