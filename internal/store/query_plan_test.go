package store

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// planSQL mirrors the hot queries in engine.go and store.go. The strings are
// copies on purpose: EXPLAIN QUERY PLAN has to run against the same text the
// store sends, and the assertions below fail loudly if an index stops being
// used at production-sized data.
const (
	planListGroups = `SELECT g.id, g.name, g.description, g.topic, g.status, g.turn_mode,
	        g.turn_seq, g.max_turns, g.created_at, g.updated_at,
	        COUNT(m.bot_id) AS member_count,
	        COALESCE(SUM(CASE WHEN m.is_mock = 1 OR ? - m.last_seen_at <= ? THEN 1 ELSE 0 END), 0) AS online_count,
	        (SELECT COUNT(*) FROM messages msg WHERE msg.group_id = g.id) AS message_count
	 FROM groups g
	 LEFT JOIN bot_members m ON m.group_id = g.id
	 GROUP BY g.id
	 ORDER BY g.updated_at DESC, g.id DESC`

	planDetailBefore = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, created_at
		 FROM messages WHERE group_id = ? AND id < ? ORDER BY id DESC LIMIT ?`

	planDetailAfter = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, created_at
		 FROM messages WHERE group_id = ? AND id > ? ORDER BY id ASC LIMIT ?`

	planRoomRecent = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, created_at
		 FROM (SELECT * FROM messages WHERE group_id = ? ORDER BY id DESC LIMIT ?) AS recent
		 ORDER BY id ASC`

	planMessageCount = `SELECT COUNT(*) FROM messages WHERE group_id = ?`
)

func openPlanStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "plan.db"), benchEncryptionKey)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// seedPlanData inserts groups, members and messages in one transaction so the
// fixture stays fast while matching the shape of a long-running deployment.
func seedPlanData(t *testing.T, st *Store, now int64, groups, members, messages int) {
	t.Helper()
	ctx := context.Background()
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	insertGroup, err := tx.PrepareContext(ctx,
		`INSERT INTO groups (name, description, topic, status, turn_mode, turn_seq, max_turns, mock_delay_sec, shared_context, turn_queue, current_turn_bot_id, turn_started_at, created_at, updated_at)
		 VALUES (?, 'd', 't', 'waiting_for_leader', 'auto_round_robin', 0, 20, 2, '', '', '', 0, ?, ?)`)
	if err != nil {
		t.Fatalf("prepare group: %v", err)
	}
	insertMember, err := tx.PrepareContext(ctx,
		`INSERT INTO bot_members (group_id, bot_id, name, role_title, is_mock, accent_color, token_hash, token_enc, last_seen_at)
		 VALUES (?, ?, ?, 'role', 0, '#123456', ?, ?, ?)`)
	if err != nil {
		t.Fatalf("prepare member: %v", err)
	}
	insertMessage, err := tx.PrepareContext(ctx,
		`INSERT INTO messages (group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, created_at)
		 VALUES (?, ?, ?, 'Bot', '#123456', 'bot', ?, ?)`)
	if err != nil {
		t.Fatalf("prepare message: %v", err)
	}
	for g := 0; g < groups; g++ {
		res, err := insertGroup.ExecContext(ctx, "Group"+strconv.Itoa(g), now, now)
		if err != nil {
			t.Fatalf("insert group: %v", err)
		}
		groupID, _ := res.LastInsertId()
		botID := "bot_" + strconv.FormatInt(groupID, 10) + "_" + strconv.Itoa(g%members)
		for m := 0; m < members; m++ {
			memberBot := "bot_" + strconv.FormatInt(groupID, 10) + "_" + strconv.Itoa(m)
			token := "tok_" + strconv.FormatInt(groupID, 10) + "_" + strconv.Itoa(m)
			if _, err := insertMember.ExecContext(ctx, groupID, memberBot,
				"Bot"+strconv.Itoa(m), HashToken(token), []byte("enc"), now); err != nil {
				t.Fatalf("insert member: %v", err)
			}
		}
		for i := 0; i < messages; i++ {
			if _, err := insertMessage.ExecContext(ctx, groupID, int64(i+1),
				botID, "message "+strconv.Itoa(i), now+int64(i)); err != nil {
				t.Fatalf("insert message: %v", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func explainPlan(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		b.WriteString(detail)
		b.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("plan rows: %v", err)
	}
	return b.String()
}

// TestQueryPlansUseIndexesAtScale pins the access paths of the three hot reads
// with 50 groups × 5 members × 500 messages (25,000 messages). A missing index
// would show up as a full SCAN of messages here long before it is visible in
// production latency.
func TestQueryPlansUseIndexesAtScale(t *testing.T) {
	st := openPlanStore(t)
	now := time.Now().UnixMilli()
	seedPlanData(t, st, now, 50, 5, 500)

	cases := []struct {
		name  string
		query string
		args  []any
		want  []string
	}{
		{
			// `SCAN g` is the 50-row groups table (cheaper than an index walk),
			// and GROUP BY g.id makes the ORDER BY use a temp B-tree; both were
			// measured, not assumed. What matters is that the per-group message
			// count stays a covering index lookup.
			name:  "list groups",
			query: planListGroups,
			args:  []any{now, OnlineWindowMs},
			want:  []string{"USING COVERING INDEX idx_messages_group", "SEARCH m USING INDEX"},
		},
		{
			name:  "detail page (before cursor)",
			query: planDetailBefore,
			args:  []any{int64(1), int64(100000), int64(100)},
			want:  []string{"USING INDEX idx_messages_group"},
		},
		{
			name:  "detail page (after cursor)",
			query: planDetailAfter,
			args:  []any{int64(1), int64(0), int64(200)},
			want:  []string{"USING INDEX idx_messages_group"},
		},
		{
			name:  "room recent messages",
			query: planRoomRecent,
			args:  []any{int64(1), int64(100)},
			want:  []string{"USING INDEX idx_messages_group"},
		},
		{
			name:  "message count",
			query: planMessageCount,
			args:  []any{int64(1)},
			want:  []string{"USING COVERING INDEX idx_messages_group"},
		},
	}

	for _, tc := range cases {
		plan := explainPlan(t, st, tc.query, tc.args...)
		t.Logf("%s plan:\n%s", tc.name, plan)
		if strings.Contains(plan, "SCAN messages") {
			t.Errorf("%s scans messages:\n%s", tc.name, plan)
		}
		for _, want := range tc.want {
			if !strings.Contains(plan, want) {
				t.Errorf("%s plan does not use %s:\n%s", tc.name, want, plan)
			}
		}
	}
}
