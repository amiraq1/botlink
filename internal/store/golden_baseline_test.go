package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestGoldenBaseline runs ten fixed synthetic scenarios and prints the three
// reference metrics used to compare Sprint 1 against the previous behaviour.
// It is intentionally deterministic: every group is created in-process with
// mock members only, so no network or provider is required.
func TestGoldenBaseline(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()

	type scenario struct {
		name string
		ar   bool
		run  func(groupID int64)
	}
	scenarios := []scenario{
		{"auto round robin completion", false, func(gid int64) {
			// Let mock members reply once, then stop to close the run.
			_, _ = st.ProcessDueGroup(ctx, gid, now+1000, 0)
			_ = st.StopGroup(ctx, gid, now+2000)
		}},
		{"auto round robin directed", true, func(gid int64) {
			_ = st.SendLeaderMessage(ctx, gid, "@bot_2 مرحبا", now+100)
			_, _ = st.ProcessDueGroup(ctx, gid, now+2000, 0)
			_ = st.StopGroup(ctx, gid, now+3000)
		}},
		{"leader round", false, func(gid int64) {
			_ = st.SendLeaderMessage(ctx, gid, "ابدأ", now+100)
			_ = st.StopGroup(ctx, gid, now+2000)
		}},
		{"review approval", true, func(gid int64) {
			_ = st.SendLeaderMessage(ctx, gid, "راجع", now+100)
			_, _ = st.ProcessDueGroup(ctx, gid, now+2000, 0)
			_ = st.StopGroup(ctx, gid, now+3000)
		}},
		{"parallel round", false, func(gid int64) {
			_, _ = st.ProcessDueGroup(ctx, gid, now+1000, 0)
			_ = st.StopGroup(ctx, gid, now+2000)
		}},
		{"timeout skip", false, func(gid int64) {
			_ = st.ProcessExpiredTurn(ctx, gid, now+100000, 1)
			_ = st.StopGroup(ctx, gid, now+200000)
		}},
		{"all timeouts pause", true, func(gid int64) {
			for i := 0; i < 4; i++ {
				_ = st.ProcessExpiredTurn(ctx, gid, now+int64(i+1)*100000, 1)
			}
		}},
		{"budget exceeded", false, func(gid int64) {
			_ = st.SetGroupBudget(ctx, gid, 1, now+100)
			_, _ = st.ProcessDueGroup(ctx, gid, now+2000, 0)
		}},
		{"human stopped", false, func(gid int64) {
			_ = st.StopGroup(ctx, gid, now+100)
		}},
		{"arabic group", true, func(gid int64) {
			_ = st.StopGroup(ctx, gid, now+100)
		}},
	}

	groupIDs := make([]int64, 0, len(scenarios))
	for i, sc := range scenarios {
		mode := "auto_round_robin"
		switch i {
		case 2:
			mode = "leader_round"
		case 3:
			mode = "review"
		case 4:
			mode = "parallel"
		}
		name := "Golden " + sc.name
		if sc.ar {
			name = "مجموعة ذهبية " + sc.name
		}
		gid, err := st.CreateGroup(ctx, CreateGroupInput{
			Name:     name,
			TurnMode: mode,
			MaxTurns: 4,
			Members: []MemberInput{
				{Name: "bot one", IsMock: true},
				{Name: "bot two", IsMock: true},
			},
		}, now)
		if err != nil {
			t.Fatalf("create group %d: %v", i, err)
		}
		groupIDs = append(groupIDs, gid)
		sc.run(gid)
	}

	// Compute the three reference metrics.
	totalRuns := 0
	missingReason := 0
	pausedTimeoutGroups := 0
	var repSum float64
	var repCount int
	for _, gid := range groupIDs {
		g, err := st.GetGroupDetail(ctx, gid, now+1000000)
		if err != nil {
			continue
		}
		if g.Group.Status == "paused" {
			pausedTimeoutGroups++
		}
		runs, _ := st.ListRuns(ctx, gid, 100)
		for _, r := range runs {
			totalRuns++
			if r.Status == RunStatusEnded && r.EndReason == "" {
				missingReason++
			}
			turns, _ := st.ListTurns(ctx, r.ID, 1000)
			for _, tr := range turns {
				if tr.RepetitionScore > 0 {
					repSum += tr.RepetitionScore
					repCount++
				}
			}
		}
	}
	missingRatio := 0.0
	if totalRuns > 0 {
		missingRatio = float64(missingReason) / float64(totalRuns)
	}
	avgRep := 0.0
	if repCount > 0 {
		avgRep = repSum / float64(repCount)
	}
	timeoutRatio := 0.0
	if len(groupIDs) > 0 {
		timeoutRatio = float64(pausedTimeoutGroups) / float64(len(groupIDs))
	}
	t.Logf("GOLDEN_BASELINE totalRuns=%d missingReason=%d missingRatio=%.4f avgRepetition=%.4f timeoutGroups=%d timeoutRatio=%.4f",
		totalRuns, missingReason, missingRatio, avgRep, pausedTimeoutGroups, timeoutRatio)
	fmt.Printf("GOLDEN_BASELINE totalRuns=%d missingReason=%d missingRatio=%.4f avgRepetition=%.4f timeoutGroups=%d timeoutRatio=%.4f\n",
		totalRuns, missingReason, missingRatio, avgRep, pausedTimeoutGroups, timeoutRatio)
}
