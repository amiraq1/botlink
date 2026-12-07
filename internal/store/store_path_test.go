package store

import (
	"context"
	"path/filepath"
	"testing"
)

// DB_PATH is an operator-supplied filesystem path. Directory or file names with
// spaces, '#' and '%' are common on Windows and macOS; the read-only pool builds
// its own SQLite URI, so those characters must be escaped instead of being
// parsed as URI syntax (a '?' or '#' would otherwise truncate the path).
func TestOpenWithSpecialCharactersInPath(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	for _, name := range []string{
		"dir with space/botlink.db",
		"data#1/botlink.db",
		"100%/botlink.db",
		"data#and%percent/botlink.db",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			st, err := Open(path, key)
			if err != nil {
				t.Fatalf("Open(%q): %v", path, err)
			}
			defer func() { _ = st.Close() }()

			// The read pool must work, not just the writer.
			var n int
			if err := st.readExec().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM groups").Scan(&n); err != nil {
				t.Fatalf("read pool query: %v", err)
			}
		})
	}
}
