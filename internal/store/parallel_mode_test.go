package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestParallelModeRoundIsolationPartialTimeoutAndMock(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(1_000)

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:         "Parallel Council",
		Topic:        "Independent architecture ideas",
		TurnMode:     "parallel",
		MaxTurns:     4,
		MockDelaySec: ptrInt64(2),
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Architect"},
			{Name: "Beta", RoleTitle: "Security"},
			{Name: "Gamma", RoleTitle: "Performance"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup(parallel): %v", err)
	}

	d, err := st.GetGroupDetail(ctx, gid, now)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	if d.Group.Status != "running" || d.Group.TurnSeq != 1 || d.Group.TurnMode != "parallel" {
		t.Fatalf("initial parallel group = %+v; want running seq 1 parallel", d.Group)
	}
	if len(d.Group.TurnQueue) != 3 {
		t.Fatalf("initial TurnQueue = %v; want 3 members", d.Group.TurnQueue)
	}

	tok1 := d.Members[0].AgentToken
	tok2 := d.Members[1].AgentToken
	tok3 := d.Members[2].AgentToken

	// All 3 bots see isYourTurn=true simultaneously at round 1.
	for i, tok := range []string{tok1, tok2, tok3} {
		rs, err := st.GetRoomState(ctx, tok, now+int64(i+1))
		if err != nil || rs == nil {
			t.Fatalf("GetRoomState bot %d: %v", i+1, err)
		}
		if !rs.IsYourTurn || rs.TurnSeq != 1 || rs.TurnMode != "parallel" {
			t.Fatalf("bot %d initial state = turn:%v seq:%d mode:%q", i+1, rs.IsYourTurn, rs.TurnSeq, rs.TurnMode)
		}
	}

	// Bot 1 submits its round-1 reply.
	ok, err := st.SubmitBotReply(ctx, tok1, 1, "Alpha secret idea R1", now+100)
	if err != nil || !ok {
		t.Fatalf("bot_1 SubmitBotReply = (%v, %v); want (true, nil)", ok, err)
	}

	// Duplicate submission by Bot 1 in the same round must return accepted=false.
	dup, err := st.SubmitBotReply(ctx, tok1, 1, "Alpha duplicate", now+110)
	if err != nil || dup {
		t.Fatalf("bot_1 duplicate SubmitBotReply = (%v, %v); want (false, nil)", dup, err)
	}

	// Send a leader message while round 1 is still open; peers must see the leader message
	// but MUST NOT see Bot 1's round-1 reply yet.
	if err := st.SendLeaderMessage(ctx, gid, "Keep answers concise.", now+120); err != nil {
		t.Fatalf("SendLeaderMessage: %v", err)
	}

	rs1, err := st.GetRoomState(ctx, tok1, now+130)
	if err != nil {
		t.Fatal(err)
	}
	if rs1.IsYourTurn {
		t.Fatal("bot_1 should see isYourTurn=false after submitting in round 1")
	}
	if !containsMsgContent(rs1.Messages, "Alpha secret idea R1") {
		t.Fatal("bot_1 should still see its own round-1 message")
	}

	for _, peerTok := range []string{tok2, tok3} {
		rsPeer, err := st.GetRoomState(ctx, peerTok, now+140)
		if err != nil {
			t.Fatal(err)
		}
		if !rsPeer.IsYourTurn || rsPeer.TurnSeq != 1 {
			t.Fatalf("peer %s should still have turn in round 1 (got turn=%v seq=%d)", rsPeer.BotID, rsPeer.IsYourTurn, rsPeer.TurnSeq)
		}
		if containsMsgContent(rsPeer.Messages, "Alpha secret idea R1") {
			t.Fatalf("ANTI-BIAS LEAK: peer %s saw bot_1 open-round reply: %+v", rsPeer.BotID, rsPeer.Messages)
		}
		if !containsMsgContent(rsPeer.Messages, "Keep answers concise.") {
			t.Fatalf("peer %s should see leader message sent mid-round", rsPeer.BotID)
		}
	}

	// Bot 2 submits, Bot 3 still isolated from both Bot 1 and Bot 2.
	if ok, err := st.SubmitBotReply(ctx, tok2, 1, "Beta security note R1", now+150); err != nil || !ok {
		t.Fatalf("bot_2 SubmitBotReply = (%v, %v)", ok, err)
	}
	rs3Before, err := st.GetRoomState(ctx, tok3, now+160)
	if err != nil {
		t.Fatal(err)
	}
	if containsMsgContent(rs3Before.Messages, "Alpha secret idea R1") || containsMsgContent(rs3Before.Messages, "Beta security note R1") {
		t.Fatalf("ANTI-BIAS LEAK: bot_3 saw peer replies in open round 1: %+v", rs3Before.Messages)
	}

	// Bot 3 completes round 1 -> turnSeq advances to 2 and all 3 replies become visible to everyone.
	if ok, err := st.SubmitBotReply(ctx, tok3, 1, "Gamma latency note R1", now+170); err != nil || !ok {
		t.Fatalf("bot_3 SubmitBotReply = (%v, %v)", ok, err)
	}
	for _, tok := range []string{tok1, tok2, tok3} {
		rs, err := st.GetRoomState(ctx, tok, now+180)
		if err != nil {
			t.Fatal(err)
		}
		if rs.TurnSeq != 2 || !rs.IsYourTurn {
			t.Fatalf("%s after round 1 = seq:%d turn:%v; want seq:2 true", rs.BotID, rs.TurnSeq, rs.IsYourTurn)
		}
		for _, want := range []string{"Alpha secret idea R1", "Beta security note R1", "Gamma latency note R1"} {
			if !containsMsgContent(rs.Messages, want) {
				t.Fatalf("%s at round 2 missing revealed reply %q", rs.BotID, want)
			}
		}
	}

	// Partial round timeout in round 2: only Bot 1 replies, then 90s expires -> advances to round 3 with SkipStreak=0.
	if ok, err := st.SubmitBotReply(ctx, tok1, 2, "Alpha partial R2", now+200); err != nil || !ok {
		t.Fatalf("bot_1 round 2 = (%v, %v)", ok, err)
	}
	if err := st.ProcessExpiredTurn(ctx, gid, now+200+95_000, 90_000); err != nil {
		t.Fatalf("ProcessExpiredTurn partial: %v", err)
	}
	d2, err := st.GetGroupDetail(ctx, gid, now+95_300)
	if err != nil {
		t.Fatal(err)
	}
	if d2.Group.Status != "running" || d2.Group.TurnSeq != 3 || d2.Group.SkipStreak != 0 {
		t.Fatalf("after partial timeout = status:%s seq:%d skip:%d; want running/3/0", d2.Group.Status, d2.Group.TurnSeq, d2.Group.SkipStreak)
	}
	rs2AfterPartial, err := st.GetRoomState(ctx, tok2, now+95_310)
	if err != nil {
		t.Fatal(err)
	}
	if !containsMsgContent(rs2AfterPartial.Messages, "Alpha partial R2") {
		t.Fatal("partial round-2 reply should be revealed on round 3")
	}

	// Full silent timeout in round 3 (zero replies): group pauses automatically with system event.
	if err := st.ProcessExpiredTurn(ctx, gid, d2.Group.TurnStartedAt+95_000, 90_000); err != nil {
		t.Fatalf("ProcessExpiredTurn silent: %v", err)
	}
	d3, err := st.GetGroupDetail(ctx, gid, d2.Group.TurnStartedAt+95_010)
	if err != nil {
		t.Fatal(err)
	}
	if d3.Group.Status != "paused" {
		t.Fatalf("after silent parallel round status = %s; want paused", d3.Group.Status)
	}
	if len(d3.Messages) == 0 || d3.Messages[len(d3.Messages)-1].SenderBotID != "system" {
		t.Fatalf("expected system auto-pause message, got %+v", d3.Messages)
	}

	// Resume resumes round 3, SkipCurrentTurn rotates cleanly, and RemoveMember completes round when removing last pending member.
	if err := st.ResumeGroup(ctx, gid, now+200_000); err != nil {
		t.Fatalf("ResumeGroup: %v", err)
	}
	if err := st.SetTurnMode(ctx, gid, "auto_round_robin", now+200_100); err != nil {
		t.Fatalf("SetTurnMode -> auto_round_robin: %v", err)
	}
	if err := st.SetTurnMode(ctx, gid, "parallel", now+200_200); err != nil {
		t.Fatalf("SetTurnMode -> parallel: %v", err)
	}
	if err := st.SkipCurrentTurn(ctx, gid, now+200_300); err != nil {
		t.Fatalf("SkipCurrentTurn(empty round): %v", err)
	}
	dSkip, err := st.GetGroupDetail(ctx, gid, now+200_310)
	if err != nil || dSkip.Group.TurnSeq != 3 {
		t.Fatalf("after empty-round skip seq = %v (err=%v); want 3", dSkip.Group.TurnSeq, err)
	}

	// Parallel mock + real bot mix: two mocks reply together without quoting each other,
	// then NextDue switches cleanly to timeout waiting for the real bot.
	gidMix, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:         "Parallel Mock Mix",
		Topic:        "Brainstorm",
		TurnMode:     "parallel",
		MaxTurns:     3,
		MockDelaySec: ptrInt64(2),
		Members: []MemberInput{
			{Name: "MockOne", IsMock: true},
			{Name: "MockTwo", IsMock: true},
			{Name: "RealThree", IsMock: false},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup mock mix: %v", err)
	}
	dueBefore, err := st.NextDue(ctx, gidMix, now+500, 90_000)
	if err != nil || dueBefore.Kind != "mock" {
		t.Fatalf("NextDue before mock delay = %+v (err=%v); want mock", dueBefore, err)
	}
	if err := st.ProcessDueMock(ctx, gidMix, now+2_500); err != nil {
		t.Fatalf("ProcessDueMock: %v", err)
	}
	dMix, err := st.GetGroupDetail(ctx, gidMix, now+2_500)
	if err != nil {
		t.Fatal(err)
	}
	if dMix.Group.TurnSeq != 1 || len(dMix.Group.TurnQueue) != 1 || dMix.Group.TurnQueue[0] != "bot_3" {
		t.Fatalf("after parallel mocks = seq:%d queue:%v; want seq:1 [bot_3]", dMix.Group.TurnSeq, dMix.Group.TurnQueue)
	}
	for _, msg := range dMix.Messages {
		if msg.SenderBotID == "bot_2" && strings.Contains(msg.Content, "MockOne") {
			t.Fatalf("MockTwo quoted MockOne's hidden open-round reply: %q", msg.Content)
		}
	}
	dueAfter, err := st.NextDue(ctx, gidMix, now+2_600, 90_000)
	if err != nil || dueAfter.Kind != "timeout" {
		t.Fatalf("NextDue after mocks finished = %+v (err=%v); want timeout", dueAfter, err)
	}

	// Removing last pending member bot_3 advances round 1 -> 2.
	if err := st.RemoveMember(ctx, gidMix, "bot_3", now+2_700); err != nil {
		t.Fatalf("RemoveMember bot_3: %v", err)
	}
	dAfterRem, err := st.GetGroupDetail(ctx, gidMix, now+2_700)
	if err != nil {
		t.Fatal(err)
	}
	if dAfterRem.Group.TurnSeq != 2 {
		t.Fatalf("after removing last pending member seq = %d; want 2", dAfterRem.Group.TurnSeq)
	}
}

func TestParallelModeManagedAgentsConcurrentAssignments(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "parallel_managed.db")
	st, err := Open(dbPath, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	now := int64(50_000)
	conn, err := st.CreateConnection(ctx, LLMConnectionInput{
		Provider: "deepseek",
		Label:    "Test Key",
		APIKey:   testAPIKey,
	}, now)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Managed Parallel",
		TurnMode: "parallel",
		MaxTurns: 2,
		Members: []MemberInput{
			{Name: "ExtA"},
			{Name: "ExtB"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	ag1, err := st.CreateManagedAgent(ctx, gid, MemberInput{Name: "ManagedA"}, ManagedAgentInput{
		ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: true,
	}, now)
	if err != nil {
		t.Fatalf("CreateManagedAgent A: %v", err)
	}
	ag2, err := st.CreateManagedAgent(ctx, gid, MemberInput{Name: "ManagedB"}, ManagedAgentInput{
		ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: true,
	}, now)
	if err != nil {
		t.Fatalf("CreateManagedAgent B: %v", err)
	}
	if _, err := st.CreateManagedAgent(ctx, gid, MemberInput{Name: "DisabledC"}, ManagedAgentInput{
		ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: false,
	}, now); err != nil {
		t.Fatalf("CreateManagedAgent C: %v", err)
	}

	// Re-sync parallel round participants to include the newly added managed agents, excluding DisabledC.
	if err := st.SetTurnMode(ctx, gid, "auto_round_robin", now+10); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTurnMode(ctx, gid, "parallel", now+20); err != nil {
		t.Fatal(err)
	}

	assigns, err := st.RunnableManagedAssignments(ctx)
	if err != nil {
		t.Fatalf("RunnableManagedAssignments: %v", err)
	}
	if len(assigns) != 2 || !assigns[0].Parallel || !assigns[1].Parallel {
		t.Fatalf("assigns = %+v; want 2 parallel assignments for %s & %s", assigns, ag1.BotID, ag2.BotID)
	}

	r1, _, err := st.EnsureAgentRun(ctx, gid, ag1.BotID, now+30)
	if err != nil || r1 == nil {
		t.Fatalf("EnsureAgentRun %s = %v, %v", ag1.BotID, r1, err)
	}
	r2, _, err := st.EnsureAgentRun(ctx, gid, ag2.BotID, now+31)
	if err != nil || r2 == nil {
		t.Fatalf("EnsureAgentRun %s = %v, %v", ag2.BotID, r2, err)
	}
	if ok, err := st.StartAgentRun(ctx, r1.ID, AgentRunStart{RequestMsgCount: 1, RequestChars: 10}, now+40); err != nil || !ok {
		t.Fatalf("StartAgentRun r1 = %v, %v", ok, err)
	}
	if ok, err := st.StartAgentRun(ctx, r2.ID, AgentRunStart{RequestMsgCount: 1, RequestChars: 10}, now+41); err != nil || !ok {
		t.Fatalf("StartAgentRun r2 = %v, %v", ok, err)
	}

	// ManagedA submits before ManagedB finishes.
	if ok, err := st.SubmitManagedAgentReply(ctx, r1.ID, r1.TurnSeq, "ManagedA hidden R1", AgentUsage{}, now+50); err != nil || !ok {
		t.Fatalf("SubmitManagedAgentReply r1 = %v, %v", ok, err)
	}

	// Prompt loaded for ManagedB mid-round must STILL hide ManagedA's reply, and ManagedB can still submit cleanly!
	p2, err := st.LoadAgentRunPrompt(ctx, r2.ID, 10)
	if err != nil {
		t.Fatalf("LoadAgentRunPrompt r2: %v", err)
	}
	if containsMsgContent(p2.Messages, "ManagedA hidden R1") {
		t.Fatalf("managed %s prompt leaked %s open-round reply: %+v", ag2.BotID, ag1.BotID, p2.Messages)
	}
	if ok, err := st.SubmitManagedAgentReply(ctx, r2.ID, r2.TurnSeq, "ManagedB reply R1", AgentUsage{}, now+60); err != nil || !ok {
		t.Fatalf("SubmitManagedAgentReply r2 = %v, %v", ok, err)
	}
	// Complete remaining external members of round 1 -> advances to round 2.
	dMid, err := st.GetGroupDetail(ctx, gid, now+65)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range dMid.Members {
		if m.BotID == "bot_1" || m.BotID == "bot_2" {
			if ok, err := st.SubmitBotReply(ctx, m.AgentToken, 1, "Ext reply "+m.BotID, now+68); err != nil || !ok {
				t.Fatalf("SubmitBotReply %s = %v, %v", m.BotID, ok, err)
			}
		}
	}

	d, err := st.GetGroupDetail(ctx, gid, now+70)
	if err != nil {
		t.Fatal(err)
	}
	if d.Group.TurnSeq != 2 {
		t.Fatalf("after all active members replied TurnSeq = %d; want 2", d.Group.TurnSeq)
	}
}

func containsMsgContent(msgs []Message, substr string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Content, substr) {
			return true
		}
	}
	return false
}

func ptrInt64(v int64) *int64 { return &v }
