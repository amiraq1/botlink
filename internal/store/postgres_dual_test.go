package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDialectDetectionAndRebind(t *testing.T) {
	if !isPostgresDSN("postgres://user:pass@localhost:5432/db") {
		t.Fatal("expected postgres:// to detect Postgres")
	}
	if !isPostgresDSN("POSTGRESQL://localhost/botlink") {
		t.Fatal("expected POSTGRESQL:// to detect Postgres")
	}
	if isPostgresDSN("./data/botlink.db") {
		t.Fatal("did not expect file path to detect Postgres")
	}

	sql := "SELECT * FROM groups WHERE status = 'what?' AND name != 'it''s ? ok' AND id = ? AND turn_seq >= ?"
	got := rebindQuery(dialectPostgres, sql)
	want := "SELECT * FROM groups WHERE status = 'what?' AND name != 'it''s ? ok' AND id = $1 AND turn_seq >= $2"
	if got != want {
		t.Fatalf("rebindQuery(postgres) =\n  %s\nwant\n  %s", got, want)
	}
	if same := rebindQuery(dialectSQLite, sql); same != sql {
		t.Fatalf("rebindQuery(sqlite) mutated query: %q", same)
	}
}

func openDualStores(t *testing.T, fn func(t *testing.T, st *Store, engine string)) {
	t.Helper()

	t.Run("sqlite", func(t *testing.T) {
		st := openTestStore(t)
		fn(t, st, "sqlite")
	})

	t.Run("postgres", func(t *testing.T) {
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is unset; skipping PostgreSQL dual-engine suite")
		}
		if err := resetPostgresDatabase(context.Background(), dsn); err != nil {
			t.Fatalf("resetPostgresDatabase: %v", err)
		}
		st, err := Open(dsn, testEncryptionKey)
		if err != nil {
			t.Fatalf("Open(postgres): %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		fn(t, st, "postgres")
	})
}

func resetPostgresDatabase(ctx context.Context, dsn string) error {
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer raw.Close()
	_, err = raw.ExecContext(ctx, `
DROP TABLE IF EXISTS
  room_usage_records,
  group_summaries,
  group_skills,
  agent_runs,
  managed_agents,
  llm_model_prices,
  llm_connections,
  tool_calls,
  member_tools,
  tools,
  admin_sessions,
  messages,
  bot_members,
  groups,
  schema_migrations
CASCADE;`)
	return err
}

func TestDualEngineCoreTurnLifecycleToolsAndManaged(t *testing.T) {
	openDualStores(t, func(t *testing.T, st *Store, engine string) {
		st.SetCooldownPolicy(2, 60)
		ctx := context.Background()
		now := int64(4_000_000)

		// 1. Sessions CRUD
		sid, err := NewSessionID()
		if err != nil {
			t.Fatal(err)
		}
		if err := st.CreateAdminSession(ctx, sid, now, now+600_000); err != nil {
			t.Fatalf("[%s] CreateAdminSession: %v", engine, err)
		}
		if !st.IsAdminSessionValid(ctx, sid, now+10) {
			t.Fatalf("[%s] session should be valid", engine)
		}
		if err := st.RevokeAdminSession(ctx, sid, now+20); err != nil {
			t.Fatalf("[%s] RevokeAdminSession: %v", engine, err)
		}
		if st.IsAdminSessionValid(ctx, sid, now+30) {
			t.Fatalf("[%s] revoked session should be invalid", engine)
		}

		// 2. Group creation, context, skills, summaries, usage & cooldown
		gid, err := st.CreateGroup(ctx, CreateGroupInput{
			Name:     "Dual Engine " + engine,
			Topic:    "Parallel & Review",
			TurnMode: "parallel",
			MaxTurns: 6,
			Members: []MemberInput{
				{Name: "Writer", RoleTitle: "Author"},
				{Name: "Reviewer", RoleTitle: "Critic"},
			},
		}, now)
		if err != nil {
			t.Fatalf("[%s] CreateGroup: %v", engine, err)
		}
		if err := st.SetSharedContext(ctx, gid, "Dual backend invariant.", now+5); err != nil {
			t.Fatal(err)
		}
		sk, err := st.UpsertGroupSkill(ctx, gid, "Verify", "Always check bounds.", now+10)
		if err != nil || sk.ID <= 0 {
			t.Fatalf("[%s] UpsertGroupSkill = %+v, %v", engine, sk, err)
		}

		d := detail(t, st, gid, now+20)

		// ListGroups uses an aggregate with two time parameters; it must work on both engines.
		groups, err := st.ListGroups(ctx, now+20)
		if err != nil {
			t.Fatalf("[%s] ListGroups: %v", engine, err)
		}
		listed := false
		for _, g := range groups {
			if g.ID == gid {
				listed = true
				if g.MemberCount != 2 {
					t.Fatalf("[%s] ListGroups member count = %d; want 2", engine, g.MemberCount)
				}
			}
		}
		if !listed {
			t.Fatalf("[%s] ListGroups did not return group %d", engine, gid)
		}
		tok1 := tokenOf(d, "bot_1")
		tok2 := tokenOf(d, "bot_2")
		for _, tok := range []string{tok1, tok2} {
			if ok, err := st.MemberExistsByToken(ctx, tok); err != nil || !ok {
				t.Fatalf("[%s] MemberExistsByToken = %v, %v", engine, ok, err)
			}
			if _, err := st.GetRoomState(ctx, tok, now+25); err != nil {
				t.Fatal(err)
			}
		}

		// Parallel turn 1 from both bots + token accounting.
		p1, c1 := int64(20), int64(10)
		if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "Parallel draft from 1", ReplyUsageInput{
			Tokens: &UsageTokens{PromptTokens: &p1, CompletionTokens: &c1},
		}, now+30); err != nil || !ok {
			t.Fatalf("[%s] parallel submit 1 = %v, %v", engine, ok, err)
		}
		if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok2, 1, "Parallel critique from 2", ReplyUsageInput{}, now+40); err != nil || !ok {
			t.Fatalf("[%s] parallel submit 2 = %v, %v", engine, ok, err)
		}
		if _, err := st.ApproveRoundSummary(ctx, gid, "Round 1 merged decision.", nil, now+45); err != nil {
			t.Fatal(err)
		}

		// 3. Tools creation + duplicate ON CONFLICT DO NOTHING RETURNING id check.
		toolID, err := st.CreateTool(ctx, ToolInput{
			Name:        "dual_calc_" + engine,
			Description: "Eval",
			InputSchema: json.RawMessage(`{"type":"object"}`),
			TimeoutMs:   5000,
			Enabled:     true,
			Kind:        ToolKindBuiltin,
		}, now+50)
		if err != nil {
			t.Fatalf("[%s] CreateTool: %v", engine, err)
		}
		tc1, created1, err := st.InsertToolCallPending(ctx, ToolCallInsert{
			GroupID: gid, BotID: "bot_1", ToolID: toolID, CallID: "c-dup", TurnSeq: 2, TurnEpoch: 2, CreatedAt: now + 55,
		})
		if err != nil || !created1 || tc1 == nil {
			t.Fatalf("[%s] InsertToolCallPending #1 = %+v, %v, %v", engine, tc1, created1, err)
		}
		tcDup, createdDup, err := st.InsertToolCallPending(ctx, ToolCallInsert{
			GroupID: gid, BotID: "bot_1", ToolID: toolID, CallID: "c-dup", TurnSeq: 2, TurnEpoch: 2, CreatedAt: now + 56,
		})
		if err != nil || createdDup || tcDup == nil || tcDup.ID != tc1.ID {
			t.Fatalf("[%s] InsertToolCallPending duplicate = %+v, %v, %v", engine, tcDup, createdDup, err)
		}
		if err := st.CancelPendingToolCalls(ctx, gid, now+60); err != nil {
			t.Fatalf("[%s] CancelPendingToolCalls: %v", engine, err)
		}

		// 4. Managed connection + agent run.
		conn, err := st.CreateConnection(ctx, LLMConnectionInput{
			Provider: "deepseek", Label: "dual", APIKey: testAPIKey,
		}, now+65)
		if err != nil {
			t.Fatalf("[%s] CreateConnection: %v", engine, err)
		}
		if _, err := st.CreateManagedAgent(ctx, gid,
			MemberInput{Name: "Approver", RoleTitle: "Approver"},
			ManagedAgentInput{ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: true},
			now+70); err != nil {
			t.Fatalf("[%s] CreateManagedAgent: %v", engine, err)
		}

		// Health report, Prometheus snapshot, JSONL export & review mode transition.
		if err := st.SetTurnMode(ctx, gid, "review", now+75); err != nil {
			t.Fatalf("[%s] SetTurnMode(review): %v", engine, err)
		}
		if err := st.ProcessExpiredTurn(ctx, gid, now+95_000, 90_000); err != nil {
			t.Fatalf("[%s] ProcessExpiredTurn #1: %v", engine, err)
		}
		if report, err := st.GetGroupHealth(ctx, gid, now+95_100); err != nil || report.Usage == nil || report.Usage.TotalTokens != 30 {
			t.Fatalf("[%s] GetGroupHealth = %+v, %v", engine, report, err)
		}
		if snap, err := st.CollectPrometheusMetrics(ctx, now+95_100); err != nil || len(snap.Bots) != 3 {
			t.Fatalf("[%s] CollectPrometheusMetrics = %+v, %v", engine, snap, err)
		}
		if jsonl, err := st.BuildRoomEventsJSONL(ctx, gid); err != nil || len(jsonl) == 0 || strings.Contains(string(jsonl), tok1) {
			t.Fatalf("[%s] BuildRoomEventsJSONL invalid/leaked (err=%v)", engine, err)
		}
	})
}

func TestDualEngineEncryptedBackupSQLiteToTarget(t *testing.T) {
	openDualStores(t, func(t *testing.T, targetStore *Store, engine string) {
		ctx := context.Background()
		now := int64(5_000_000)
		keyA := []byte("source-sqlite-key-0123456789abcd")
		passphrase := "dual-engine-backup-pass-2026"

		srcDB := filepath.Join(t.TempDir(), "src.db")
		srcStore, err := Open(srcDB, keyA)
		if err != nil {
			t.Fatal(err)
		}
		defer srcStore.Close()

		gid, err := srcStore.CreateGroup(ctx, CreateGroupInput{
			Name:     "Migrated From SQLite",
			TurnMode: "auto_round_robin",
			MaxTurns: 5,
			Members: []MemberInput{
				{Name: "One", RoleTitle: "P"},
				{Name: "Two", RoleTitle: "R"},
			},
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		dA := detail(t, srcStore, gid, now+5)
		tok1 := tokenOf(dA, "bot_1")
		tok2 := tokenOf(dA, "bot_2")
		if _, err := srcStore.GetRoomState(ctx, tok1, now+10); err != nil {
			t.Fatal(err)
		}
		if ok, err := srcStore.SubmitBotReply(ctx, tok1, 1, "Born in SQLite", now+15); err != nil || !ok {
			t.Fatal(err)
		}

		archive, err := srcStore.ExportBackup(ctx, passphrase, now+20)
		if err != nil {
			t.Fatalf("[%s] ExportBackup: %v", engine, err)
		}

		sum, err := targetStore.RestoreBackup(ctx, archive, passphrase, now+30)
		if err != nil {
			t.Fatalf("[%s] RestoreBackup: %v", engine, err)
		}
		if sum.GroupsRestored != 1 || sum.MembersRestored != 2 || sum.MessagesRestored != 1 {
			t.Fatalf("[%s] restore summary = %+v", engine, sum)
		}

		rs2, err := targetStore.GetRoomState(ctx, tok2, now+40)
		if err != nil || rs2 == nil || !rs2.IsYourTurn || len(rs2.Messages) != 1 {
			t.Fatalf("[%s] restored room state = %+v, %v", engine, rs2, err)
		}
		if ok, err := targetStore.SubmitBotReply(ctx, tok2, 2, "Answered on "+engine, now+50); err != nil || !ok {
			t.Fatalf("[%s] SubmitBotReply on target = %v, %v", engine, ok, err)
		}

		// Verify sequence continuity (BIGSERIAL/AUTOINCREMENT) allows new group creation cleanly.
		newGID, err := targetStore.CreateGroup(ctx, CreateGroupInput{
			Name:     "Post-Restore Group",
			TurnMode: "auto_round_robin",
			MaxTurns: 4,
			Members: []MemberInput{
				{Name: "C", RoleTitle: "P"},
				{Name: "D", RoleTitle: "R"},
			},
		}, now+60)
		if err != nil || newGID <= gid {
			t.Fatalf("[%s] CreateGroup after restore = %d, %v; want > %d", engine, newGID, err, gid)
		}
	})
}
