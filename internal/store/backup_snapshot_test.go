package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestExportBackupIsConsistentSnapshotUnderConcurrentWrites exports while another
// goroutine keeps creating groups (each with exactly two members) and then
// restores every archive. A consistent snapshot always restores without a
// foreign-key error and contains exactly two members per group.
func TestExportBackupIsConsistentSnapshotUnderConcurrentWrites(t *testing.T) {
	openDualStores(t, func(t *testing.T, st *Store, engine string) {
		ctx := context.Background()
		const pass = "correct horse battery"
		const exports = 25
		const maxGroups = 400

		createOne := func() error {
			_, err := st.CreateGroup(ctx, CreateGroupInput{
				Name: "w", Description: "d", Topic: "t", TurnMode: "auto_round_robin", MaxTurns: 20,
				Members: []MemberInput{{Name: "A", RoleTitle: "x"}, {Name: "B", RoleTitle: "y"}},
			}, 1_000)
			return err
		}
		if err := createOne(); err != nil {
			t.Fatalf("[%s] seed group: %v", engine, err)
		}

		var stop atomic.Bool
		var created atomic.Int64
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() && created.Load() < maxGroups {
				if err := createOne(); err != nil {
					t.Errorf("[%s] concurrent CreateGroup: %v", engine, err)
					return
				}
				created.Add(1)
				time.Sleep(200 * time.Microsecond)
			}
		}()

		blobs := make([][]byte, 0, exports)
		for i := 0; i < exports; i++ {
			blob, err := st.ExportBackup(ctx, pass, 2_000)
			if err != nil {
				stop.Store(true)
				wg.Wait()
				t.Fatalf("[%s] ExportBackup #%d: %v", engine, i, err)
			}
			blobs = append(blobs, blob)
		}
		stop.Store(true)
		wg.Wait()

		failures := 0
		for i, blob := range blobs {
			target := st
			if engine == "sqlite" {
				target = openTestStore(t)
			}
			sum, err := target.RestoreBackup(ctx, blob, pass, 0)
			if err != nil {
				failures++
				t.Errorf("[%s] restore #%d failed: %v", engine, i, err)
				continue
			}
			if sum.MembersRestored != 2*sum.GroupsRestored {
				failures++
				t.Errorf("[%s] restore #%d inconsistent snapshot: %d groups, %d members", engine, i, sum.GroupsRestored, sum.MembersRestored)
			}
		}
		if failures != 0 {
			t.Fatalf("[%s] %d of %d archives were not consistent", engine, failures, exports)
		}
		t.Logf("[%s] %d/%d exports taken during writes restored cleanly (%d groups created concurrently)", engine, exports, exports, created.Load())
	})
}
