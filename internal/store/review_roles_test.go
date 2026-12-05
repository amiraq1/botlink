package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemberRolePromptMigrationAndLiveUpdate(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy_v10.db")

	// Simulate an existing v10 database before role_prompt existed.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL);
INSERT INTO schema_migrations (version, name, applied_at) VALUES
  (1, '001_initial_tables', 1000),
  (2, '002_harden_tokens_and_turn_uniqueness', 1000),
  (3, '003_drop_agent_token_column', 1000),
  (4, '004_tools', 1000),
  (5, '005_managed_agents', 1000),
  (6, '006_managed_agents_budget_and_runs', 1000),
  (7, '007_agent_runs_epoch', 1000),
  (8, '008_tool_calls_turn_epoch', 1000),
  (9, '009_tool_calls_execution_started', 1000),
  (10, '010_revoke_managed_agent_tokens', 1000);
CREATE TABLE groups (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
  topic TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'running', turn_mode TEXT NOT NULL DEFAULT 'auto_round_robin',
  max_turns INTEGER NOT NULL DEFAULT 20, turn_seq INTEGER NOT NULL DEFAULT 1, turn_epoch INTEGER NOT NULL DEFAULT 1,
  current_turn_bot_id TEXT, turn_queue TEXT NOT NULL DEFAULT '[]', mock_delay_sec INTEGER NOT NULL DEFAULT 12,
  turn_started_at INTEGER NOT NULL DEFAULT 0, skip_streak INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE bot_members (
  group_id INTEGER NOT NULL REFERENCES groups(id), bot_id TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
  role_title TEXT NOT NULL DEFAULT '', accent_color TEXT NOT NULL DEFAULT '', is_mock INTEGER NOT NULL DEFAULT 0,
  token_hash TEXT NOT NULL DEFAULT '', token_enc TEXT NOT NULL DEFAULT '', last_seen_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (group_id, bot_id)
);
CREATE TABLE messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT, group_id INTEGER NOT NULL REFERENCES groups(id), turn_seq INTEGER,
  sender_bot_id TEXT NOT NULL DEFAULT '', sender_name TEXT NOT NULL DEFAULT '', sender_color TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'bot', content TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE admin_sessions (
  id TEXT PRIMARY KEY, created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
  last_active_at INTEGER NOT NULL DEFAULT 0, revoked_at INTEGER
);
CREATE TABLE tools (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, description TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'builtin', input_schema TEXT NOT NULL DEFAULT '{}', webhook_url TEXT NOT NULL DEFAULT '',
  webhook_headers_enc TEXT NOT NULL DEFAULT '', webhook_secret_enc TEXT NOT NULL DEFAULT '',
  timeout_ms INTEGER NOT NULL DEFAULT 5000, enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE member_tools (
  group_id INTEGER NOT NULL, bot_id TEXT NOT NULL, tool_id INTEGER NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
  max_calls_per_turn INTEGER NOT NULL DEFAULT 3, PRIMARY KEY (group_id, bot_id, tool_id)
);
CREATE TABLE tool_calls (
  id INTEGER PRIMARY KEY AUTOINCREMENT, group_id INTEGER NOT NULL, bot_id TEXT NOT NULL, tool_id INTEGER NOT NULL,
  tool_name TEXT NOT NULL, turn_seq INTEGER NOT NULL, turn_epoch INTEGER NOT NULL DEFAULT 0,
  call_id TEXT NOT NULL, arguments TEXT NOT NULL DEFAULT '{}', status TEXT NOT NULL DEFAULT 'pending',
  result TEXT NOT NULL DEFAULT '', error_msg TEXT NOT NULL DEFAULT '', duration_ms INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0, completed_at INTEGER, execution_started_at INTEGER NULL
);
CREATE TABLE llm_connections (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, provider TEXT NOT NULL, api_key_enc TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE model_prices (
  connection_id INTEGER NOT NULL, model TEXT NOT NULL, currency TEXT NOT NULL DEFAULT 'USD',
  input_micros_per_1m INTEGER NOT NULL DEFAULT 0, output_micros_per_1m INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (connection_id, model)
);
CREATE TABLE managed_agents (
  id INTEGER PRIMARY KEY AUTOINCREMENT, group_id INTEGER NOT NULL, bot_id TEXT NOT NULL,
  connection_id INTEGER NOT NULL, model TEXT NOT NULL DEFAULT '', persona TEXT NOT NULL DEFAULT '',
  max_output_tokens INTEGER NOT NULL DEFAULT 512, context_max_messages INTEGER NOT NULL DEFAULT 20,
  context_max_chars INTEGER NOT NULL DEFAULT 12000, daily_run_limit INTEGER NOT NULL DEFAULT 50,
  daily_budget_micros INTEGER, enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE agent_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT, agent_id INTEGER NOT NULL, group_id INTEGER NOT NULL,
  bot_id TEXT NOT NULL, turn_seq INTEGER NOT NULL, turn_epoch INTEGER NOT NULL DEFAULT 0,
  attempt INTEGER NOT NULL DEFAULT 1, model TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'queued',
  request_chars INTEGER NOT NULL DEFAULT 0, prompt_tokens INTEGER, completion_tokens INTEGER, total_tokens INTEGER,
  est_cost_micros INTEGER, cost_micros INTEGER, cost_basis TEXT NOT NULL DEFAULT 'none',
  cost_confirmed INTEGER NOT NULL DEFAULT 0, response_chars INTEGER NOT NULL DEFAULT 0,
  error_msg TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER, completed_at INTEGER
);
`)
	_ = rawDB.Close()
	if err != nil {
		t.Fatalf("seed legacy v10 schema: %v", err)
	}

	st, err := Open(dbPath, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer st.Close()

	// Create group with one empty rolePrompt and one oversized rolePrompt (capped at MaxRolePromptRunes).
	longPrompt := strings.Repeat("x", MaxRolePromptRunes+250)
	gid, err := st.CreateGroup(context.Background(), CreateGroupInput{
		Name: "Roles", Description: "D", Topic: "T", TurnMode: "auto_round_robin", MaxTurns: 10,
		Members: []MemberInput{
			{Name: "EmptyRole", RoleTitle: "Dev", RolePrompt: ""},
			{Name: "LongRole", RoleTitle: "Reviewer", RolePrompt: "  " + longPrompt + "  "},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	detail, err := st.GetGroupDetail(context.Background(), gid, 1000)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	if detail.Members[0].RolePrompt != "" {
		t.Fatalf("expected empty rolePrompt, got %q", detail.Members[0].RolePrompt)
	}
	if len([]rune(detail.Members[1].RolePrompt)) != MaxRolePromptRunes {
		t.Fatalf("rolePrompt len = %d; want %d", len([]rune(detail.Members[1].RolePrompt)), MaxRolePromptRunes)
	}

	// Empty rolePrompt must be omitted from RoomState JSON for 100% baseline compatibility.
	rsEmpty, err := st.GetRoomState(context.Background(), detail.Members[0].AgentToken, 1000)
	if err != nil {
		t.Fatalf("GetRoomState: %v", err)
	}
	rawEmpty, _ := json.Marshal(rsEmpty)
	if strings.Contains(string(rawEmpty), `"rolePrompt"`) {
		t.Fatalf("expected empty rolePrompt to be omitted from RoomState JSON: %s", rawEmpty)
	}

	// Live edit via SetMemberRolePrompt takes effect immediately on the next RoomState read.
	if err := st.SetMemberRolePrompt(context.Background(), gid, "bot_1", "Focus on SQLite edge cases.", 2000); err != nil {
		t.Fatalf("SetMemberRolePrompt: %v", err)
	}
	rsUpdated, err := st.GetRoomState(context.Background(), detail.Members[0].AgentToken, 2000)
	if err != nil {
		t.Fatalf("GetRoomState after update: %v", err)
	}
	if rsUpdated.RolePrompt != "Focus on SQLite edge cases." {
		t.Fatalf("RolePrompt = %q; want updated text", rsUpdated.RolePrompt)
	}
}

func TestReviewModeVerdictsAndTransitions(t *testing.T) {
	approveCases := []string{
		"APPROVED",
		"[APPROVED] looks solid",
		"LGTM, ready to ship.",
		"Verdict: APPROVE",
		"تم الاعتماد النهائي",
		"معتمد",
	}
	for _, c := range approveCases {
		if !isReviewApproval(c) {
			t.Errorf("isReviewApproval(%q) = false; want true", c)
		}
	}

	rejectCases := []string{
		"",
		"CHANGES_REQUESTED: add tests",
		"NOT APPROVED yet",
		"Rejected due to race condition",
		"Needs revision on error handling",
		"النسخة غير معتمدة",
		"مرفوض حاليًا",
		"يحتاج تعديل قبل الاعتماد",
	}
	for _, c := range rejectCases {
		if isReviewApproval(c) {
			t.Errorf("isReviewApproval(%q) = true; want false", c)
		}
	}

	st, err := Open(filepath.Join(t.TempDir(), "review.db"), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	gid, err := st.CreateGroup(context.Background(), CreateGroupInput{
		Name: "Review Test", Topic: "PR Review", TurnMode: "review", MaxTurns: 10,
		Members: []MemberInput{
			{Name: "Writer"}, {Name: "Critic"}, {Name: "Approver"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("CreateGroup review: %v", err)
	}

	d, err := st.GetGroupDetail(context.Background(), gid, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if d.Group.Status != "running" || d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_1" {
		t.Fatalf("initial review state = status:%s cur:%v", d.Group.Status, d.Group.CurrentTurnBotID)
	}

	// Skip advances Writer -> Critic without consuming turnSeq.
	if err := st.SkipCurrentTurn(context.Background(), gid, 1100); err != nil {
		t.Fatal(err)
	}
	d, _ = st.GetGroupDetail(context.Background(), gid, 1100)
	if *d.Group.CurrentTurnBotID != "bot_2" || d.Group.TurnSeq != 1 {
		t.Fatalf("after skip = cur:%v seq:%d; want bot_2 seq 1", d.Group.CurrentTurnBotID, d.Group.TurnSeq)
	}

	// Pause & Resume preserve Critic turn.
	if err := st.PauseGroup(context.Background(), gid, 1200); err != nil {
		t.Fatal(err)
	}
	if err := st.ResumeGroup(context.Background(), gid, 1300); err != nil {
		t.Fatal(err)
	}
	d, _ = st.GetGroupDetail(context.Background(), gid, 1300)
	if d.Group.Status != "running" || *d.Group.CurrentTurnBotID != "bot_2" {
		t.Fatalf("after resume = status:%s cur:%v", d.Group.Status, d.Group.CurrentTurnBotID)
	}

	// Switch turn mode to leader_round and back to review cleanly.
	if err := st.SetTurnMode(context.Background(), gid, "leader_round", 1400); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTurnMode(context.Background(), gid, "review", 1500); err != nil {
		t.Fatal(err)
	}
	d, _ = st.GetGroupDetail(context.Background(), gid, 1500)
	if d.Group.TurnMode != "review" {
		t.Fatalf("turnMode = %q; want review", d.Group.TurnMode)
	}
}
