package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestDeleteGroupRemovesAllDependentsAndPreservesOtherData(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(1_700_000_000_000)

	sid, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAdminSession(ctx, sid, now, now+600_000); err != nil {
		t.Fatalf("CreateAdminSession: %v", err)
	}

	toolID, err := st.CreateTool(ctx, ToolInput{
		Name:        "delete_test_tool",
		Description: "test tool",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        ToolKindBuiltin,
	}, now)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}

	conn, err := st.CreateConnection(ctx, LLMConnectionInput{
		Provider: "deepseek",
		Label:    "main",
		APIKey:   "sk-test-delete-group-key-1234",
	}, now)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	g1, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Target Group",
		Topic:    "To be deleted",
		TurnMode: "auto_round_robin",
		MaxTurns: 10,
		Members: []MemberInput{
			{Name: "Alpha", AccentColor: "#3B82F6"},
			{Name: "Beta", AccentColor: "#A855F7"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup g1: %v", err)
	}
	g2, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Survivor Group",
		Topic:    "Must stay intact",
		TurnMode: "auto_round_robin",
		MaxTurns: 10,
		Members: []MemberInput{
			{Name: "Gamma", AccentColor: "#10B981"},
			{Name: "Delta", AccentColor: "#F59E0B"},
		},
	}, now+1)
	if err != nil {
		t.Fatalf("CreateGroup g2: %v", err)
	}

	// Populate every group-scoped dependent table on g1.
	if _, err := st.CreateManagedAgent(ctx, g1, MemberInput{Name: "Managed"}, ManagedAgentInput{
		ConnectionID:       conn.ID,
		Model:              "deepseek-flash",
		Persona:            "concise",
		MaxOutputTokens:    128,
		ContextMaxMessages: 10,
		ContextMaxChars:    2000,
		DailyRunLimit:      20,
		Enabled:            true,
	}, now+2); err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}
	if err := st.SetMemberTool(ctx, g1, "bot_1", toolID, true, 3); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}
	if _, err := st.UpsertGroupSkill(ctx, g1, "Checks", "Verify everything", now+3); err != nil {
		t.Fatalf("UpsertGroupSkill: %v", err)
	}
	if err := st.SendLeaderMessage(ctx, g1, "Leader prompt", now+4); err != nil {
		t.Fatalf("SendLeaderMessage g1: %v", err)
	}
	if err := st.SendLeaderMessage(ctx, g2, "Survivor message", now+4); err != nil {
		t.Fatalf("SendLeaderMessage g2: %v", err)
	}

	d1 := detail(t, st, g1, now+5)
	tok1 := tokenOf(d1, "bot_1")
	p1, c1 := int64(10), int64(5)
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "First reply", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &p1, CompletionTokens: &c1},
	}, now+6); err != nil || !ok {
		t.Fatalf("SubmitBotReplyWithUsage: ok=%v err=%v", ok, err)
	}
	if _, err := st.ApproveRoundSummary(ctx, g1, "Summary 1", nil, now+7); err != nil {
		t.Fatalf("ApproveRoundSummary: %v", err)
	}

	pendingTC, created, err := st.InsertToolCallPending(ctx, ToolCallInsert{
		GroupID: g1, BotID: "bot_1", ToolID: toolID, CallID: "call-del-1", TurnSeq: 2, TurnEpoch: 2, CreatedAt: now + 8,
	})
	if err != nil || !created || pendingTC == nil {
		t.Fatalf("InsertToolCallPending: tc=%+v created=%v err=%v", pendingTC, created, err)
	}

	run, _, err := st.EnsureAgentRun(ctx, g1, "bot_3", now+9)
	if err != nil || run == nil {
		t.Fatalf("EnsureAgentRun: run=%+v err=%v", run, err)
	}
	if err := st.FailAgentRun(ctx, run.ID, "err", "failed", now+10); err != nil {
		t.Fatalf("FailAgentRun: %v", err)
	}
	if _, err := st.RetryAgentRun(ctx, run.ID, now+11); err != nil {
		t.Fatalf("RetryAgentRun: %v", err)
	}

	cancelledCh := make(chan []int64, 1)
	st.SetToolCancelHook(func(ids []int64) {
		cancelledCh <- ids
	})

	// Check ListGroups messageCount before delete.
	listBefore, err := st.ListGroups(ctx, now+12)
	if err != nil {
		t.Fatalf("ListGroups before: %v", err)
	}
	if len(listBefore) != 2 {
		t.Fatalf("ListGroups before len = %d; want 2", len(listBefore))
	}
	for _, gs := range listBefore {
		if gs.ID == g1 && gs.MessageCount != 2 {
			t.Fatalf("g1 MessageCount = %d; want 2", gs.MessageCount)
		}
		if gs.ID == g2 && gs.MessageCount != 1 {
			t.Fatalf("g2 MessageCount = %d; want 1", gs.MessageCount)
		}
	}

	if err := st.DeleteGroup(ctx, g1); err != nil {
		t.Fatalf("DeleteGroup(g1): %v", err)
	}

	// Pending tool call should have triggered cancel notification on commit.
	select {
	case ids := <-cancelledCh:
		if len(ids) != 1 || ids[0] != pendingTC.ID {
			t.Fatalf("cancelled tool call ids = %v; want [%d]", ids, pendingTC.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("expected pending tool call cancel notification")
	}

	// Second delete returns ErrNotFound.
	if err := st.DeleteGroup(ctx, g1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second DeleteGroup(g1) = %v; want ErrNotFound", err)
	}

	// Verify all group-scoped tables have 0 rows for g1.
	for _, table := range []string{
		"bot_members",
		"messages",
		"member_tools",
		"tool_calls",
		"managed_agents",
		"agent_runs",
		"group_skills",
		"group_summaries",
		"room_usage_records",
	} {
		var count int
		if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE group_id = ?", g1).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s still has %d rows for deleted group %d", table, count, g1)
		}
	}

	// Verify presence cache for g1 was cleaned and room token no longer resolves.
	if online := st.onlinePresence(g1, now+13); len(online) != 0 {
		t.Errorf("onlinePresence(%d) = %v; want empty", g1, online)
	}
	if rs, err := st.GetRoomState(ctx, tok1, now+13); err != nil || rs != nil {
		t.Fatalf("GetRoomState after DeleteGroup = (%+v, %v); want (nil, nil)", rs, err)
	}

	// Global resources and g2 remain completely intact.
	if !st.IsAdminSessionValid(ctx, sid, now+13) {
		t.Error("admin session was unexpectedly invalidated")
	}
	if _, err := st.GetTool(ctx, toolID); err != nil {
		t.Errorf("global tool disappeared: %v", err)
	}
	if _, err := st.GetConnection(ctx, conn.ID); err != nil {
		t.Errorf("global llm connection disappeared: %v", err)
	}
	d2 := detail(t, st, g2, now+13)
	if len(d2.Members) != 2 || len(d2.Messages) != 1 || d2.MessageCount != 1 {
		t.Errorf("survivor group damaged: members=%d msgs=%d msgCount=%d",
			len(d2.Members), len(d2.Messages), d2.MessageCount)
	}
}
