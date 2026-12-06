package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

func TestDeleteGroupLifecycleAndIsolation(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	ctx := context.Background()
	now := time.Now().UnixMilli()

	g1, err := st.CreateGroup(ctx, store.CreateGroupInput{
		Name:     "Group One",
		Topic:    "Delete target",
		TurnMode: "auto_round_robin",
		MaxTurns: 10,
		Members: []store.MemberInput{
			{Name: "Alpha", AccentColor: "#3B82F6"},
			{Name: "Beta", AccentColor: "#A855F7"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup g1: %v", err)
	}
	g2, err := st.CreateGroup(ctx, store.CreateGroupInput{
		Name:     "Group Two",
		Topic:    "Keep intact",
		TurnMode: "auto_round_robin",
		MaxTurns: 10,
		Members: []store.MemberInput{
			{Name: "Gamma", AccentColor: "#10B981"},
			{Name: "Delta", AccentColor: "#F59E0B"},
		},
	}, now+1)
	if err != nil {
		t.Fatalf("CreateGroup g2: %v", err)
	}

	if err := st.SendLeaderMessage(ctx, g1, "Hello G1", now+2); err != nil {
		t.Fatalf("SendLeaderMessage g1: %v", err)
	}
	if err := st.SendLeaderMessage(ctx, g2, "Hello G2", now+2); err != nil {
		t.Fatalf("SendLeaderMessage g2: %v", err)
	}

	// Capture g1 member token before deletion to verify public room isolation later.
	cookie := login(t, srv)
	getRec := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(g1), nil, cookie)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET g1 = %d %s", getRec.Code, getRec.Body.String())
	}
	var detail1 store.GroupDetail
	if err := json.Unmarshal(getRec.Body.Bytes(), &detail1); err != nil {
		t.Fatalf("decode g1 detail: %v", err)
	}
	if detail1.MessageCount != 1 {
		t.Fatalf("detail1.MessageCount = %d; want 1", detail1.MessageCount)
	}
	tok1 := detail1.Members[0].AgentToken
	if ok, err := st.SubmitBotReply(ctx, tok1, 1, "Bot reply G1", now+3); err != nil || !ok {
		t.Fatalf("SubmitBotReply g1 = %v, %v", ok, err)
	}

	// Unauthenticated DELETE is rejected and does not delete the group.
	if rec := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(g1), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated DELETE = %d; want 401", rec.Code)
	}
	// Invalid ID returns 400.
	if rec := doReq(t, srv, "DELETE", "/api/admin/groups/notanumber", nil, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid id DELETE = %d; want 400", rec.Code)
	}
	// Non-existent group returns 404.
	if rec := doReq(t, srv, "DELETE", "/api/admin/groups/999999", nil, cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id DELETE = %d; want 404", rec.Code)
	}

	// Verify list includes messageCount for both groups before delete.
	listBefore := doReq(t, srv, "GET", "/api/admin/groups", nil, cookie)
	if listBefore.Code != http.StatusOK {
		t.Fatalf("GET groups before = %d", listBefore.Code)
	}
	var summariesBefore []store.GroupSummary
	if err := json.Unmarshal(listBefore.Body.Bytes(), &summariesBefore); err != nil {
		t.Fatalf("decode listBefore: %v", err)
	}
	if len(summariesBefore) != 2 {
		t.Fatalf("len(summariesBefore) = %d; want 2", len(summariesBefore))
	}

	// Delete g1 -> 200 {"ok": true}.
	delRec := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(g1), nil, cookie)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE g1 = %d (%s); want 200", delRec.Code, delRec.Body.String())
	}
	var delResp map[string]any
	if err := json.Unmarshal(delRec.Body.Bytes(), &delResp); err != nil || delResp["ok"] != true {
		t.Fatalf("DELETE response = %s; want {ok:true}", delRec.Body.String())
	}

	// Repeated DELETE -> 404; GET detail -> 404.
	if rec := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(g1), nil, cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted g1 = %d; want 404", rec.Code)
	}
	if rec := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(g1), nil, cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE g1 = %d; want 404", rec.Code)
	}

	// Groups list contains only g2; g2 members and messages are untouched.
	listAfter := doReq(t, srv, "GET", "/api/admin/groups", nil, cookie)
	if listAfter.Code != http.StatusOK {
		t.Fatalf("GET groups after = %d", listAfter.Code)
	}
	var summariesAfter []store.GroupSummary
	if err := json.Unmarshal(listAfter.Body.Bytes(), &summariesAfter); err != nil {
		t.Fatalf("decode listAfter: %v", err)
	}
	if len(summariesAfter) != 1 || summariesAfter[0].ID != g2 {
		t.Fatalf("summariesAfter = %+v; want only group %d", summariesAfter, g2)
	}
	get2 := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(g2), nil, cookie)
	if get2.Code != http.StatusOK {
		t.Fatalf("GET g2 after g1 delete = %d", get2.Code)
	}
	var detail2 store.GroupDetail
	if err := json.Unmarshal(get2.Body.Bytes(), &detail2); err != nil {
		t.Fatalf("decode g2 detail: %v", err)
	}
	if len(detail2.Members) != 2 || len(detail2.Messages) != 1 || detail2.Messages[0].Content != "Hello G2" {
		t.Fatalf("g2 modified after g1 delete: %+v", detail2)
	}

	// Public agent room endpoints for deleted group's token leak nothing and fail closed.
	roomRec := doReq(t, srv, "GET", "/api/room/"+tok1, nil)
	if roomRec.Code != http.StatusOK || strings.TrimSpace(roomRec.Body.String()) != "null" {
		t.Fatalf("GET /api/room/{deletedToken} = %d %q; want 200 null", roomRec.Code, roomRec.Body.String())
	}
	if eventsRec := doReq(t, srv, "GET", "/api/room/"+tok1+"/events", nil); eventsRec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/room/{deletedToken}/events = %d; want 404", eventsRec.Code)
	}
	if replyRec := doReq(t, srv, "POST", "/api/room/"+tok1+"/reply", map[string]any{
		"expectedTurnSeq": 2,
		"content":         "late reply",
	}); replyRec.Code != http.StatusNotFound {
		t.Fatalf("POST /api/room/{deletedToken}/reply = %d; want 404", replyRec.Code)
	}
}

func TestDeleteActiveGroupCancelsInFlightRunAndScheduling(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	now := time.Now().UnixMilli()
	gid, ag, _ := testManagedGroup(t, st, now, 0)
	advanceServerToManaged(t, st, gid, ag.BotID, now)

	// Custom transport that notifies both request entry and context cancellation.
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	calls := 0
	srv.agentRunner.SetTransport(fakeRT(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			close(entered)
		}
		<-r.Context().Done()
		close(cancelled)
		return nil, r.Context().Err()
	}))

	srv.agentRunner.Tick(context.Background())
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("runner never started provider call")
	}
	waitServerRunStatus(t, st, gid, store.AgentRunRunning)

	cookie := login(t, srv)
	rec := doReq(t, srv, "DELETE", "/api/admin/groups/"+itoa(gid), nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE active group = %d (%s); want 200", rec.Code, rec.Body.String())
	}

	// In-flight provider HTTP request must be cancelled promptly.
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight managed agent request was not cancelled on group delete")
	}

	// No runnable managed assignments or running turn schedules remain.
	assignments, err := st.RunnableManagedAssignments(context.Background())
	if err != nil {
		t.Fatalf("RunnableManagedAssignments: %v", err)
	}
	if len(assignments) != 0 {
		t.Fatalf("remaining RunnableManagedAssignments = %+v; want 0", assignments)
	}
	runningIDs, err := st.RunningGroupIDs(context.Background())
	if err != nil {
		t.Fatalf("RunningGroupIDs: %v", err)
	}
	if len(runningIDs) != 0 {
		t.Fatalf("remaining RunningGroupIDs = %v; want 0", runningIDs)
	}

	// Subsequent runner tick must not schedule anything for the deleted group.
	srv.agentRunner.Tick(context.Background())
	time.Sleep(30 * time.Millisecond)
	if calls != 1 {
		t.Fatalf("provider calls after delete = %d; want 1", calls)
	}
}
