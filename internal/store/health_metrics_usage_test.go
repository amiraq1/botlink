package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestComputeP95AndHealthDerivation(t *testing.T) {
	if got := computeP95Ms(nil); got != 0 {
		t.Fatalf("empty p95 = %d; want 0", got)
	}
	if got := computeP95Ms([]int64{42}); got != 42 {
		t.Fatalf("single p95 = %d; want 42", got)
	}
	// 20 elements 10..200 -> 0.95*20 = 19th 1-indexed = 190
	samples := make([]int64, 20)
	for i := range samples {
		samples[i] = int64((i + 1) * 10)
	}
	if got := computeP95Ms(samples); got != 190 {
		t.Fatalf("20-sample p95 = %d; want 190", got)
	}

	// Bounded window keeps at most MaxLatencySamples recent entries.
	var ring []int64
	for i := int64(1); i <= MaxLatencySamples+10; i++ {
		ring = appendLatencySample(ring, i*100)
	}
	if len(ring) != MaxLatencySamples {
		t.Fatalf("ring len = %d; want %d", len(ring), MaxLatencySamples)
	}
	if ring[0] != 1100 {
		t.Fatalf("oldest retained sample = %d; want 1100", ring[0])
	}

	now := int64(100_000)
	if st := deriveMemberHealthStatus(Member{Online: true}, now); st != HealthLive {
		t.Fatalf("healthy online status = %q; want %q", st, HealthLive)
	}
	if st := deriveMemberHealthStatus(Member{Online: true, ConsecutiveFailures: 1}, now); st != HealthDegraded {
		t.Fatalf("failing online status = %q; want %q", st, HealthDegraded)
	}
	if st := deriveMemberHealthStatus(Member{Online: true, CooldownUntil: now + 5000}, now); st != HealthDown {
		t.Fatalf("cooldown status = %q; want %q", st, HealthDown)
	}
	if st := deriveMemberHealthStatus(Member{Online: false}, now); st != HealthDown {
		t.Fatalf("offline status = %q; want %q", st, HealthDown)
	}
}

func TestMigration15HealthAndUsageAggregation(t *testing.T) {
	st := openTestStore(t)
	st.SetCooldownPolicy(2, 60)
	ctx := context.Background()
	now := int64(1_000_000)

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Telemetry Group",
		TurnMode: "auto_round_robin",
		MaxTurns: 10,
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Planner"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	d := detail(t, st, gid, now)
	if d.Usage != nil {
		t.Fatalf("expected nil GroupDetail.Usage before any usage report, got %+v", d.Usage)
	}
	tok1 := tokenOf(d, "bot_1")
	tok2 := tokenOf(d, "bot_2")

	// Touch both bots so both are online.
	for _, tok := range []string{tok1, tok2} {
		if _, err := st.GetRoomState(ctx, tok, now); err != nil {
			t.Fatal(err)
		}
	}

	// Negative usage must fail validation cleanly.
	neg := int64(-1)
	if _, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "bad", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &neg},
	}, now+50); !errors.Is(err, ErrValidation) {
		t.Fatalf("negative tokens err = %v; want ErrValidation", err)
	}

	// Turn 1: bot_1 submits without usage -> backward compatible, no usage rows recorded.
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "turn 1 plain", ReplyUsageInput{}, now+40); err != nil || !ok {
		t.Fatalf("turn 1 submit = %v, %v", ok, err)
	}
	d = detail(t, st, gid, now+40)
	if d.Usage != nil {
		t.Fatalf("expected nil Usage after plain reply without usage, got %+v", d.Usage)
	}

	// Stale submit with usage must return accepted=false and NOT record usage.
	pStale, cStale := int64(999), int64(999)
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok1, 1, "dup", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &pStale, CompletionTokens: &cStale},
	}, now+45); err != nil || ok {
		t.Fatalf("stale submit = %v, %v; want false, nil", ok, err)
	}

	// Turn 2: bot_2 submits with explicit tokens + confirmed USD cost.
	p2, comp2 := int64(120), int64(30)
	cost2 := int64(4500)
	usd := "USD"
	basis := "usage"
	conf := true
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok2, 2, "turn 2 metered", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &p2, CompletionTokens: &comp2},
		Cost:   &UsageCost{CostMicros: &cost2, Currency: &usd, CostBasis: &basis, CostConfirmed: &conf},
	}, now+100); err != nil || !ok {
		t.Fatalf("turn 2 submit = %v, %v", ok, err)
	}

	// Simulate skip/failure on bot_1 (timeout 1 -> degraded).
	if err := st.ProcessExpiredTurn(ctx, gid, now+95_000, 90_000); err != nil {
		t.Fatalf("ProcessExpiredTurn: %v", err)
	}

	// Record a managed agent reply/usage directly via SubmitManagedAgentReply on an enabled managed member.
	conn, err := st.CreateConnection(ctx, LLMConnectionInput{
		Provider: "deepseek", Label: "main", APIKey: testAPIKey,
	}, now+95_050)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if _, err := st.CreateManagedAgent(ctx, gid,
		MemberInput{Name: "ManagedBot", RoleTitle: "Analyst", AccentColor: "#10B981"},
		ManagedAgentInput{ConnectionID: conn.ID, Model: "deepseek-chat", Enabled: true},
		now+95_100); err != nil {
		t.Fatalf("CreateManagedAgent: %v", err)
	}
	// Turn is currently on bot_2 after bot_1 skipped; answer turn 3 on bot_2 so turn 4 lands on bot_3.
	if _, err := st.GetRoomState(ctx, tok2, now+95_200); err != nil {
		t.Fatal(err)
	}
	p3, comp3 := int64(200), int64(50)
	if ok, _, _, err := st.SubmitBotReplyWithUsage(ctx, tok2, 3, "turn 3 metered", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &p3, CompletionTokens: &comp3},
	}, now+95_300); err != nil || !ok {
		t.Fatalf("turn 3 submit = %v, %v", ok, err)
	}
	gAfter, err := st.GetGroupDetail(ctx, gid, now+95_300)
	if err != nil {
		t.Fatal(err)
	}
	if gAfter.Group.CurrentTurnBotID != nil && *gAfter.Group.CurrentTurnBotID == "bot_3" {
		mRun, _, err := st.EnsureAgentRun(ctx, gid, "bot_3", now+95_310)
		if err != nil {
			t.Fatalf("EnsureAgentRun: %v", err)
		}
		if started, err := st.StartAgentRun(ctx, mRun.ID, AgentRunStart{}, now+95_320); err != nil || !started {
			t.Fatalf("StartAgentRun = %v, %v", started, err)
		}
		mp, mc, mCost := int64(80), int64(20), int64(1500)
		ok, err := st.SubmitManagedAgentReply(ctx, mRun.ID, gAfter.Group.TurnSeq, "managed turn", AgentUsage{
			PromptTokens:     &mp,
			CompletionTokens: &mc,
			CostMicros:       &mCost,
		}, now+95_400)
		if err != nil || !ok {
			t.Fatalf("SubmitManagedAgentReply = %v, %v", ok, err)
		}
	}

	report, err := st.GetGroupHealth(ctx, gid, now+95_450)
	if err != nil {
		t.Fatalf("GetGroupHealth: %v", err)
	}
	if report.Usage == nil || !report.Usage.HasTokenUsage || !report.Usage.HasCostUsage {
		t.Fatalf("unexpected group usage = %+v", report.Usage)
	}
	// Total tokens = (120+30) + (200+50) + optional managed (80+20)
	if report.Usage.TotalTokens < 400 {
		t.Fatalf("TotalTokens = %d; want >= 400", report.Usage.TotalTokens)
	}
	if report.Usage.CostMicros < 4500 || report.Usage.Currency != "USD" {
		t.Fatalf("CostMicros = %d Currency = %q", report.Usage.CostMicros, report.Usage.Currency)
	}

	var alphaHealth, betaHealth *MemberHealthView
	for i := range report.Members {
		switch report.Members[i].BotID {
		case "bot_1":
			alphaHealth = &report.Members[i]
		case "bot_2":
			betaHealth = &report.Members[i]
		}
	}
	if alphaHealth == nil || betaHealth == nil {
		t.Fatalf("missing alpha/beta health views: %+v", report.Members)
	}
	if alphaHealth.SkipCount != 1 || alphaHealth.ConsecutiveFailures != 1 || alphaHealth.HealthStatus != HealthDegraded {
		t.Fatalf("alpha health = %+v; want skipCount=1, failures=1, degraded", *alphaHealth)
	}
	if betaHealth.ResponseCount != 2 || betaHealth.P95LatencyMs <= 0 || betaHealth.LastActivityAt == 0 {
		t.Fatalf("beta health = %+v; want count=2, p95>0, lastActivityAt>0", *betaHealth)
	}

	// Reopening database preserves migration 15 cleanly.
	dbPath := filepath.Join(t.TempDir(), "reopen.db")
	st1, err := Open(dbPath, testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = st1.Close()
	st2, err := Open(dbPath, testEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if snap, err := st2.CollectPrometheusMetrics(ctx, now); err != nil || snap == nil {
		t.Fatalf("CollectPrometheusMetrics after reopen = %v", err)
	}
}
