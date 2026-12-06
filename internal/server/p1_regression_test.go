package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	"github.com/amiraq1/botlink/internal/tools"
)

// ---------------------------------------------------------------------------
// BL-LOGIC-009: the room ETag must change when a tool definition changes.
// ---------------------------------------------------------------------------

func TestRoomETagChangesWhenToolDefinitionChanges(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	token, _, _ := setupGroupWithTools(t, srv, st)

	get := func(ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/room/"+token, nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	first := get("")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" {
		t.Fatalf("first GET = %d, etag %q", first.Code, etag)
	}
	if again := get(etag); again.Code != http.StatusNotModified {
		t.Fatalf("unchanged state must answer 304, got %d", again.Code)
	}

	tool, err := st.GetToolByName(context.Background(), "calculate")
	if err != nil {
		t.Fatal(err)
	}
	edit := func(mutate func(in *store.ToolInput)) {
		t.Helper()
		in := store.ToolInput{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema,
			TimeoutMs: tool.TimeoutMs, Enabled: tool.Enabled, Kind: tool.Kind}
		mutate(&in)
		if err := st.UpdateTool(context.Background(), tool.ID, in, 5_000); err != nil {
			t.Fatalf("UpdateTool: %v", err)
		}
	}

	cases := []struct {
		name   string
		mutate func(in *store.ToolInput)
	}{
		{"description", func(in *store.ToolInput) { in.Description = "CHANGED DESCRIPTION" }},
		{"input schema", func(in *store.ToolInput) {
			in.InputSchema = json.RawMessage(`{"type":"object","properties":{"changed":{"type":"string"}}}`)
		}},
		{"timeout", func(in *store.ToolInput) { in.TimeoutMs = 7_000 }},
	}
	prev := etag
	for _, tc := range cases {
		edit(tc.mutate)
		rec := get(prev)
		if rec.Code != http.StatusOK {
			t.Fatalf("after editing the tool %s a conditional GET returned %d; want 200 with the new definition", tc.name, rec.Code)
		}
		next := rec.Header().Get("ETag")
		if next == "" || next == prev {
			t.Fatalf("editing the tool %s did not change the ETag (%q)", tc.name, next)
		}
		prev = next
	}
}

// ---------------------------------------------------------------------------
// BL-DATA-002: oversized usage values are refused with 400.
// ---------------------------------------------------------------------------

func TestRoomReplyRejectsOversizedUsage(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	token, _, _ := setupGroupWithTools(t, srv, st)

	post := func(body map[string]any) *httptest.ResponseRecorder {
		return doReq(t, srv, "POST", "/api/room/"+token+"/reply", body)
	}

	for name, body := range map[string]map[string]any{
		"tokens above the maximum": {"expectedTurnSeq": 1, "content": "hi", "tokens": map[string]any{"promptTokens": int64(9223372036854775807)}},
		"cost above the maximum":   {"expectedTurnSeq": 1, "content": "hi", "cost": map[string]any{"costMicros": int64(9223372036854775807)}},
		"negative tokens":          {"expectedTurnSeq": 1, "content": "hi", "tokens": map[string]any{"totalTokens": -1}},
	} {
		rec := post(body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, body = %s; want 400", name, rec.Code, rec.Body.String())
		}
	}

	// The refused attempts did not consume the turn: a sane reply still works.
	ok := post(map[string]any{"expectedTurnSeq": 1, "content": "hi",
		"tokens": map[string]any{"promptTokens": 12, "completionTokens": 8},
		"cost":   map[string]any{"costMicros": 40}})
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"accepted":true`) {
		t.Fatalf("valid reply after rejected ones = %d %s", ok.Code, ok.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Tool calls longer than the server WriteTimeout still deliver their result.
// ---------------------------------------------------------------------------

type slowTool struct{ delay time.Duration }

func (slowTool) Name() string            { return "slow_tool" }
func (slowTool) Description() string     { return "sleeps, then answers" }
func (slowTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t slowTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	select {
	case <-time.After(t.delay):
		return tools.Result{Text: `{"ok":true}`}, nil
	case <-ctx.Done():
		return tools.Result{}, ctx.Err()
	}
}

func TestToolCallResultSurvivesServerWriteTimeout(t *testing.T) {
	if err := tools.Register(slowTool{delay: 1500 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tools.Unregister("slow_tool") })

	srv, st := newTestServer(t, "secret123")
	token, groupID, _ := setupGroupWithTools(t, srv, st)
	slow, err := st.GetToolByName(context.Background(), "slow_tool")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", slow.ID, true, 3); err != nil {
		t.Fatal(err)
	}

	// A real listener whose WriteTimeout is shorter than the tool runtime, the same
	// shape as production (15 s WriteTimeout, tools up to 30 s).
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Config.WriteTimeout = time.Second
	ts.Start()
	defer ts.Close()

	payload, _ := json.Marshal(map[string]any{"expectedTurnSeq": 1, "tool": "slow_tool", "arguments": map[string]any{}, "callId": "slow-1"})
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Post(ts.URL+"/api/room/"+token+"/tool-call", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("tool call response was cut off by the server WriteTimeout: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"success"`) {
		t.Fatalf("tool call = %d %s", resp.StatusCode, body)
	}
}

// ---------------------------------------------------------------------------
// BL-SEC-001: admin login limiter.
// ---------------------------------------------------------------------------

func loginFrom(srv *Server, ip, rawBody string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(rawBody))
	req.RemoteAddr = ip + ":40000"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

const loginPassword = "correct-password-16-chars"

// Requests that never reach the password check must not use up the shared budget.
func TestLoginJunkRequestsDoNotLockOutAdmin(t *testing.T) {
	srv, _ := newTestServer(t, loginPassword)
	for i := 0; i < 40; i++ {
		if rec := loginFrom(srv, "192.0.2.10", "{"); rec.Code != http.StatusBadRequest {
			t.Fatalf("junk request %d: status %d; want 400", i, rec.Code)
		}
	}
	if rec := loginFrom(srv, "192.0.2.10", `{"password":"`+loginPassword+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("admin login from the same address after junk requests = %d; want 200", rec.Code)
	}
}

// Successful logins are refunded, so repeated admin logins never exhaust the budget.
func TestLoginSuccessDoesNotConsumeBudget(t *testing.T) {
	srv, _ := newTestServer(t, loginPassword)
	now := time.Now()
	for i := 0; i < loginAttemptLimit-1; i++ { // nine recorded failures from this address
		if !srv.loginAllowed("192.0.2.20", now) {
			t.Fatalf("reservation %d refused", i)
		}
	}
	for i := 0; i < 5; i++ {
		if rec := loginFrom(srv, "192.0.2.20", `{"password":"`+loginPassword+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("successful login %d = %d; want 200", i, rec.Code)
		}
	}
	srv.loginMu.Lock()
	got := len(srv.loginAttempt["192.0.2.20"])
	srv.loginMu.Unlock()
	if got != loginAttemptLimit-1 {
		t.Fatalf("recorded failures after successful logins = %d; want %d", got, loginAttemptLimit-1)
	}
}

// Ten wrong passwords from one address block that address (with Retry-After) but not others.
func TestLoginFailureBudgetIsPerClient(t *testing.T) {
	srv, _ := newTestServer(t, loginPassword)
	now := time.Now()
	for i := 0; i < loginAttemptLimit; i++ {
		if !srv.loginAllowed("192.0.2.30", now) {
			t.Fatalf("reservation %d refused", i)
		}
	}
	blocked := loginFrom(srv, "192.0.2.30", `{"password":"`+loginPassword+`"}`)
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" {
		t.Fatalf("exhausted client = %d, Retry-After %q; want 429 with Retry-After", blocked.Code, blocked.Header().Get("Retry-After"))
	}
	if other := loginFrom(srv, "192.0.2.31", `{"password":"`+loginPassword+`"}`); other.Code != http.StatusOK {
		t.Fatalf("a different client = %d; want 200", other.Code)
	}
}

// The failure delay no longer holds a global lock: the admin logs in at once
// while many wrong guesses from other clients are sleeping.
func TestAdminLoginSucceedsPromptlyDuringConcurrentFailedAttempts(t *testing.T) {
	srv, _ := newTestServer(t, loginPassword)

	var wg sync.WaitGroup
	const guesses = 20
	codes := make([]int, guesses)
	for i := 0; i < guesses; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = loginFrom(srv, fmt.Sprintf("198.51.100.%d", i+1), `{"password":"wrong"}`).Code
		}(i)
	}
	// Wait until every guess holds a reservation and is inside its delay.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.loginMu.Lock()
		n := len(srv.loginGlobal)
		srv.loginMu.Unlock()
		if n == guesses {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	start := time.Now()
	rec := loginFrom(srv, "203.0.113.200", `{"password":"`+loginPassword+`"}`)
	elapsed := time.Since(start)
	wg.Wait()

	if rec.Code != http.StatusOK {
		t.Fatalf("admin login during %d concurrent wrong guesses = %d; want 200", guesses, rec.Code)
	}
	if elapsed > 700*time.Millisecond {
		t.Fatalf("admin login took %v while guesses were sleeping; the failure delay must not block it", elapsed)
	}
	for i, c := range codes {
		if c != http.StatusUnauthorized {
			t.Fatalf("guess %d = %d; want 401", i, c)
		}
	}
}
