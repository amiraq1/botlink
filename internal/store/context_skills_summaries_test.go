package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSharedContextSkillsAndSummariesValidationAndPersistence(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(10_000)

	gid, err := st.CreateGroup(ctx, CreateGroupInput{
		Name:     "Context & Summaries Group",
		Topic:    "Architecture Decisions",
		TurnMode: "auto_round_robin",
		MaxTurns: 8,
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Architect"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	d := detail(t, st, gid, now)
	tok1 := tokenOf(d, "bot_1")

	// Empty defaults: RoomState JSON MUST omit sharedContext, skills, summaries completely.
	rsEmpty, err := st.GetRoomState(ctx, tok1, now+10)
	if err != nil || rsEmpty == nil {
		t.Fatalf("GetRoomState empty: %v", err)
	}
	rawEmpty, err := json.Marshal(rsEmpty)
	if err != nil {
		t.Fatal(err)
	}
	var emptyObj map[string]any
	if err := json.Unmarshal(rawEmpty, &emptyObj); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"sharedContext", "skills", "summaries"} {
		if _, exists := emptyObj[k]; exists {
			t.Fatalf("expected empty RoomState JSON to omit %q, got %s", k, string(rawEmpty))
		}
	}

	// Enforce MaxSharedContextRunes boundary (4000 allowed, 4001 rejected with ErrValidation).
	tooLongCtx := strings.Repeat("س", MaxSharedContextRunes+1)
	if err := st.SetSharedContext(ctx, gid, tooLongCtx, now+20); !errors.Is(err, ErrValidation) {
		t.Fatalf("SetSharedContext overflow err = %v; want ErrValidation", err)
	}
	validCtx := strings.Repeat("أ", MaxSharedContextRunes)
	if err := st.SetSharedContext(ctx, gid, validCtx, now+30); err != nil {
		t.Fatalf("SetSharedContext max valid failed: %v", err)
	}
	if err := st.SetSharedContext(ctx, gid, "Use SQLite WAL and deterministic turn sequencing.", now+40); err != nil {
		t.Fatalf("SetSharedContext concise failed: %v", err)
	}

	// Enforce skill name/content validation and MaxGroupSkills cap.
	if _, err := st.UpsertGroupSkill(ctx, gid, "", "body", now+50); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty skill name = %v; want ErrValidation", err)
	}
	if _, err := st.UpsertGroupSkill(ctx, gid, strings.Repeat("n", MaxSkillNameRunes+1), "body", now+50); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized skill name = %v; want ErrValidation", err)
	}
	if _, err := st.UpsertGroupSkill(ctx, gid, "ValidName", strings.Repeat("c", MaxSkillContentRunes+1), now+50); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized skill content = %v; want ErrValidation", err)
	}

	var firstSkillID int64
	for i := 1; i <= MaxGroupSkills; i++ {
		sk, err := st.UpsertGroupSkill(ctx, gid, "Skill_"+string(rune('A'+i-1)), "Instruction "+string(rune('A'+i-1)), now+int64(60+i))
		if err != nil {
			t.Fatalf("UpsertGroupSkill %d: %v", i, err)
		}
		if i == 1 {
			firstSkillID = sk.ID
		}
	}
	// Updating existing skill by name works even when at cap.
	if sk, err := st.UpsertGroupSkill(ctx, gid, "Skill_A", "Updated instruction A", now+80); err != nil || sk.Content != "Updated instruction A" {
		t.Fatalf("update existing skill at cap = (%+v, %v)", sk, err)
	}
	// Adding an 11th distinct skill fails with ErrValidation.
	if _, err := st.UpsertGroupSkill(ctx, gid, "Skill_Overflow", "too many", now+85); !errors.Is(err, ErrValidation) {
		t.Fatalf("11th skill err = %v; want ErrValidation", err)
	}
	if err := st.DeleteGroupSkill(ctx, gid, firstSkillID, now+90); err != nil {
		t.Fatalf("DeleteGroupSkill: %v", err)
	}

	// Enforce summary validation and numbered sequence (summary_seq = 1, 2).
	if _, err := st.ApproveRoundSummary(ctx, gid, "   ", nil, now+100); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty summary err = %v; want ErrValidation", err)
	}
	if _, err := st.ApproveRoundSummary(ctx, gid, strings.Repeat("م", MaxSummaryRunes+1), nil, now+100); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized summary err = %v; want ErrValidation", err)
	}
	s1, err := st.ApproveRoundSummary(ctx, gid, "Decision 1: Use SQLite WAL.", nil, now+110)
	if err != nil || s1.SummarySeq != 1 || s1.TurnSeq != 1 {
		t.Fatalf("ApproveRoundSummary 1 = (%+v, %v)", s1, err)
	}
	turnTwo := int64(2)
	s2, err := st.ApproveRoundSummary(ctx, gid, "Decision 2: Strict ETag caching.", &turnTwo, now+120)
	if err != nil || s2.SummarySeq != 2 || s2.TurnSeq != 2 {
		t.Fatalf("ApproveRoundSummary 2 = (%+v, %v)", s2, err)
	}

	// Verify both GetGroupDetail and GetRoomState reflect sharedContext, skills, and numbered summaries.
	dAfter := detail(t, st, gid, now+130)
	if dAfter.Group.SharedContext != "Use SQLite WAL and deterministic turn sequencing." {
		t.Fatalf("detail SharedContext = %q", dAfter.Group.SharedContext)
	}
	if len(dAfter.Skills) != MaxGroupSkills-1 {
		t.Fatalf("detail skills len = %d; want %d", len(dAfter.Skills), MaxGroupSkills-1)
	}
	if len(dAfter.Summaries) != 2 || dAfter.Summaries[1].SummarySeq != 2 {
		t.Fatalf("detail summaries = %+v", dAfter.Summaries)
	}

	rsFull, err := st.GetRoomState(ctx, tok1, now+140)
	if err != nil || rsFull == nil {
		t.Fatal(err)
	}
	if rsFull.SharedContext != "Use SQLite WAL and deterministic turn sequencing." ||
		len(rsFull.Skills) != MaxGroupSkills-1 ||
		len(rsFull.Summaries) != 2 {
		t.Fatalf("GetRoomState full = %+v", rsFull)
	}
}
