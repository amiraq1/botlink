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

// TestIntegrationReviewFlowThreeBots proves a 3-bot code review cycle
// (Writer -> Reviewer -> Approver -> Writer revision -> Reviewer LGTM -> Approver APPROVED)
// completes automatically in "review" mode without manual intervention, and verifies
// live rolePrompt editing + Protocol v1 contract compliance.
func TestIntegrationReviewFlowThreeBots(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	cookie := login(t, srv)
	now := time.Now().UnixMilli()

	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Code Review Flow",
		Topic:    "Validate Go pointer nil check",
		TurnMode: "review",
		MaxTurns: 12,
		Members: []store.MemberInput{
			{Name: "Writer", RoleTitle: "Author", RolePrompt: "Draft Go code cleanly."},
			{Name: "Reviewer", RoleTitle: "Critic", RolePrompt: "Check nil safety and edge cases."},
			{Name: "Approver", RoleTitle: "Maintainer", RolePrompt: "Reply APPROVED only after Reviewer LGTM."},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	detail, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	tokens := map[string]string{}
	for _, m := range detail.Members {
		tokens[m.BotID] = m.AgentToken
	}

	// Verify admin live rolePrompt update endpoint invalidates ETag and reflects in RoomState.
	rec1 := doReq(t, srv, "GET", "/api/room/"+tokens["bot_1"], nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("initial room = %d", rec1.Code)
	}
	etag1 := rec1.Header().Get("ETag")

	editRec := doReq(t, srv, "POST", "/api/admin/groups/"+itoa(gid)+"/members/bot_1/role-prompt",
		map[string]string{"rolePrompt": "Draft Go code cleanly and handle nil pointers."}, cookie)
	if editRec.Code != http.StatusOK {
		t.Fatalf("set role-prompt = %d (%s)", editRec.Code, editRec.Body.String())
	}

	req2 := httptest.NewRequest("GET", "/api/room/"+tokens["bot_1"], nil)
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 after rolePrompt change, got %d", rec2.Code)
	}
	var updatedRoom store.RoomState
	if err := json.Unmarshal(rec2.Body.Bytes(), &updatedRoom); err != nil {
		t.Fatal(err)
	}
	if updatedRoom.RolePrompt != "Draft Go code cleanly and handle nil pointers." {
		t.Fatalf("updated RolePrompt = %q", updatedRoom.RolePrompt)
	}

	// Run 3 autonomous bots concurrently over Protocol v1 against the live server.
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 3)

	// Bot 1: Writer — submits initial draft without nil guard, then revises after feedback.
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_1"], func(ctx context.Context, tc *botlink.TurnContext) (string, error) {
			if tc.State.RolePrompt == "" {
				return "", nil
			}
			if tc.State.TurnSeq == 1 {
				return "Draft v1: func Deref(p *int) int { return *p }", nil
			}
			return "Draft v2: func Deref(p *int) int { if p == nil { return 0 }; return *p }", nil
		}, botlink.WithPollInterval(40*time.Millisecond), botlink.WithSafetyPollInterval(200*time.Millisecond))
		if err != nil {
			errCh <- err
		}
	}()

	// Bot 2: Reviewer — requests nil check on v1, approves v2 with LGTM.
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_2"], func(ctx context.Context, tc *botlink.TurnContext) (string, error) {
			last := tc.State.Messages[len(tc.State.Messages)-1].Content
			if strings.Contains(last, "if p == nil") {
				return "LGTM: nil guard is properly handled in Draft v2.", nil
			}
			return "CHANGES_REQUESTED: Deref panics when p is nil.", nil
		}, botlink.WithPollInterval(40*time.Millisecond), botlink.WithSafetyPollInterval(200*time.Millisecond))
		if err != nil {
			errCh <- err
		}
	}()

	// Bot 3: Approver — defers when Reviewer requested changes, approves once Reviewer says LGTM.
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_3"], func(ctx context.Context, tc *botlink.TurnContext) (string, error) {
			last := tc.State.Messages[len(tc.State.Messages)-1].Content
			if strings.Contains(last, "LGTM") {
				return "APPROVED", nil
			}
			return "CHANGES_REQUESTED: returning to Writer for revision.", nil
		}, botlink.WithPollInterval(40*time.Millisecond), botlink.WithSafetyPollInterval(200*time.Millisecond))
		if err != nil {
			errCh <- err
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("bot runner error: %v", err)
	}

	final, err := st.GetGroupDetail(context.Background(), gid, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("final GetGroupDetail: %v", err)
	}
	if final.Group.Status != "completed" {
		t.Fatalf("final status = %q; want completed", final.Group.Status)
	}
	if len(final.Messages) != 6 {
		t.Fatalf("messages = %d; want 6 (2 review rounds)", len(final.Messages))
	}
	wantSenders := []string{"bot_1", "bot_2", "bot_3", "bot_1", "bot_2", "bot_3"}
	for i, want := range wantSenders {
		if final.Messages[i].SenderBotID != want {
			t.Errorf("msg[%d] sender = %q; want %q", i, final.Messages[i].SenderBotID, want)
		}
	}
}
