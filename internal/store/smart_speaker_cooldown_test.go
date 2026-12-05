package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemberHealthMetricsAndCooldownLifecycle(t *testing.T) {
	st := openTestStore(t)
	st.SetCooldownPolicy(2, 60) // 2 consecutive failures -> 60s cooldown
	ctx := context.Background()
	now := int64(100_000)

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Smart Cooldown Team",
		TurnMode: "auto_round_robin",
		MaxTurns: 12,
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Planner"},
			{Name: "Broken", RoleTitle: "Worker"},
			{Name: "Gamma", RoleTitle: "Verifier"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	d := detail(t, st, gid, now)
	for _, id := range []string{"bot_1", "bot_2", "bot_3"} {
		if _, err := st.GetRoomState(ctx, tokenOf(d, id), now); err != nil {
			t.Fatalf("touch %s: %v", id, err)
		}
	}

	// Alpha replies quickly (20ms) -> moves turn to Broken (bot_2).
	if ok, err := st.SubmitBotReply(ctx, tokenOf(d, "bot_1"), 1, "Alpha R1", now+20); err != nil || !ok {
		t.Fatalf("Alpha R1 = %v, %v", ok, err)
	}
	d = detail(t, st, gid, now+20)
	if d.Members[0].ResponseCount != 1 || d.Members[0].LastLatencyMs != 20 || d.Members[0].AvgLatencyMs != 20 {
		t.Fatalf("Alpha metrics = %+v; want count=1 last=20 avg=20", d.Members[0])
	}

	// Broken times out #1 -> failure=1 (<2), NOT in cooldown yet -> skips to Gamma.
	if err := st.ProcessExpiredTurn(ctx, gid, now+95_000, 90_000); err != nil {
		t.Fatalf("Broken timeout #1: %v", err)
	}
	d = detail(t, st, gid, now+95_000)
	if d.Members[1].ConsecutiveFailures != 1 || d.Members[1].CooldownUntil != 0 {
		t.Fatalf("Broken after timeout #1 = %+v; want failures=1, cooldown=0", d.Members[1])
	}
	if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_3" {
		t.Fatalf("after timeout #1 current = %v; want bot_3", d.Group.CurrentTurnBotID)
	}

	// Gamma replies cleanly (30ms) while Broken still polls room without submitting -> Broken gets another turn and times out #2 -> enters 60s cooldown.
	for _, id := range []string{"bot_1", "bot_2", "bot_3"} {
		if _, err := st.GetRoomState(ctx, tokenOf(d, id), now+95_020); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := st.SubmitBotReply(ctx, tokenOf(d, "bot_3"), 2, "Gamma R2", now+95_030); err != nil || !ok {
		t.Fatalf("Gamma R2 = %v, %v", ok, err)
	}
	// Broken holds turn 3/4 before entering cooldown -> force second timeout.
	d = detail(t, st, gid, now+95_030)
	if d.Group.CurrentTurnBotID != nil && *d.Group.CurrentTurnBotID == "bot_1" {
		if ok, err := st.SubmitBotReply(ctx, tokenOf(d, "bot_1"), d.Group.TurnSeq, "Alpha cycle", now+95_050); err != nil || !ok {
			t.Fatalf("Alpha cycle: %v, %v", ok, err)
		}
		d = detail(t, st, gid, now+95_050)
	}
	if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_2" {
		t.Fatalf("expected turn on bot_2 before 2nd failure, got %v", d.Group.CurrentTurnBotID)
	}
	t2Now := d.Group.TurnStartedAt + 95_000
	if err := st.ProcessExpiredTurn(ctx, gid, t2Now, 90_000); err != nil {
		t.Fatalf("Broken timeout #2: %v", err)
	}
	d = detail(t, st, gid, t2Now)
	broken := d.Members[1]
	if broken.ConsecutiveFailures != 2 || broken.CooldownUntil != t2Now+60_000 || broken.CooldownReason == "" {
		t.Fatalf("Broken after timeout #2 = %+v; want failures=2 cooldownUntil=%d", broken, t2Now+60_000)
	}
	if len(d.Messages) == 0 || d.Messages[len(d.Messages)-1].SenderBotID != "system" || !strings.Contains(d.Messages[len(d.Messages)-1].Content, "تهدئة") {
		t.Fatalf("expected system cooldown notice, got %+v", d.Messages)
	}

	// Keep Alpha and Gamma online during cooldown; every turn must skip Broken immediately!
	for step := int64(1); step <= 4; step++ {
		curNow := t2Now + step*100
		if _, err := st.GetRoomState(ctx, tokenOf(d, "bot_1"), curNow); err != nil {
			t.Fatal(err)
		}
		if _, err := st.GetRoomState(ctx, tokenOf(d, "bot_3"), curNow); err != nil {
			t.Fatal(err)
		}
		d = detail(t, st, gid, curNow)
		if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID == "bot_2" {
			t.Fatalf("Broken was selected while in active cooldown at step %d!", step)
		}
		cur := *d.Group.CurrentTurnBotID
		if ok, err := st.SubmitBotReply(ctx, tokenOf(d, cur), d.Group.TurnSeq, "healthy reply", curNow+10); err != nil || !ok {
			t.Fatalf("SubmitBotReply(%s): %v, %v", cur, ok, err)
		}
	}

	// Once cooldown expires (> 60s later), Broken automatically rejoins routing and resets on reply.
	afterExpiry := t2Now + 65_000
	for _, id := range []string{"bot_1", "bot_2", "bot_3"} {
		if _, err := st.GetRoomState(ctx, tokenOf(d, id), afterExpiry); err != nil {
			t.Fatal(err)
		}
	}
	d = detail(t, st, gid, afterExpiry)
	for hop := 0; hop < 2 && d.Group.CurrentTurnBotID != nil && *d.Group.CurrentTurnBotID != "bot_2"; hop++ {
		if ok, err := st.SubmitBotReply(ctx, tokenOf(d, *d.Group.CurrentTurnBotID), d.Group.TurnSeq, "post-expiry", afterExpiry+int64(10*(hop+1))); err != nil || !ok {
			t.Fatal(err)
		}
		d = detail(t, st, gid, afterExpiry+int64(10*(hop+1)))
	}
	if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_2" {
		t.Fatalf("expected Broken (bot_2) to rejoin rotation after cooldown expiry, got %v", d.Group.CurrentTurnBotID)
	}
	if ok, err := st.SubmitBotReply(ctx, tokenOf(d, "bot_2"), d.Group.TurnSeq, "Broken is back!", afterExpiry+50); err != nil || !ok {
		t.Fatalf("Broken recovery reply = %v, %v", ok, err)
	}
	d = detail(t, st, gid, afterExpiry+50)
	if d.Members[1].ConsecutiveFailures != 0 || d.Members[1].CooldownUntil != 0 {
		t.Fatalf("Broken after recovery = %+v; want cleared health stats", d.Members[1])
	}
}

func TestSmartSpeakerChannelAndDirectMentionException(t *testing.T) {
	st := openTestStore(t)
	st.SetCooldownPolicy(1, 120)
	ctx := context.Background()
	now := int64(200_000)

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Leader Smart Channel",
		TurnMode: "leader_round",
		MaxTurns: 10,
		Members: []MemberInput{
			{Name: "SlowBot", RoleTitle: "slow"},
			{Name: "CoolingBot", RoleTitle: "down"},
			{Name: "FastBot", RoleTitle: "fast"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	// Put CoolingBot in cooldown, SlowBot with avgLatency=2000ms, FastBot with avgLatency=25ms.
	if _, err := st.db.ExecContext(ctx, `
		UPDATE bot_members SET avg_latency_ms = 2000, last_latency_ms = 2000, response_count = 3, last_seen_at = ? WHERE group_id = ? AND bot_id = 'bot_1';
		UPDATE bot_members SET consecutive_failures = 1, cooldown_until = ?, cooldown_reason = 'timeout', last_seen_at = ? WHERE group_id = ? AND bot_id = 'bot_2';
		UPDATE bot_members SET avg_latency_ms = 25, last_latency_ms = 25, response_count = 3, last_seen_at = ? WHERE group_id = ? AND bot_id = 'bot_3';`,
		now, gid, now+120_000, now, gid, now, gid); err != nil {
		t.Fatalf("seed metrics: %v", err)
	}

	// @channel must skip CoolingBot and queue FastBot ahead of SlowBot!
	if err := st.SendLeaderMessage(ctx, gid, "@channel give me status", now+10); err != nil {
		t.Fatalf("SendLeaderMessage(@channel): %v", err)
	}
	d := detail(t, st, gid, now+10)
	if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_3" {
		t.Fatalf("@channel picked %v first; want bot_3 (FastBot)", d.Group.CurrentTurnBotID)
	}
	if len(d.Group.TurnQueue) != 1 || d.Group.TurnQueue[0] != "bot_1" {
		t.Fatalf("@channel queue = %v; want [bot_1] (CoolingBot excluded)", d.Group.TurnQueue)
	}

	// Explicit direct @mention of CoolingBot MUST still allow addressing it directly,
	// and when CoolingBot answers, its cooldown is cleared immediately.
	if err := st.SendLeaderMessage(ctx, gid, "@CoolingBot please report", now+20); err != nil {
		t.Fatalf("SendLeaderMessage(@CoolingBot): %v", err)
	}
	d = detail(t, st, gid, now+20)
	if d.Group.CurrentTurnBotID == nil || *d.Group.CurrentTurnBotID != "bot_2" {
		t.Fatalf("direct @CoolingBot mention = %v; want bot_2", d.Group.CurrentTurnBotID)
	}
	if ok, err := st.SubmitBotReply(ctx, tokenOf(d, "bot_2"), d.Group.TurnSeq, "CoolingBot back!", now+40); err != nil || !ok {
		t.Fatalf("CoolingBot reply = %v, %v", ok, err)
	}
	d = detail(t, st, gid, now+40)
	if d.Members[1].CooldownUntil != 0 || d.Members[1].ConsecutiveFailures != 0 {
		t.Fatalf("CoolingBot after direct reply still cooling: %+v", d.Members[1])
	}
}

func TestManagedAgentRepeatedFailureCooldownAndImmediateRotate(t *testing.T) {
	st, gid, _ := managedFixture(t, ManagedAgentInput{})
	st.SetCooldownPolicy(2, 120)
	ctx := context.Background()

	// 1st failure leaves turn on bot_3 (consecutiveFailures=1 < threshold=2).
	d := advanceToManaged(t, st, gid, 1_000)
	r1, _, err := st.EnsureAgentRun(ctx, gid, "bot_3", 1_100)
	if err != nil || r1 == nil {
		t.Fatalf("EnsureAgentRun 1: %v, %v", r1, err)
	}
	if ok, err := st.StartAgentRun(ctx, r1.ID, AgentRunStart{}, 1_200); err != nil || !ok {
		t.Fatal(err)
	}
	if err := st.FailAgentRun(ctx, r1.ID, "provider_500", "upstream failure", 1_300); err != nil {
		t.Fatalf("FailAgentRun 1: %v", err)
	}
	dAfter1 := detail(t, st, gid, 1_300)
	if dAfter1.Group.CurrentTurnBotID == nil || *dAfter1.Group.CurrentTurnBotID != "bot_3" {
		t.Fatalf("after 1st failure turn = %v; want bot_3 retained for retry", dAfter1.Group.CurrentTurnBotID)
	}
	if dAfter1.Members[2].ConsecutiveFailures != 1 || dAfter1.Members[2].CooldownUntil != 0 {
		t.Fatalf("bot_3 after failure #1 = %+v", dAfter1.Members[2])
	}

	// Skip once so another healthy turn proceeds, then return to bot_3 and fail again (#2) -> cooldown + immediate rotate!
	if err := st.SkipCurrentTurn(ctx, gid, 1_400); err != nil {
		t.Fatal(err)
	}
	d = detail(t, st, gid, 1_400)
	for d.Group.CurrentTurnBotID != nil && *d.Group.CurrentTurnBotID != "bot_3" {
		cur := *d.Group.CurrentTurnBotID
		if ok, err := st.SubmitBotReply(ctx, tokenOf(d, cur), d.Group.TurnSeq, "healthy step", 1_500); err != nil || !ok {
			t.Fatal(err)
		}
		d = detail(t, st, gid, 1_500)
	}
	r2, _, err := st.EnsureAgentRun(ctx, gid, "bot_3", 1_600)
	if err != nil || r2 == nil {
		t.Fatalf("EnsureAgentRun 2: %v, %v", r2, err)
	}
	if ok, err := st.StartAgentRun(ctx, r2.ID, AgentRunStart{}, 1_700); err != nil || !ok {
		t.Fatal(err)
	}
	if err := st.FailAgentRun(ctx, r2.ID, "provider_500", "still down", 1_800); err != nil {
		t.Fatalf("FailAgentRun 2: %v", err)
	}
	dAfter2 := detail(t, st, gid, 1_800)
	if dAfter2.Members[2].CooldownUntil == 0 {
		t.Fatal("expected bot_3 to enter cooldown after 2nd failure")
	}
	if dAfter2.Group.CurrentTurnBotID == nil || *dAfter2.Group.CurrentTurnBotID == "bot_3" {
		t.Fatalf("expected FailAgentRun on cooldown threshold to immediately rotate off bot_3, still got %v", dAfter2.Group.CurrentTurnBotID)
	}
}

func simulateAutoRoundRobinWorkload(tb testing.TB, cooldownThreshold int64) (avgRoundMs float64, elapsedMs int64) {
	tb.Helper()
	st, err := Open(filepath.Join(tb.TempDir(), "cooldown_bench.db"), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		tb.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()
	st.SetCooldownPolicy(cooldownThreshold, 600)
	ctx := context.Background()

	const (
		timeoutMs   = int64(90_000)
		replyMs     = int64(50)
		totalTurns  = int64(24) // 8 rounds x 3 members equivalent
		roundPeriod = int64(3)
	)
	now := int64(1_000)
	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Cooldown Benchmark Group",
		TurnMode: "auto_round_robin",
		MaxTurns: totalTurns,
		Members: []MemberInput{
			{Name: "FastA"},
			{Name: "DeadB"},
			{Name: "FastC"},
		},
	}, now)
	if err != nil {
		tb.Fatalf("CreateGroup: %v", err)
	}

	loadDetail := func(ts int64) *GroupDetail {
		gd, err := st.GetGroupDetail(ctx, gid, ts)
		if err != nil {
			tb.Fatalf("GetGroupDetail: %v", err)
		}
		return gd
	}
	tokFor := func(gd *GroupDetail, botID string) string {
		for _, m := range gd.Members {
			if m.BotID == botID {
				return m.AgentToken
			}
		}
		tb.Fatalf("token not found for %s", botID)
		return ""
	}

	d := loadDetail(now)
	for d.Group.Status == "running" {
		// All three bots stay "online" (e.g. heartbeating / managed enabled),
		// while DeadB's reply handler is broken and keeps timing out.
		for _, id := range []string{"bot_1", "bot_2", "bot_3"} {
			if _, err := st.GetRoomState(ctx, tokFor(d, id), now); err != nil {
				tb.Fatalf("GetRoomState %s: %v", id, err)
			}
		}

		d = loadDetail(now)
		if d.Group.CurrentTurnBotID == nil {
			break
		}
		cur := *d.Group.CurrentTurnBotID
		if cur == "bot_2" {
			// DeadB never replies -> wait full TURN_TIMEOUT_SEC.
			now += timeoutMs + 100
			if err := st.ProcessExpiredTurn(ctx, gid, now, timeoutMs); err != nil {
				tb.Fatalf("ProcessExpiredTurn: %v", err)
			}
		} else {
			now += replyMs
			if ok, err := st.SubmitBotReply(ctx, tokFor(d, cur), d.Group.TurnSeq, "fast ack", now); err != nil || !ok {
				tb.Fatalf("SubmitBotReply(%s seq=%d): %v, %v", cur, d.Group.TurnSeq, ok, err)
			}
		}
		d = loadDetail(now)
	}
	if d.Group.Status != "completed" {
		tb.Fatalf("workload ended with status=%s; want completed", d.Group.Status)
	}
	rounds := float64(totalTurns) / float64(roundPeriod)
	total := now - 1_000
	return float64(total) / rounds, total
}

// TestRoundLatencyReductionWithCooldown proves that skipping a failed/timed-out
// bot via cooldown reduces average round latency by at least 50% compared to
// waiting TURN_TIMEOUT_SEC on every cycle.
func TestRoundLatencyReductionWithCooldown(t *testing.T) {
	baselineAvgRound, baselineTotal := simulateAutoRoundRobinWorkload(t, 999)
	cooldownAvgRound, cooldownTotal := simulateAutoRoundRobinWorkload(t, 2)

	reductionPct := (baselineAvgRound - cooldownAvgRound) / baselineAvgRound * 100.0
	t.Logf("Baseline (no cooldown): total=%dms avg_round=%.1fms | Cooldown (threshold=2): total=%dms avg_round=%.1fms | Reduction=%.1f%%",
		baselineTotal, baselineAvgRound, cooldownTotal, cooldownAvgRound, reductionPct)
	if reductionPct < 50.0 {
		t.Fatalf("round latency reduction = %.1f%%; want >= 50.0%%", reductionPct)
	}
}

func BenchmarkRoundLatencyWithDeadBot(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, _ = simulateAutoRoundRobinWorkload(b, DefaultCooldownThreshold)
	}
}
