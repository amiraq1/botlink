package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	botlink "github.com/amiraq1/botlink/sdk/go"
)

func TestAdminContextSkillsAndSummariesValidationAndTurnInjection(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	cookie := login(t, srv)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Context Skills Team",
		Topic:    "Release Architecture",
		TurnMode: "auto_round_robin",
		MaxTurns: 4,
		Members: []store.MemberInput{
			{Name: "Planner", RoleTitle: "Architect"},
			{Name: "Reviewer", RoleTitle: "Critic"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	detail, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := detail.Members[0].AgentToken
	tok2 := detail.Members[1].AgentToken

	// 1. Auth required on admin context/skills/summaries endpoints.
	if rec := doReq(t, srv, "PUT", "/api/admin/groups/"+itoa(gid)+"/shared-context", map[string]string{"sharedContext": "x"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth shared-context = %d; want 401", rec.Code)
	}

	// 2. Empty defaults validate against room-state.schema.json and omit optional fields.
	recEmpty := doReq(t, srv, "GET", "/api/room/"+tok1, nil)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("initial room = %d", recEmpty.Code)
	}
	emptyDoc := decodeJSONValue(t, recEmpty.Body.Bytes())
	if err := reg.validateSchema("schemas/room-state.schema.json", reg.docs["schemas/room-state.schema.json"], emptyDoc, "$"); err != nil {
		t.Fatalf("empty room schema error: %v", err)
	}
	etagBefore := recEmpty.Header().Get("ETag")

	// 3. Size cap violations must return HTTP 400.
	if rec := doReq(t, srv, "PUT", "/api/admin/groups/"+itoa(gid)+"/shared-context",
		map[string]string{"sharedContext": strings.Repeat("x", store.MaxSharedContextRunes+1)}, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized shared-context = %d; want 400", rec.Code)
	}
	if rec := doReq(t, srv, "POST", "/api/admin/groups/"+itoa(gid)+"/skills",
		map[string]string{"name": "Security", "content": strings.Repeat("y", store.MaxSkillContentRunes+1)}, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized skill = %d; want 400", rec.Code)
	}
	if rec := doReq(t, srv, "POST", "/api/admin/groups/"+itoa(gid)+"/summaries",
		map[string]string{"content": strings.Repeat("z", store.MaxSummaryRunes+1)}, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized summary = %d; want 400", rec.Code)
	}

	// 4. Configure valid sharedContext and skill -> ETag invalidates and RoomState validates against schema.
	if rec := doReq(t, srv, "PUT", "/api/admin/groups/"+itoa(gid)+"/shared-context",
		map[string]string{"sharedContext": "Strict constraint: zero external runtime dependencies."}, cookie); rec.Code != http.StatusOK {
		t.Fatalf("valid shared-context = %d (%s)", rec.Code, rec.Body.String())
	}
	skRec := doReq(t, srv, "POST", "/api/admin/groups/"+itoa(gid)+"/skills",
		map[string]string{"name": "Go Concurrency", "content": "Always guard shared state with SQLite transactions or mutexes."}, cookie)
	if skRec.Code != http.StatusOK {
		t.Fatalf("upsert skill = %d (%s)", skRec.Code, skRec.Body.String())
	}

	reqAfter := httptest.NewRequest(http.MethodGet, "/api/room/"+tok1, nil)
	reqAfter.Header.Set("If-None-Match", etagBefore)
	recAfter := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAfter, reqAfter)
	if recAfter.Code != http.StatusOK {
		t.Fatalf("expected 200 after context/skill change, got %d", recAfter.Code)
	}
	configuredDoc := decodeJSONValue(t, recAfter.Body.Bytes())
	if err := reg.validateSchema("schemas/room-state.schema.json", reg.docs["schemas/room-state.schema.json"], configuredDoc, "$"); err != nil {
		t.Fatalf("configured room schema error: %v", err)
	}

	// 5. Turn 1 via SDK bot_1 confirms sharedContext + skill injected; admin approves Round 1 summary;
	// Turn 2 via SDK bot_2 immediately sees approved summary #1 in tc.PromptContext()!
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		bot1Ctx        string
		bot2Ctx        string
		turn1Done      = make(chan struct{})
		summaryDone    = make(chan struct{})
		closeTurn1Once sync.Once
	)

	errCh := make(chan error, 2)
	go func() {
		errCh <- botlink.Run(ctx, ts.URL, tok1, func(_ context.Context, tc *botlink.TurnContext) (string, error) {
			if tc.State.TurnSeq == 1 {
				mu.Lock()
				bot1Ctx = tc.PromptContext()
				mu.Unlock()
				closeTurn1Once.Do(func() { close(turn1Done) })
				return "Proposal: keep stdlib SDK.", nil
			}
			// Wait until admin approves Turn 1 summary so Turn 3 sees it too if reached.
			<-summaryDone
			return "Ack approved summary.", nil
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(150*time.Millisecond))
	}()

	select {
	case <-turn1Done:
	case <-ctx.Done():
		t.Fatal("timed out waiting for bot_1 Turn 1")
	}

	// Approve Round 1 summary while bot_2 waits for summaryDone before reading/returning Turn 2.
	sumRec := doReq(t, srv, "POST", "/api/admin/groups/"+itoa(gid)+"/summaries",
		map[string]any{"content": "Approved Turn 1 Decision: Stdlib-only SDK with strict schema.", "turnSeq": 1}, cookie)
	if sumRec.Code != http.StatusCreated {
		t.Fatalf("approve summary = %d (%s)", sumRec.Code, sumRec.Body.String())
	}
	close(summaryDone)

	go func() {
		<-summaryDone
		errCh <- botlink.Run(ctx, ts.URL, tok2, func(_ context.Context, tc *botlink.TurnContext) (string, error) {
			mu.Lock()
			if bot2Ctx == "" {
				bot2Ctx = tc.PromptContext()
			}
			mu.Unlock()
			return "Verified against approved decision.", nil
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(150*time.Millisecond))
	}()

	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("botlink.Run[%d] error: %v", i, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(bot1Ctx, "Strict constraint: zero external runtime dependencies.") ||
		!strings.Contains(bot1Ctx, "Go Concurrency") {
		t.Fatalf("bot_1 PromptContext missing sharedContext/skills:\n%s", bot1Ctx)
	}
	if !strings.Contains(bot2Ctx, "Approved Turn 1 Decision: Stdlib-only SDK with strict schema.") ||
		!strings.Contains(bot2Ctx, "#1 (Turn 1)") {
		t.Fatalf("bot_2 PromptContext missing approved summary #1:\n%s", bot2Ctx)
	}

	// 6. Test DELETE skill endpoint removes skill cleanly and returns 404 for unknown skillId.
	var createdSk store.GroupSkill
	if err := json.Unmarshal(skRec.Body.Bytes(), &createdSk); err != nil {
		t.Fatal(err)
	}
	if delRec := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(gid)+"/skills/"+itoa(createdSk.ID), nil, cookie); delRec.Code != http.StatusOK {
		t.Fatalf("delete skill = %d", delRec.Code)
	}
	if delAgain := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(gid)+"/skills/"+itoa(createdSk.ID), nil, cookie); delAgain.Code != http.StatusNotFound {
		t.Fatalf("delete missing skill = %d; want 404", delAgain.Code)
	}
}
