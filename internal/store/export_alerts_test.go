package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactSecretsAndRoomJSONLExport(t *testing.T) {
	st := openTestStore(t)
	st.SetCooldownPolicy(2, 60)
	ctx := context.Background()
	now := int64(2_000_000)

	var alerts []AlertEvent
	st.SetAlertHook(func(ev AlertEvent) {
		alerts = append(alerts, ev)
	})

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "JSONL Audit Team",
		TurnMode: "auto_round_robin",
		MaxTurns: 3,
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Planner"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	conn, err := st.CreateConnection(ctx, LLMConnectionInput{
		Provider: "deepseek", Label: "primary", APIKey: testAPIKey,
	}, now+10)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if _, err := st.CreateManagedAgent(ctx, gid,
		MemberInput{Name: "Managed", RoleTitle: "Analyst"},
		ManagedAgentInput{ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: false},
		now+20); err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}

	d := detail(t, st, gid, now+20)
	tok1 := tokenOf(d, "bot_1")
	tok2 := tokenOf(d, "bot_2")
	for _, tok := range []string{tok1, tok2} {
		if _, err := st.GetRoomState(ctx, tok, now+30); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate leaked credentials inside a message + approve a summary + trigger cooldown & maxTurns.
	leakedLeader := "Check header Authorization: Bearer sample-bearer-val and room /a/" + tok1 + " plus api_key=" + testAPIKey
	if err := st.SendLeaderMessage(ctx, gid, leakedLeader, now+40); err != nil {
		t.Fatalf("SendLeaderMessage: %v", err)
	}
	p1, c1 := int64(25), int64(15)
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "Turn 1 token "+tok2, ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &p1, CompletionTokens: &c1},
	}, now+50); err != nil || !ok {
		t.Fatalf("Turn 1 = %v, %v", ok, err)
	}
	if _, err := st.ApproveRoundSummary(ctx, gid, "Summary clean "+tok1, nil, now+60); err != nil {
		t.Fatalf("ApproveRoundSummary: %v", err)
	}

	// Touch bot_1 within 45s of expiry so turn 2 stays running on bot_1 when bot_2 times out.
	if _, err := st.GetRoomState(ctx, tok1, now+70_000); err != nil {
		t.Fatal(err)
	}
	// Trigger timeout #1 on bot_2.
	if err := st.ProcessExpiredTurn(ctx, gid, now+95_000, 90_000); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetRoomState(ctx, tok2, now+95_050); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.SubmitBotReply(ctx, tok1, 2, "Turn 2 reply", now+95_100); err != nil || !ok {
		t.Fatalf("Turn 2 = %v, %v", ok, err)
	}
	// Keep bot_1 online before timeout #2 on bot_2 -> enters cooldown & routes Turn 3 to bot_1.
	if _, err := st.GetRoomState(ctx, tok1, now+170_000); err != nil {
		t.Fatal(err)
	}
	if err := st.ProcessExpiredTurn(ctx, gid, now+190_000, 90_000); err != nil {
		t.Fatal(err)
	}

	// Finish turn 3 (now held by bot_1) to hit maxTurns and fire max_turns alert.
	if ok, err := st.SubmitBotReply(ctx, tok1, 3, "Final Turn 3", now+190_100); err != nil || !ok {
		t.Fatalf("Final Turn 3 = %v, %v", ok, err)
	}

	extraSecret := "extra-ops-secret-value"
	rawJSONL, err := st.BuildRoomEventsJSONL(ctx, gid, extraSecret)
	if err != nil {
		t.Fatalf("BuildRoomEventsJSONL: %v", err)
	}
	jsonlStr := string(rawJSONL)

	// Zero secrets/tokens may ever survive redaction.
	for _, forbidden := range []string{tok1, tok2, testAPIKey, "sample-bearer-val", extraSecret} {
		if strings.Contains(jsonlStr, forbidden) {
			t.Fatalf("JSONL export leaked secret %q:\n%s", forbidden, jsonlStr)
		}
	}
	if !strings.Contains(jsonlStr, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] markers in sanitized JSONL:\n%s", jsonlStr)
	}

	// Verify valid NDJSON, chronological order, and expected event types.
	var prevTS int64
	seenTypes := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(rawJSONL))
	for sc.Scan() {
		var ev RoomExportEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("invalid JSONL line %q: %v", sc.Text(), err)
		}
		if ev.Timestamp < prevTS {
			t.Fatalf("events out of chronological order: %d < %d", ev.Timestamp, prevTS)
		}
		prevTS = ev.Timestamp
		seenTypes[ev.EventType] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for _, wantType := range []string{
		"group_status",
		"leader_message",
		"bot_message",
		"turn_skip_or_cooldown",
		"round_summary",
		"usage_recorded",
	} {
		if !seenTypes[wantType] {
			t.Errorf("JSONL missing eventType %q (saw %v)", wantType, seenTypes)
		}
	}

	// Verify both alert types fired cleanly post-commit.
	var sawCooldown, sawMaxTurns bool
	for _, a := range alerts {
		switch a.EventType {
		case AlertBotCooldown:
			sawCooldown = true
		case AlertGroupMaxTurnsReached:
			sawMaxTurns = true
		}
	}
	if !sawCooldown || !sawMaxTurns {
		t.Fatalf("expected both cooldown & max_turns alerts, got %+v", alerts)
	}
}
