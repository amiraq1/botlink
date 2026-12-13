package store

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// TestEnqueueTurnWhileClosing reproduces the race `go test -race` reported from
// a managed reply that was still in flight when the store closed: enqueueTurn
// sent on turnsCh while Close closed it.
func TestEnqueueTurnWhileClosing(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "close.db"), testEncryptionKey)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const senders = 8
	const perSender = 200

	var wg sync.WaitGroup
	var sent atomic.Int64
	start := make(chan struct{})
	for i := 0; i < senders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < perSender; j++ {
				st.enqueueTurn(Turn{})
				sent.Add(1)
			}
		}()
	}
	close(start)

	// Close while the senders are still enqueueing.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wg.Wait()

	if sent.Load() == 0 {
		t.Fatal("senders made no progress")
	}
}
