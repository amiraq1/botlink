package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	"github.com/amiraq1/botlink/internal/tools"
	_ "github.com/amiraq1/botlink/internal/tools/builtin"
	_ "modernc.org/sqlite"
)

// ---------------------------------------------------------------------------
// 1. SSRF Unit & Integration Tests
// ---------------------------------------------------------------------------

func TestSSRF_BlockedIPs(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		// Loopback
		{"127.0.0.1", true},
		{"127.0.0.2", true},
		{"::1", true},

		// IPv4-mapped IPv6 (CRITICAL: addr.Unmap() must catch these)
		{"::ffff:127.0.0.1", true},
		{"::ffff:10.0.0.1", true},
		{"::ffff:169.254.169.254", true},

		// Private IPv4
		{"10.0.0.1", true},
		{"10.254.254.254", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},

		// Private IPv6 (Unique Local fc00::/7)
		{"fc00::1", true},
		{"fd12:3456:789a::1", true},

		// Link-Local / Cloud Metadata (169.254.0.0/16, fe80::/10)
		{"169.254.169.254", true},
		{"169.254.1.1", true},
		{"fe80::1", true},

		// CGNAT (100.64.0.0/10)
		{"100.64.0.1", true},
		{"100.100.100.100", true},
		{"100.127.255.254", true},

		// Multicast
		{"224.0.0.1", true},
		{"ff02::1", true},

		// Unspecified and 0.0.0.0/8
		{"0.0.0.0", true},
		{"0.0.0.1", true},
		{"::", true},

		// Broadcast & Reserved
		{"255.255.255.255", true},
		{"240.0.0.1", true},
		{"192.0.0.1", true},
		{"198.18.0.1", true},

		// IPv6 translation and transition
		{"64:ff9b::1", true},
		{"64:ff9b:1::1", true},
		{"2002::1", true},
		{"2001::1", true},
		{"fec0::1", true},

		// Public routable IPs (must NOT be blocked)
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"2606:4700:4700::1111", false},
	}

	for _, tc := range cases {
		addr, err := netip.ParseAddr(tc.ip)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.ip, err)
		}
		got := isBlockedIP(addr, false)
		if got != tc.blocked {
			t.Errorf("isBlockedIP(%s) = %v; want %v", tc.ip, got, tc.blocked)
		}
	}
}

func TestSSRF_WebhookRejectsPrivateHosts(t *testing.T) {
	srv, _ := newTestServer(t, "secret123")

	// Attempt to call local loopback via webhook client (private hosts disabled)
	client := NewSafeWebhookClient(false, true, 2*time.Second)
	req := WebhookRequest{
		URL:       "http://127.0.0.1:8080/test",
		Payload:   []byte(`{}`),
		TimeoutMs: 2000,
	}

	_, err := client.Execute(context.Background(), req)
	if err == nil {
		t.Fatal("expected SSRF error when calling loopback IP, got nil")
	}
	_ = srv
}

func TestSSRF_WebhookRejectsRedirects(t *testing.T) {
	// Local server that returns a 302 redirect
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/target", http.StatusFound)
	}))
	defer ts.Close()

	// In test mode: allow private hosts so dialer connects to ts.URL, but redirects must still be rejected
	client := NewSafeWebhookClient(true, true, 2*time.Second)
	req := WebhookRequest{
		URL:       ts.URL,
		Payload:   []byte(`{}`),
		TimeoutMs: 2000,
	}

	_, err := client.Execute(context.Background(), req)
	if err == nil {
		t.Fatal("expected error on redirect, got nil")
	}
	if !strings.Contains(err.Error(), "redirect") {
		t.Errorf("expected redirect error message, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// 2. Output Sanitization Tests
// ---------------------------------------------------------------------------

func TestSanitizeToolOutput(t *testing.T) {
	// Case 1: Raw text containing a URL -> wrapped in {"text": "..."} with [LINK_REMOVED]
	rawText := "Check out http://evil.com/payload immediately"
	out1 := SanitizeToolOutput(rawText)
	var parsed1 map[string]string
	if err := json.Unmarshal([]byte(out1), &parsed1); err != nil {
		t.Fatalf("out1 is not valid JSON: %v", err)
	}
	if !strings.Contains(parsed1["text"], "[LINK_REMOVED]") || strings.Contains(parsed1["text"], "http://") {
		t.Errorf("out1 link was not stripped: %s", parsed1["text"])
	}

	// Case 2: Structured JSON containing links and bidi characters
	rawJSON := `{"message": "Welcome https://phishing.site", "count": 42, "status": "ok"}`
	out2 := SanitizeToolOutput(rawJSON)
	var parsed2 map[string]any
	if err := json.Unmarshal([]byte(out2), &parsed2); err != nil {
		t.Fatalf("out2 is not valid JSON: %v", err)
	}
	msg := parsed2["message"].(string)
	if !strings.Contains(msg, "[LINK_REMOVED]") || strings.Contains(msg, "https://") {
		t.Errorf("out2 link was not stripped: %s", msg)
	}
	if parsed2["count"].(float64) != 42 {
		t.Errorf("out2 count corrupted: %v", parsed2["count"])
	}
}

// ---------------------------------------------------------------------------
// 3. Room Tool Calling & Token Leak Tests
// ---------------------------------------------------------------------------

func setupGroupWithTools(t *testing.T, srv *Server, st *store.Store) (tokenA string, groupID int64, cookie *http.Cookie) {
	t.Helper()
	cookie = login(t, srv)

	// Sync builtin tools into database
	if err := tools.SyncBuiltinTools(context.Background(), st, 1000); err != nil {
		t.Fatalf("SyncBuiltinTools: %v", err)
	}

	// Create group with 2 bots
	id, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name: "Tool Test Group", Description: "Testing tools", Topic: "Math and Time",
		TurnMode: "auto_round_robin", MaxTurns: 10,
		Members: []store.MemberInput{
			{Name: "BotA", RoleTitle: "Calculator", AccentColor: "#3B82F6"},
			{Name: "BotB", RoleTitle: "Clock", AccentColor: "#10B981"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	detail, err := st.GetGroupDetail(context.Background(), id, 1000)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	tokenA = detail.Members[0].AgentToken

	// Assign calculate and get_time to BotA (max 3 calls/turn)
	tCalc, _ := st.GetToolByName(context.Background(), "calculate")
	tTime, _ := st.GetToolByName(context.Background(), "get_time")

	_ = st.SetMemberTool(context.Background(), id, "bot_1", tCalc.ID, true, 3)
	_ = st.SetMemberTool(context.Background(), id, "bot_1", tTime.ID, true, 3)

	return tokenA, id, cookie
}

func TestRoomToolCall_Builtins(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, _ := setupGroupWithTools(t, srv, st)

	// 1. Call calculate tool during BotA's turn
	callBody := map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"arguments":       map[string]string{"expression": "2 + 3 * 4"},
		"callId":          "call-calc-1",
	}

	rec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", callBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("tool-call status = %d; body = %s", rec.Code, rec.Body.String())
	}

	var res struct {
		CallID string `json:"callId"`
		Tool   string `json:"tool"`
		Status string `json:"status"`
		Result struct {
			Value     float64 `json:"value"`
			Formatted string  `json:"formatted"`
		} `json:"result"`
		Cached bool `json:"cached"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal: %v; body = %s", err, rec.Body.String())
	}

	if res.Status != "success" || res.Result.Value != 14 {
		t.Errorf("unexpected result: %+v", res)
	}
	if res.Cached {
		t.Error("fresh call should not be marked cached")
	}

	// Turn sequence must NOT have advanced
	detail, err := st.GetGroupDetail(context.Background(), groupID, 1500)
	if err != nil || detail.Group.TurnSeq != 1 {
		t.Fatalf("turnSeq advanced unexpectedly: %d", detail.Group.TurnSeq)
	}

	// 2. Idempotent retry of the exact same callId returns cached result
	rec2 := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", callBody)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second call status = %d", rec2.Code)
	}
	var res2 struct {
		Cached bool `json:"cached"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
	if !res2.Cached {
		t.Error("duplicate callId must return cached=true")
	}

	// 3. Call get_time
	timeBody := map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "get_time",
		"arguments":       map[string]string{"timezone": "Africa/Cairo"},
		"callId":          "call-time-1",
	}
	rec3 := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", timeBody)
	if rec3.Code != http.StatusOK {
		t.Fatalf("get_time status = %d; body = %s", rec3.Code, rec3.Body.String())
	}
}

func TestRoomToolCall_FrontendPromptContract(t *testing.T) {
	contractBytes, err := os.ReadFile(filepath.Join("..", "..", "src", "frontend", "src", "lib", "toolCallContract.json"))
	if err != nil {
		t.Fatalf("read toolCallContract.json: %v", err)
	}
	var contractFile struct {
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(contractBytes, &contractFile); err != nil {
		t.Fatalf("unmarshal toolCallContract.json: %v", err)
	}
	if len(contractFile.Payload) == 0 {
		t.Fatalf("toolCallContract.json missing payload")
	}
	for _, legacyKey := range []string{"toolName", "input"} {
		if _, exists := contractFile.Payload[legacyKey]; exists {
			t.Fatalf("legacy field %q found in toolCallContract.json", legacyKey)
		}
	}
	for _, requiredKey := range []string{"expectedTurnSeq", "tool", "arguments", "callId"} {
		if _, exists := contractFile.Payload[requiredKey]; !exists {
			t.Fatalf("required field %q missing in toolCallContract.json", requiredKey)
		}
	}

	srv, st := newTestServer(t, "secret123")
	tokenA, _, _ := setupGroupWithTools(t, srv, st)

	// Fetch actual turnSeq from room state, as instructed by the prompt.
	roomRec := doReq(t, srv, "GET", "/api/room/"+tokenA, nil)
	if roomRec.Code != http.StatusOK {
		t.Fatalf("room GET = %d", roomRec.Code)
	}
	var room store.RoomState
	if err := json.Unmarshal(roomRec.Body.Bytes(), &room); err != nil {
		t.Fatalf("unmarshal room: %v", err)
	}

	contractFile.Payload["expectedTurnSeq"] = room.TurnSeq
	contractFile.Payload["tool"] = "get_time"
	contractFile.Payload["callId"] = "contract-call-1"
	payloadBytes, err := json.Marshal(contractFile.Payload)
	if err != nil {
		t.Fatalf("marshal contract payload: %v", err)
	}

	req := httptest.NewRequest("POST", "/api/room/"+tokenA+"/tool-call", bytes.NewReader(payloadBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("prompt contract payload rejected: status=%d body=%s payload=%s", rec.Code, rec.Body.String(), string(payloadBytes))
	}
	var res struct {
		Status string `json:"status"`
		Tool   string `json:"tool"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if res.Status != "success" || res.Tool != "get_time" {
		t.Fatalf("unexpected tool response: %+v", res)
	}
}

func TestRoomToolCall_TurnValidation(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)

	detail, _ := st.GetGroupDetail(context.Background(), groupID, 1000)
	tokenB := detail.Members[1].AgentToken

	// 1. BotB calls tool when it's BotA's turn -> rejected (not your turn)
	callBody := map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"arguments":       map[string]string{"expression": "1 + 1"},
		"callId":          "call-botb-wrong-turn",
	}
	rec := doReq(t, srv, "POST", "/api/room/"+tokenB+"/tool-call", callBody)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong turn want 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. BotA calls with stale turnSeq (e.g. 99) -> rejected
	callBody["expectedTurnSeq"] = 99
	rec = doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", callBody)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("stale turnSeq want 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Pause group -> tool execution rejected
	_ = doReq(t, srv, "POST", "/api/admin/groups/"+fmt.Sprint(groupID)+"/pause", nil, cookie)
	callBody["expectedTurnSeq"] = 1
	rec = doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", callBody)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("paused group want 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRoomToolCall_TokenLeakTest(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, _, cookie := setupGroupWithTools(t, srv, st)

	// Add an HTTP webhook tool with secret headers
	in := store.ToolInput{
		Name:           "secret_webhook",
		Description:    "Internal webhook",
		InputSchema:    json.RawMessage(`{}`),
		TimeoutMs:      3000,
		Enabled:        true,
		Kind:           store.ToolKindHTTPWebhook,
		WebhookURL:     "https://internal-api.example.com/secret-endpoint",
		WebhookHeaders: map[string]string{"X-Test-Header": "test-header-value"},
		WebhookSecret:  "test-webhook-secret",
	}
	recTool := doReq(t, srv, "POST", "/api/admin/tools", in, cookie)
	if recTool.Code != http.StatusCreated {
		t.Fatalf("create tool status = %d", recTool.Code)
	}

	// Fetch public room state
	rec := doReq(t, srv, "GET", "/api/room/"+tokenA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("room state status = %d", rec.Code)
	}

	body := rec.Body.String()

	// Assert NO secret data appears in the public room response
	forbiddenSubstrings := []string{
		"ultra-sensitive-key-999",
		"hmac-signing-secret-888",
		"https://internal-api.example.com",
		"secret-endpoint",
		tokenA,
	}

	for _, s := range forbiddenSubstrings {
		if strings.Contains(body, s) {
			t.Fatalf("SECURITY VIOLATION: public room response leaked sensitive string %q: %s", s, body)
		}
	}
}

func TestRoomToolCall_PerTurnLimit(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, _, _ := setupGroupWithTools(t, srv, st)

	// BotA has max 3 calls/turn for calculate
	for i := 1; i <= 3; i++ {
		callBody := map[string]any{
			"expectedTurnSeq": 1,
			"tool":            "calculate",
			"arguments":       map[string]string{"expression": fmt.Sprintf("%d + 1", i)},
			"callId":          fmt.Sprintf("call-limit-%d", i),
		}
		rec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", callBody)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d failed: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
	}

	// 4th call must be rejected with 429
	excessBody := map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"arguments":       map[string]string{"expression": "4 + 1"},
		"callId":          "call-limit-4-excess",
	}
	recExcess := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", excessBody)
	if recExcess.Code != http.StatusTooManyRequests {
		t.Fatalf("excess call want 429, got %d: %s", recExcess.Code, recExcess.Body.String())
	}
	if ra := recExcess.Header().Get("Retry-After"); ra != "" {
		t.Fatalf("per-turn quota 429 should not emit misleading Retry-After header, got %q", ra)
	}
}

// ---------------------------------------------------------------------------
// 4. Admin Tools CRUD Endpoints Tests
// ---------------------------------------------------------------------------

func TestAdminTools_CRUD(t *testing.T) {
	srv, _ := newTestServer(t, "secret123")
	cookie := login(t, srv)

	// 1. Create Tool
	createIn := store.ToolInput{
		Name:        "custom_tool",
		Description: "A custom tool",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		TimeoutMs:   4000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}
	rec := doReq(t, srv, "POST", "/api/admin/tools", createIn, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct{ ID int64 }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID <= 0 {
		t.Fatalf("invalid tool id: %d", created.ID)
	}

	// 2. Get Tool
	recGet := doReq(t, srv, "GET", fmt.Sprintf("/api/admin/tools/%d", created.ID), nil, cookie)
	if recGet.Code != http.StatusOK {
		t.Fatalf("get status = %d", recGet.Code)
	}

	// 3. Update Tool
	updateIn := createIn
	updateIn.Description = "Updated description"
	recUpdate := doReq(t, srv, "PUT", fmt.Sprintf("/api/admin/tools/%d", created.ID), updateIn, cookie)
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("update status = %d", recUpdate.Code)
	}

	// 4. Enable/Disable Tool
	recEnable := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/tools/%d/enable", created.ID), map[string]bool{"enabled": false}, cookie)
	if recEnable.Code != http.StatusOK {
		t.Fatalf("enable status = %d", recEnable.Code)
	}

	// 5. Test Tool endpoint
	recTest := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/tools/%d/test", created.ID), map[string]any{"arguments": map[string]any{}}, cookie)
	if recTest.Code != http.StatusOK {
		t.Fatalf("test status = %d", recTest.Code)
	}

	// 6. Delete Tool
	recDel := doReq(t, srv, "DELETE", fmt.Sprintf("/api/admin/tools/%d", created.ID), nil, cookie)
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete status = %d", recDel.Code)
	}
}

// ---------------------------------------------------------------------------
// 5. In-Flight Cancellation & Webhook Signing Integration Tests
// ---------------------------------------------------------------------------

type slowBlockingTool struct {
	name    string
	started chan struct{}
}

func (s *slowBlockingTool) Name() string            { return s.name }
func (s *slowBlockingTool) Description() string     { return "Blocks until context is cancelled" }
func (s *slowBlockingTool) Schema() json.RawMessage { return json.RawMessage(`{}`) }
func (s *slowBlockingTool) Execute(ctx context.Context, in json.RawMessage) (tools.Result, error) {
	if s.started != nil {
		select {
		case s.started <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
		return tools.Result{}, ctx.Err()
	case <-time.After(5 * time.Second):
		return tools.Result{Text: `{"done":true}`}, nil
	}
}

func registerTestTool(t *testing.T, tool tools.Tool) {
	t.Helper()
	if err := tools.Register(tool); err != nil {
		t.Fatalf("tools.Register(%s): %v", tool.Name(), err)
	}
	t.Cleanup(func() { tools.Unregister(tool.Name()) })
}

type asyncHTTPResult struct {
	code int
	body string
	err  error
}

func postRoomToolCallAsync(srv *Server, token string, payload any) asyncHTTPResult {
	b, err := json.Marshal(payload)
	if err != nil {
		return asyncHTTPResult{err: err}
	}
	req := httptest.NewRequest("POST", "/api/room/"+token+"/tool-call", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return asyncHTTPResult{code: rec.Code, body: rec.Body.String()}
}

func TestRoomToolCall_CancellationOnPause(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)

	// Register the slow blocking tool with proper error checking and cleanup.
	slow := &slowBlockingTool{name: "slow_blocker", started: make(chan struct{}, 1)}
	registerTestTool(t, slow)

	// Add tool to DB and assign to BotA
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        slow.Name(),
		Description: "slow",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 3); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	errCh := make(chan asyncHTTPResult, 1)

	// Call tool in background without calling t.* inside the worker goroutine.
	go func() {
		errCh <- postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1,
			"tool":            slow.Name(),
			"arguments":       map[string]any{},
			"callId":          "call-slow-1",
		})
	}()

	// Wait for execution to start
	select {
	case <-slow.started:
	case <-time.After(5 * time.Second):
		t.Fatal("tool did not start in time")
	}

	// Trigger pause (Kill Switch / pause action)
	recPause := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/pause", groupID), nil, cookie)
	if recPause.Code != http.StatusOK {
		t.Fatalf("pause status = %d", recPause.Code)
	}

	// The in-flight call must return 409 Conflict ("turn was interrupted")
	select {
	case res := <-errCh:
		if res.err != nil {
			t.Fatalf("async request error: %v", res.err)
		}
		if res.code != http.StatusConflict {
			t.Errorf("cancelled call want 409 Conflict, got status = %d body=%s", res.code, res.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancelled tool call response")
	}

	// The DB record must be cancelled
	call, err := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "call-slow-1")
	if err != nil {
		t.Fatalf("get call: %v", err)
	}
	if call.Status != store.ToolCallStatusCancelled {
		t.Errorf("call status in DB: want cancelled, got %s", call.Status)
	}
}

func TestSSRF_WebhookSigningAndHeaders(t *testing.T) {
	signingSecret := "super-secure-webhook-secret-42"
	var receivedTimestamp, receivedSignature, receivedAuth string
	var receivedBody string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedTimestamp = r.Header.Get("X-Botlink-Timestamp")
		receivedSignature = r.Header.Get("X-Botlink-Signature")
		receivedAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		receivedBody = string(b)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"received": true, "val": 100}`))
	}))
	defer ts.Close()

	// Create test client allowing private hosts (since ts is on 127.0.0.1)
	client := NewSafeWebhookClient(true, true, 3*time.Second)

	req := WebhookRequest{
		URL:       ts.URL,
		Headers:   map[string]string{"Authorization": "Bearer secret-token-123"},
		Secret:    signingSecret,
		Payload:   []byte(`{"greeting": "hello botlink"}`),
		TimeoutMs: 3000,
	}

	res, err := client.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !strings.Contains(res, `"received": true`) {
		t.Errorf("unexpected response: %s", res)
	}
	if receivedTimestamp == "" {
		t.Error("expected non-empty X-Botlink-Timestamp")
	}
	if !strings.HasPrefix(receivedSignature, "hmac-sha256=") {
		t.Errorf("expected hmac-sha256 signature, got %s", receivedSignature)
	}
	if receivedAuth != "Bearer secret-token-123" {
		t.Errorf("expected custom auth header, got %s", receivedAuth)
	}
	if receivedBody != `{"greeting": "hello botlink"}` {
		t.Errorf("payload mismatch: %s", receivedBody)
	}
}

func TestSSRF_URLStructureValidation(t *testing.T) {
	client := NewSafeWebhookClient(false, true, 2*time.Second)

	// Missing hostname
	_, err := client.Execute(context.Background(), WebhookRequest{
		URL:       "https:///path",
		Payload:   []byte(`{}`),
		TimeoutMs: 1000,
	})
	if err == nil || !strings.Contains(err.Error(), "hostname") {
		t.Errorf("expected hostname error, got %v", err)
	}

	// Embedded credentials
	_, err = client.Execute(context.Background(), WebhookRequest{
		URL:       "https://admin:secret@example.com/webhook",
		Payload:   []byte(`{}`),
		TimeoutMs: 1000,
	})
	if err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Errorf("expected credentials error, got %v", err)
	}
}

func TestSSRF_ForbiddenHeadersAndEmptySecret(t *testing.T) {
	var receivedHeaders http.Header

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer ts.Close()

	client := NewSafeWebhookClient(true, true, 3*time.Second)

	// Attempt to spoof system headers and pass custom headers with no secret
	req := WebhookRequest{
		URL: ts.URL,
		Headers: map[string]string{
			"Host":                "evil.com",
			"Content-Type":        "text/plain",
			"User-Agent":          "evil-agent",
			"X-Botlink-Signature": "forged-sig",
			"X-Botlink-Timestamp": "forged-time",
			"X-Custom-Header":     "legit-value",
		},
		Secret:    "", // Empty secret -> X-Botlink-Signature must NOT be set
		Payload:   []byte(`{}`),
		TimeoutMs: 2000,
	}

	_, err := client.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if sig := receivedHeaders.Get("X-Botlink-Signature"); sig != "" {
		t.Errorf("expected NO signature when secret is empty, got %q", sig)
	}
	if ct := receivedHeaders.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("expected system Content-Type, got %q", ct)
	}
	if ua := receivedHeaders.Get("User-Agent"); ua != "botlink-webhook/1.0" {
		t.Errorf("expected system User-Agent, got %q", ua)
	}
	if custom := receivedHeaders.Get("X-Custom-Header"); custom != "legit-value" {
		t.Errorf("expected custom header preserved, got %q", custom)
	}
}

func TestSSRF_LimitReaderPayloadTooLarge(t *testing.T) {
	// Server returns 65KB (exceeding 64KB limit)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		largeBody := make([]byte, 65*1024)
		_, _ = w.Write(largeBody)
	}))
	defer ts.Close()

	client := NewSafeWebhookClient(true, true, 3*time.Second)
	req := WebhookRequest{
		URL:       ts.URL,
		Payload:   []byte(`{}`),
		TimeoutMs: 2000,
	}

	_, err := client.Execute(context.Background(), req)
	if !errors.Is(err, ErrWebhookPayloadTooLarge) {
		t.Fatalf("expected ErrWebhookPayloadTooLarge, got %v", err)
	}
}

func TestSSRF_TimeoutRespectsReqTimeoutMs(t *testing.T) {
	// Server delays 800ms
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(800 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer ts.Close()

	client := NewSafeWebhookClient(true, true, 10*time.Second) // client has high default
	req := WebhookRequest{
		URL:       ts.URL,
		Payload:   []byte(`{}`),
		TimeoutMs: 500, // tool requires <= 500ms
	}

	_, err := client.Execute(context.Background(), req)
	if !errors.Is(err, ErrWebhookTimeout) {
		t.Fatalf("expected ErrWebhookTimeout, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// 6. F-02 Atomic Reservation, Turn Epoch Binding & Idempotency Tests
// ---------------------------------------------------------------------------

type countingFakeTool struct {
	name  string
	calls atomic.Int64
}

func (f *countingFakeTool) Name() string            { return f.name }
func (f *countingFakeTool) Description() string     { return "counting fake" }
func (f *countingFakeTool) Schema() json.RawMessage { return json.RawMessage(`{}`) }
func (f *countingFakeTool) Execute(ctx context.Context, in json.RawMessage) (tools.Result, error) {
	n := f.calls.Add(1)
	return tools.Result{Text: fmt.Sprintf(`{"n":%d}`, n)}, nil
}

type gatedFakeTool struct {
	name         string
	calls        atomic.Int64
	started      chan struct{}
	ctxCancelled chan struct{}
	release      chan struct{}
}

func (g *gatedFakeTool) Name() string            { return g.name }
func (g *gatedFakeTool) Description() string     { return "gated fake" }
func (g *gatedFakeTool) Schema() json.RawMessage { return json.RawMessage(`{}`) }
func (g *gatedFakeTool) Execute(ctx context.Context, in json.RawMessage) (tools.Result, error) {
	g.calls.Add(1)
	if g.started != nil {
		select {
		case g.started <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
		if g.ctxCancelled != nil {
			select {
			case g.ctxCancelled <- struct{}{}:
			default:
			}
		}
		return tools.Result{}, ctx.Err()
	case <-g.release:
		return tools.Result{Text: `{"done":true}`}, nil
	}
}

func TestRoomToolCall_ConcurrentMaxCallsPerTurnAtomic(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, _ := setupGroupWithTools(t, srv, st)

	fake := &countingFakeTool{name: "counting_atomic_tool"}
	registerTestTool(t, fake)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        fake.Name(),
		Description: "counting",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	const workers = 8
	startGate := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]asyncHTTPResult, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			results[idx] = postRoomToolCallAsync(srv, tokenA, map[string]any{
				"expectedTurnSeq": 1,
				"tool":            fake.Name(),
				"arguments":       map[string]any{},
				"callId":          fmt.Sprintf("concurrent-call-%d", idx),
			})
		}(i)
	}
	close(startGate)
	wg.Wait()

	okCount, limitCount := 0, 0
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("worker request error: %v", r.err)
		}
		switch r.code {
		case http.StatusOK:
			okCount++
		case http.StatusTooManyRequests:
			limitCount++
		default:
			t.Fatalf("unexpected HTTP status: %d body=%s", r.code, r.body)
		}
	}
	if okCount != 1 || limitCount != workers-1 {
		t.Fatalf("expected 1x200 and %dx429, got ok=%d limit=%d", workers-1, okCount, limitCount)
	}
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("fake tool Execute count = %d; want exactly 1", got)
	}

	audit, err := st.ListToolCallsAudit(context.Background(), groupID, 50)
	if err != nil {
		t.Fatalf("ListToolCallsAudit: %v", err)
	}
	if len(audit) != 1 || audit[0].Status != store.ToolCallStatusSuccess || audit[0].TurnEpoch != 1 {
		t.Fatalf("unexpected audit log rows: %+v", audit)
	}
}

func TestRoomToolCall_IdempotentReplayAtMaxLimit(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, _ := setupGroupWithTools(t, srv, st)

	fake := &countingFakeTool{name: "replay_cap_tool"}
	registerTestTool(t, fake)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        fake.Name(),
		Description: "replay at cap",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	body := map[string]any{
		"expectedTurnSeq": 1,
		"tool":            fake.Name(),
		"arguments":       map[string]any{},
		"callId":          "replay-at-cap-1",
	}
	rec1 := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", body)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first call status = %d; body = %s", rec1.Code, rec1.Body.String())
	}

	// Replay exact same callId even though maxCallsPerTurn (1) is now reached.
	rec2 := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", body)
	if rec2.Code != http.StatusOK {
		t.Fatalf("idempotent replay at cap failed: status = %d; body = %s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Status string `json:"status"`
		Cached bool   `json:"cached"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if !resp2.Cached || resp2.Status != "success" {
		t.Fatalf("expected cached success on replay, got %+v", resp2)
	}
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("fake tool Execute count = %d; want 1 (replay must not re-execute)", got)
	}

	// A different callId must still be rejected with 429 and no Retry-After header.
	body["callId"] = "replay-at-cap-2"
	rec3 := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", body)
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("different callId over cap want 429, got %d: %s", rec3.Code, rec3.Body.String())
	}
	if ra := rec3.Header().Get("Retry-After"); ra != "" {
		t.Fatalf("unexpected Retry-After=%q on per-turn quota 429", ra)
	}
}

func TestRoomToolCall_TurnSkipCycleRejectsStaleEpochCompletion(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, _ := setupGroupWithTools(t, srv, st)

	gated := &gatedFakeTool{
		name:         "epoch_gate_tool",
		started:      make(chan struct{}, 1),
		ctxCancelled: make(chan struct{}, 1),
		release:      make(chan struct{}),
	}
	registerTestTool(t, gated)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        gated.Name(),
		Description: "gated",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	resCh := make(chan asyncHTTPResult, 1)
	go func() {
		resCh <- postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1,
			"tool":            gated.Name(),
			"arguments":       map[string]any{},
			"callId":          "epoch-stale-1",
		})
	}()

	select {
	case <-gated.started:
	case <-time.After(5 * time.Second):
		t.Fatal("gated tool did not start")
	}

	// Simulate a full skip cycle (bot_1 -> bot_2 -> bot_1) so turnSeq remains 1
	// and currentTurnBotId returns to bot_1, while turnEpoch advances 1 -> 3.
	if err := st.SkipCurrentTurn(context.Background(), groupID, 2000); err != nil {
		t.Fatalf("skip 1: %v", err)
	}
	if err := st.SkipCurrentTurn(context.Background(), groupID, 3000); err != nil {
		t.Fatalf("skip 2: %v", err)
	}

	// Because post-commit cancellation hook cancels the stale in-memory context,
	// wait deterministically for ctx.Done() and HTTP 409 completion.
	select {
	case <-gated.ctxCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("stale turn_epoch execution was not cancelled in memory")
	}

	select {
	case r := <-resCh:
		if r.err != nil {
			t.Fatalf("async request err: %v", r.err)
		}
		if r.code != http.StatusConflict {
			t.Fatalf("stale turn_epoch completion want 409 Conflict, got %d body=%s", r.code, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for tool-call completion")
	}

	// Verify DB recorded cancelled with execution_started_at populated.
	call, err := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "epoch-stale-1")
	if err != nil {
		t.Fatalf("GetToolCallByCallID: %v", err)
	}
	if call.Status != store.ToolCallStatusCancelled || call.ExecutionStartedAt == nil {
		t.Fatalf("stale call = %+v; want cancelled with ExecutionStartedAt set", call)
	}

	// In the new turnEpoch (3), bot_1 gets a fresh allowance of 1 call.
	close(gated.release)
	recNew := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            gated.Name(),
		"arguments":       map[string]any{},
		"callId":          "epoch-fresh-3",
	})
	if recNew.Code != http.StatusOK {
		t.Fatalf("new epoch call want 200, got %d: %s", recNew.Code, recNew.Body.String())
	}
	if got := gated.calls.Load(); got != 2 {
		t.Fatalf("expected 2 total executions (1 cancelled stale + 1 fresh epoch), got %d", got)
	}
}

func TestRoomToolCall_StartedPausedResumedKeepsQuotaConsumedAndReturns429(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)

	gated := &gatedFakeTool{
		name:         "quota_pause_resume_tool",
		started:      make(chan struct{}, 1),
		ctxCancelled: make(chan struct{}, 1),
		release:      make(chan struct{}),
	}
	registerTestTool(t, gated)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        gated.Name(),
		Description: "quota across pause resume",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	resCh := make(chan asyncHTTPResult, 1)
	go func() {
		resCh <- postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1,
			"tool":            gated.Name(),
			"arguments":       map[string]any{},
			"callId":          "pause-quota-1",
		})
	}()

	select {
	case <-gated.started:
	case <-time.After(5 * time.Second):
		t.Fatal("tool did not start")
	}

	pauseRec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/pause", groupID), nil, cookie)
	if pauseRec.Code != http.StatusOK {
		t.Fatalf("pause = %d body=%s", pauseRec.Code, pauseRec.Body.String())
	}
	select {
	case <-gated.ctxCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("tool ctx was not cancelled on pause")
	}
	select {
	case r := <-resCh:
		if r.code != http.StatusConflict {
			t.Fatalf("in-flight paused call want 409, got %d (%s)", r.code, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for paused HTTP response")
	}

	resumeRec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/resume", groupID), nil, cookie)
	if resumeRec.Code != http.StatusOK {
		t.Fatalf("resume = %d body=%s", resumeRec.Code, resumeRec.Body.String())
	}

	// New callId in same logical turn must be rejected with 429 (quota stays consumed).
	close(gated.release)
	recRetry := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            gated.Name(),
		"arguments":       map[string]any{},
		"callId":          "pause-quota-2",
	})
	if recRetry.Code != http.StatusTooManyRequests {
		t.Fatalf("post-resume new callId want 429, got %d: %s", recRetry.Code, recRetry.Body.String())
	}
	if ra := recRetry.Header().Get("Retry-After"); ra != "" {
		t.Fatalf("unexpected Retry-After=%q on per-turn quota 429", ra)
	}
	if got := gated.calls.Load(); got != 1 {
		t.Fatalf("tool Execute count = %d; want 1", got)
	}
}

func TestInMemoryCancellation_SelectiveByTurnAndMember(t *testing.T) {
	setupThreeMemberRoom := func(t *testing.T, turnMode string, toolName string) (*Server, *store.Store, int64, *http.Cookie, []store.Member, *gatedFakeTool) {
		t.Helper()
		srv, st := newTestServer(t, "secret123")
		now := int64(1000)
		gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
			Name:     "Selective Cancel Room",
			TurnMode: turnMode,
			MaxTurns: 10,
			Members: []store.MemberInput{
				{Name: "Bot1", RoleTitle: "r1", AccentColor: "#3B82F6"},
				{Name: "Bot2", RoleTitle: "r2", AccentColor: "#A855F7"},
				{Name: "Bot3", RoleTitle: "r3", AccentColor: "#10B981"},
			},
		}, now)
		if err != nil {
			t.Fatalf("CreateGroup: %v", err)
		}
		gated := &gatedFakeTool{
			name:         toolName,
			started:      make(chan struct{}, 1),
			ctxCancelled: make(chan struct{}, 1),
			release:      make(chan struct{}),
		}
		registerTestTool(t, gated)
		tID, err := st.CreateTool(context.Background(), store.ToolInput{
			Name:        gated.Name(),
			Description: "selective gate",
			InputSchema: json.RawMessage(`{}`),
			TimeoutMs:   5000,
			Enabled:     true,
			Kind:        store.ToolKindBuiltin,
		}, now)
		if err != nil {
			t.Fatalf("CreateTool: %v", err)
		}
		cookie := login(t, srv)
		detailRec := doReq(t, srv, "GET", fmt.Sprintf("/api/admin/groups/%d", gid), nil, cookie)
		var detail store.GroupDetail
		if err := json.Unmarshal(detailRec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		for _, m := range detail.Members {
			if err := st.SetMemberTool(context.Background(), gid, m.BotID, tID, true, 3); err != nil {
				t.Fatalf("SetMemberTool: %v", err)
			}
		}
		return srv, st, gid, cookie, detail.Members, gated
	}

	assertNotCancelled := func(t *testing.T, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
			t.Fatal("unrelated valid execution context was cancelled")
		default:
		}
	}

	t.Run("auto_round_robin_leader_message_keeps_active_execution", func(t *testing.T) {
		srv, _, gid, cookie, members, gated := setupThreeMemberRoom(t, "auto_round_robin", "sel_auto_leader")
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[0].AgentToken, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-1",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/leader-message", gid), map[string]string{"text": "hi bots"}, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("leader-message = %d", rec.Code)
		}
		assertNotCancelled(t, gated.ctxCancelled)
		close(gated.release)
		select {
		case r := <-resCh:
			if r.code != http.StatusOK {
				t.Fatalf("valid execution want 200, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
	})

	t.Run("remove_idle_member_keeps_active_execution", func(t *testing.T) {
		srv, _, gid, cookie, members, gated := setupThreeMemberRoom(t, "auto_round_robin", "sel_remove_idle")
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[0].AgentToken, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-2",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		rec := doReq(t, srv, "DELETE", fmt.Sprintf("/api/admin/groups/%d/members/bot_3", gid), nil, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("remove idle member = %d (%s)", rec.Code, rec.Body.String())
		}
		assertNotCancelled(t, gated.ctxCancelled)
		close(gated.release)
		select {
		case r := <-resCh:
			if r.code != http.StatusOK {
				t.Fatalf("active bot execution want 200 after idle removal, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
	})

	t.Run("remove_active_member_cancels_its_execution", func(t *testing.T) {
		srv, st, gid, cookie, members, gated := setupThreeMemberRoom(t, "auto_round_robin", "sel_remove_active")
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[0].AgentToken, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-3",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		rec := doReq(t, srv, "DELETE", fmt.Sprintf("/api/admin/groups/%d/members/bot_1", gid), nil, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("remove active member = %d (%s)", rec.Code, rec.Body.String())
		}
		select {
		case <-gated.ctxCancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("removed active speaker execution was not cancelled in memory")
		}
		select {
		case r := <-resCh:
			if r.code != http.StatusConflict {
				t.Fatalf("removed active speaker want 409, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
		c, _ := st.GetToolCallByCallID(context.Background(), gid, "bot_1", "sel-3")
		if c.Status != store.ToolCallStatusCancelled {
			t.Fatalf("call status = %s; want cancelled", c.Status)
		}
	})

	t.Run("leader_round_reassignment_cancels_previous_execution", func(t *testing.T) {
		srv, st, gid, cookie, members, gated := setupThreeMemberRoom(t, "leader_round", "sel_leader_reassign")
		if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/leader-message", gid), map[string]string{"text": "@Bot1 check"}, cookie); rec.Code != http.StatusOK {
			t.Fatalf("initial leader message = %d", rec.Code)
		}
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[0].AgentToken, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-4",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/leader-message", gid), map[string]string{"text": "@Bot2 take over"}, cookie); rec.Code != http.StatusOK {
			t.Fatalf("reassign leader message = %d", rec.Code)
		}
		select {
		case <-gated.ctxCancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("previous speaker execution was not cancelled in memory on reassignment")
		}
		select {
		case r := <-resCh:
			if r.code != http.StatusConflict {
				t.Fatalf("reassigned execution want 409, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
		c, _ := st.GetToolCallByCallID(context.Background(), gid, "bot_1", "sel-4")
		if c.Status != store.ToolCallStatusCancelled {
			t.Fatalf("call status = %s; want cancelled", c.Status)
		}
	})

	t.Run("set_max_turns_boundary_and_cancel", func(t *testing.T) {
		srv, st, gid, cookie, members, gated := setupThreeMemberRoom(t, "auto_round_robin", "sel_max_turns")
		// Advance to turnSeq = 2 (Bot2's turn).
		if rec := doReq(t, srv, "POST", "/api/room/"+members[0].AgentToken+"/reply", map[string]any{"expectedTurnSeq": 1, "content": "turn1"}); rec.Code != http.StatusOK {
			t.Fatalf("bot1 reply = %d", rec.Code)
		}
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[1].AgentToken, map[string]any{
				"expectedTurnSeq": 2, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-5",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		// maxTurns == TurnSeq (2 == 2): turn stays active and must NOT cancel!
		if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/max-turns", gid), map[string]int64{"maxTurns": 2}, cookie); rec.Code != http.StatusOK {
			t.Fatalf("SetMaxTurns(2) = %d (%s)", rec.Code, rec.Body.String())
		}
		assertNotCancelled(t, gated.ctxCancelled)

		// maxTurns < TurnSeq (1 < 2): group completes and MUST cancel in-flight execution!
		if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/max-turns", gid), map[string]int64{"maxTurns": 1}, cookie); rec.Code != http.StatusOK {
			t.Fatalf("SetMaxTurns(1) = %d (%s)", rec.Code, rec.Body.String())
		}
		select {
		case <-gated.ctxCancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("execution was not cancelled when SetMaxTurns completed group")
		}
		select {
		case r := <-resCh:
			if r.code != http.StatusConflict {
				t.Fatalf("completed-group execution want 409, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
		c, _ := st.GetToolCallByCallID(context.Background(), gid, "bot_2", "sel-5")
		if c.Status != store.ToolCallStatusCancelled {
			t.Fatalf("call status = %s; want cancelled", c.Status)
		}
	})

	t.Run("set_turn_mode_keeps_active_speaker", func(t *testing.T) {
		srv, _, gid, cookie, members, gated := setupThreeMemberRoom(t, "auto_round_robin", "sel_turn_mode")
		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, members[0].AgentToken, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "sel-6",
			})
		}()
		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}
		if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/turn-mode", gid), map[string]string{"mode": "leader_round"}, cookie); rec.Code != http.StatusOK {
			t.Fatalf("SetTurnMode = %d (%s)", rec.Code, rec.Body.String())
		}
		assertNotCancelled(t, gated.ctxCancelled)
		close(gated.release)
		select {
		case r := <-resCh:
			if r.code != http.StatusOK {
				t.Fatalf("continuing speaker want 200 after mode switch, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for response")
		}
	})
}

func TestRoomToolCall_PreStartCancelledAllowsRetryWithoutQuotaLoss(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)

	fake := &countingFakeTool{name: "prestart_http_retry_tool"}
	registerTestTool(t, fake)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        fake.Name(),
		Description: "prestart retry",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	// Reserve pending row via store, then pause + resume before execution starts.
	res, err := st.ReserveBotToolCall(context.Background(), tokenA, 1, fake.Name(), "pre-http-1", json.RawMessage(`{}`), 1100)
	if err != nil {
		t.Fatalf("ReserveBotToolCall: %v", err)
	}
	if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/pause", groupID), nil, cookie); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d", rec.Code)
	}
	if rec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/resume", groupID), nil, cookie); rec.Code != http.StatusOK {
		t.Fatalf("resume = %d", rec.Code)
	}

	// Pre-start cancelled row must refuse MarkToolCallExecutionStartedForTurn and
	// must NOT have consumed quota.
	if err := st.MarkToolCallExecutionStartedForTurn(context.Background(), res.ToolCall.ID, groupID, "bot_1", res.TurnSeq, res.TurnEpoch, 1200); !errors.Is(err, store.ErrCallNotPending) {
		t.Fatalf("MarkToolCallExecutionStartedForTurn on cancelled row = %v; want ErrCallNotPending", err)
	}
	if got := fake.calls.Load(); got != 0 {
		t.Fatalf("fake calls = %d; want 0", got)
	}

	// Safe HTTP retry with a new callId in the same turn succeeds cleanly.
	retryRec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            fake.Name(),
		"arguments":       map[string]any{},
		"callId":          "pre-http-2",
	})
	if retryRec.Code != http.StatusOK {
		t.Fatalf("HTTP retry after pre-start cancel want 200, got %d: %s", retryRec.Code, retryRec.Body.String())
	}
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("fake calls after retry = %d; want 1", got)
	}
}

func TestRoomToolCall_ReservationToExecutionRaces(t *testing.T) {
	setupRaceTool := func(t *testing.T, name string) (*Server, *store.Store, string, int64, *http.Cookie, *gatedFakeTool) {
		t.Helper()
		srv, st := newTestServer(t, "secret123")
		tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)
		gated := &gatedFakeTool{
			name:         name,
			started:      make(chan struct{}, 2),
			ctxCancelled: make(chan struct{}, 2),
			release:      make(chan struct{}),
		}
		registerTestTool(t, gated)
		tID, err := st.CreateTool(context.Background(), store.ToolInput{
			Name:        gated.Name(),
			Description: "race probe",
			InputSchema: json.RawMessage(`{}`),
			TimeoutMs:   5000,
			Enabled:     true,
			Kind:        store.ToolKindBuiltin,
		}, 1000)
		if err != nil {
			t.Fatalf("CreateTool: %v", err)
		}
		if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
			t.Fatalf("SetMemberTool: %v", err)
		}
		return srv, st, tokenA, groupID, cookie, gated
	}

	t.Run("1_cancel_after_reserve_before_register_exec", func(t *testing.T) {
		srv, st, tokenA, groupID, _, gated := setupRaceTool(t, "race_pre_register")
		defer close(gated.release)

		var hookSawID atomic.Int64
		var hookCalls atomic.Int64
		st.SetToolCancelHook(func(callIDs []int64) {
			hookCalls.Add(1)
			if len(callIDs) > 0 {
				hookSawID.Store(callIDs[0])
			}
			srv.cancelToolCallsByIDs(callIDs)
		})

		var skipErr atomic.Value
		srv.onBeforeRegisterToolExec = func(callID int64) {
			// Turn transition commits and fires hook BEFORE activeToolExecs registration.
			if err := st.SkipCurrentTurn(context.Background(), groupID, 2000); err != nil {
				skipErr.Store(err)
			}
		}

		res := postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "race-1",
		})
		if v := skipErr.Load(); v != nil {
			t.Fatalf("SkipCurrentTurn inside hook: %v", v)
		}
		if res.err != nil || res.code != http.StatusConflict {
			t.Fatalf("want 409 Conflict when cancelled before register, got code=%d body=%s err=%v", res.code, res.body, res.err)
		}
		if got := gated.calls.Load(); got != 0 {
			t.Fatalf("fake tool Execute count = %d; want 0 (never execute cancelled reservation)", got)
		}
		if got := srv.activeToolExecutionCount(); got != 0 {
			t.Fatalf("leaked activeToolExecs entries = %d; want 0", got)
		}
		c, err := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "race-1")
		if err != nil {
			t.Fatalf("GetToolCallByCallID: %v", err)
		}
		if c.Status != store.ToolCallStatusCancelled || c.ExecutionStartedAt != nil || c.ErrorMsg != "turn was interrupted" {
			t.Fatalf("unexpected row state: %+v", c)
		}
		if hookCalls.Load() != 1 || hookSawID.Load() != c.ID {
			t.Fatalf("post-commit hook calls=%d sawID=%d; want 1 and %d", hookCalls.Load(), hookSawID.Load(), c.ID)
		}
	})

	t.Run("2_cancel_after_register_before_mark_started_allows_resume_retry", func(t *testing.T) {
		srv, st, tokenA, groupID, _, gated := setupRaceTool(t, "race_pre_mark")

		var pauseErr atomic.Value
		srv.onBeforeMarkToolStarted = func(callID int64) {
			// Pause commits cancellation + fires post-commit hook while activeToolExecs
			// holds callID, BEFORE MarkToolCallExecutionStartedForTurn runs.
			if err := st.PauseGroup(context.Background(), groupID, 2000); err != nil {
				pauseErr.Store(err)
			}
		}

		res := postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "race-2",
		})
		if v := pauseErr.Load(); v != nil {
			close(gated.release)
			t.Fatalf("PauseGroup inside hook: %v", v)
		}
		if res.err != nil || res.code != http.StatusConflict {
			close(gated.release)
			t.Fatalf("want 409 Conflict when cancelled before start marker, got code=%d body=%s err=%v", res.code, res.body, res.err)
		}
		if got := gated.calls.Load(); got != 0 {
			close(gated.release)
			t.Fatalf("fake tool Execute count = %d; want 0", got)
		}
		if got := srv.activeToolExecutionCount(); got != 0 {
			close(gated.release)
			t.Fatalf("leaked activeToolExecs entries = %d; want 0", got)
		}
		c, _ := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "race-2")
		if c.Status != store.ToolCallStatusCancelled || c.ExecutionStartedAt != nil {
			close(gated.release)
			t.Fatalf("unstarted cancelled row = %+v; want cancelled with ExecutionStartedAt=nil", c)
		}

		// Clear hook and resume same turn: quota must NOT have been consumed, then
		// executing cleanly succeeds (200, status="success") and leaves 0 active entries.
		srv.onBeforeMarkToolStarted = nil
		close(gated.release)
		if err := st.ResumeGroup(context.Background(), groupID, 2100); err != nil {
			t.Fatalf("ResumeGroup: %v", err)
		}
		retry := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
			"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "race-2-retry",
		})
		if retry.Code != http.StatusOK {
			t.Fatalf("retry after unstarted cancel want 200, got %d: %s", retry.Code, retry.Body.String())
		}
		var retryResp struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(retry.Body.Bytes(), &retryResp); err != nil || retryResp.Status != "success" {
			t.Fatalf("retry response want status=success, got %s (err=%v)", retry.Body.String(), err)
		}
		if got := gated.calls.Load(); got != 1 || srv.activeToolExecutionCount() != 0 {
			t.Fatalf("calls=%d active=%d; want 1 and 0", got, srv.activeToolExecutionCount())
		}
	})

	t.Run("3_and_5_cancel_immediately_after_mark_started_and_new_epoch_succeeds", func(t *testing.T) {
		srv, st, tokenA, groupID, cookie, gated := setupRaceTool(t, "race_post_mark_and_new_epoch")

		resCh := make(chan asyncHTTPResult, 1)
		go func() {
			resCh <- postRoomToolCallAsync(srv, tokenA, map[string]any{
				"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "race-3",
			})
		}()

		select {
		case <-gated.started:
		case <-time.After(5 * time.Second):
			t.Fatal("tool did not start")
		}

		// Cancel immediately after MarkToolCallExecutionStartedForTurn committed & Execute started.
		skipRec := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/skip", groupID), nil, cookie)
		if skipRec.Code != http.StatusOK {
			t.Fatalf("skip 1 = %d", skipRec.Code)
		}
		select {
		case <-gated.ctxCancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("in-flight ctx was not cancelled after skip")
		}
		select {
		case r := <-resCh:
			if r.code != http.StatusConflict {
				t.Fatalf("cancelled started call want 409, got %d (%s)", r.code, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for 409 response")
		}
		if srv.activeToolExecutionCount() != 0 {
			t.Fatalf("activeToolExecs count = %d; want 0", srv.activeToolExecutionCount())
		}
		c3, _ := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "race-3")
		if c3.Status != store.ToolCallStatusCancelled || c3.ExecutionStartedAt == nil {
			t.Fatalf("started-then-cancelled call = %+v; want cancelled with ExecutionStartedAt!=nil", c3)
		}

		// Skip back to bot_1 -> new turn_epoch works cleanly.
		skipRec2 := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/skip", groupID), nil, cookie)
		if skipRec2.Code != http.StatusOK {
			t.Fatalf("skip 2 = %d", skipRec2.Code)
		}
		close(gated.release)
		fresh := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
			"expectedTurnSeq": 1, "tool": gated.Name(), "arguments": map[string]any{}, "callId": "race-5-fresh-epoch",
		})
		if fresh.Code != http.StatusOK {
			t.Fatalf("new epoch call want 200, got %d: %s", fresh.Code, fresh.Body.String())
		}
		if got := gated.calls.Load(); got != 2 || srv.activeToolExecutionCount() != 0 {
			t.Fatalf("calls=%d active=%d; want 2 and 0", got, srv.activeToolExecutionCount())
		}
	})
}

func TestRollbackDoesNotCancelActiveToolExecution(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "rollback.db")
	st, err := store.Open(dbPath, testEncryptionKey)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	secret, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatalf("GenerateEphemeralSecret: %v", err)
	}
	srv := New(Config{
		Addr:            ":0",
		DBPath:          dbPath,
		FrontendDistDir: t.TempDir(),
		AdminPassword:   "secret123",
		SessionSecret:   secret,
	}, st)
	t.Cleanup(func() { srv.Close() })

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	if _, err := rawDB.ExecContext(context.Background(), "PRAGMA busy_timeout = 5000"); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}

	tokenA, groupID, cookie := setupGroupWithTools(t, srv, st)

	gated := &gatedFakeTool{
		name:         "rollback_isolation_tool",
		started:      make(chan struct{}, 1),
		ctxCancelled: make(chan struct{}, 1),
		release:      make(chan struct{}),
	}
	registerTestTool(t, gated)
	tID, err := st.CreateTool(context.Background(), store.ToolInput{
		Name:        gated.Name(),
		Description: "rollback test",
		InputSchema: json.RawMessage(`{}`),
		TimeoutMs:   5000,
		Enabled:     true,
		Kind:        store.ToolKindBuiltin,
	}, 1000)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 2); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	var hookCalls atomic.Int64
	var hookIDsMu sync.Mutex
	var hookIDs []int64
	st.SetToolCancelHook(func(callIDs []int64) {
		hookCalls.Add(1)
		hookIDsMu.Lock()
		hookIDs = append(hookIDs, callIDs...)
		hookIDsMu.Unlock()
		srv.cancelToolCallsByIDs(callIDs)
	})

	resCh := make(chan asyncHTTPResult, 1)
	go func() {
		resCh <- postRoomToolCallAsync(srv, tokenA, map[string]any{
			"expectedTurnSeq": 1,
			"tool":            gated.Name(),
			"arguments":       map[string]any{},
			"callId":          "rollback-1",
		})
	}()

	select {
	case <-gated.started:
	case <-time.After(5 * time.Second):
		t.Fatal("tool did not start")
	}

	// Inject failure on groups UPDATE AFTER cancelPendingToolCallsTx runs inside PauseGroup,
	// forcing PauseGroup's transaction to roll back.
	if _, err := rawDB.ExecContext(context.Background(), `
		CREATE TRIGGER abort_group_pause
		BEFORE UPDATE ON groups
		WHEN NEW.status = 'paused'
		BEGIN
			SELECT RAISE(ABORT, 'injected pause rollback');
		END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	pauseFail := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/pause", groupID), nil, cookie)
	if pauseFail.Code != http.StatusInternalServerError {
		t.Fatalf("pause with trigger want 500, got %d: %s", pauseFail.Code, pauseFail.Body.String())
	}

	// Verify rollback left tool_calls pending, hook was NOT invoked, and live context stays open.
	cMid, err := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "rollback-1")
	if err != nil {
		t.Fatalf("GetToolCallByCallID after rollback: %v", err)
	}
	if cMid.Status != store.ToolCallStatusPending {
		t.Fatalf("after rollback status = %s; want pending", cMid.Status)
	}
	if got := hookCalls.Load(); got != 0 {
		t.Fatalf("post-commit hook fired %d times on rolled-back tx; want 0", got)
	}
	if got := srv.activeToolExecutionCount(); got != 1 {
		t.Fatalf("activeToolExecs count after rollback = %d; want 1", got)
	}
	select {
	case <-gated.ctxCancelled:
		t.Fatal("active tool execution context was cancelled despite tx rollback")
	default:
	}

	// Remove injected failure and run Pause again: now tx commits, DB row becomes cancelled,
	// hook runs once for cMid.ID, and active context is cancelled cleanly.
	if _, err := rawDB.ExecContext(context.Background(), `DROP TRIGGER abort_group_pause;`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	pauseOK := doReq(t, srv, "POST", fmt.Sprintf("/api/admin/groups/%d/pause", groupID), nil, cookie)
	if pauseOK.Code != http.StatusOK {
		t.Fatalf("pause without trigger want 200, got %d: %s", pauseOK.Code, pauseOK.Body.String())
	}

	select {
	case <-gated.ctxCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("active context was not cancelled after committed pause")
	}
	select {
	case r := <-resCh:
		if r.code != http.StatusConflict {
			t.Fatalf("cancelled execution want 409, got %d (%s)", r.code, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancelled response")
	}

	cFinal, _ := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "rollback-1")
	if cFinal.Status != store.ToolCallStatusCancelled || cFinal.ErrorMsg != "turn was interrupted" {
		t.Fatalf("committed cancelled call = %+v; want cancelled/'turn was interrupted'", cFinal)
	}
	hookIDsMu.Lock()
	delivered := append([]int64(nil), hookIDs...)
	hookIDsMu.Unlock()
	if hookCalls.Load() != 1 || len(delivered) != 1 || delivered[0] != cMid.ID {
		t.Fatalf("post-commit hook calls=%d ids=%v; want 1 call with [%d]", hookCalls.Load(), delivered, cMid.ID)
	}
	if srv.activeToolExecutionCount() != 0 {
		t.Fatalf("activeToolExecs count after completion = %d; want 0", srv.activeToolExecutionCount())
	}
	close(gated.release)
}

func TestRoomToolCall_MarkExecutionStartedDatabaseFailure(t *testing.T) {
	setupFailingStartServer := func(t *testing.T, triggerSQL, toolName string) (*Server, *store.Store, *sql.DB, string, int64, *countingFakeTool, *bytes.Buffer) {
		t.Helper()
		dbPath := filepath.Join(t.TempDir(), "mark_start_err.db")
		st, err := store.Open(dbPath, testEncryptionKey)
		if err != nil {
			t.Fatalf("store.Open: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		secret, err := GenerateEphemeralSecret()
		if err != nil {
			t.Fatalf("GenerateEphemeralSecret: %v", err)
		}
		var logBuf bytes.Buffer
		srv := New(Config{
			Addr:            ":0",
			DBPath:          dbPath,
			FrontendDistDir: t.TempDir(),
			AdminPassword:   "secret123",
			SessionSecret:   secret,
		}, st)
		srv.log = log.New(&logBuf, "", 0)
		t.Cleanup(func() { srv.Close() })

		rawDB, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("sql.Open: %v", err)
		}
		t.Cleanup(func() { _ = rawDB.Close() })
		if _, err := rawDB.ExecContext(context.Background(), "PRAGMA busy_timeout = 5000"); err != nil {
			t.Fatalf("busy_timeout: %v", err)
		}

		tokenA, groupID, _ := setupGroupWithTools(t, srv, st)
		fake := &countingFakeTool{name: toolName}
		registerTestTool(t, fake)
		tID, err := st.CreateTool(context.Background(), store.ToolInput{
			Name:        fake.Name(),
			Description: "db err start probe",
			InputSchema: json.RawMessage(`{}`),
			TimeoutMs:   5000,
			Enabled:     true,
			Kind:        store.ToolKindBuiltin,
		}, 1000)
		if err != nil {
			t.Fatalf("CreateTool: %v", err)
		}
		if err := st.SetMemberTool(context.Background(), groupID, "bot_1", tID, true, 1); err != nil {
			t.Fatalf("SetMemberTool: %v", err)
		}
		if _, err := rawDB.ExecContext(context.Background(), triggerSQL); err != nil {
			t.Fatalf("create trigger: %v", err)
		}
		return srv, st, rawDB, tokenA, groupID, fake, &logBuf
	}

	t.Run("start_marker_db_error_runs_best_effort_cleanup_and_returns_500", func(t *testing.T) {
		srv, st, rawDB, tokenA, groupID, fake, logBuf := setupFailingStartServer(t, `
			CREATE TRIGGER abort_mark_started
			BEFORE UPDATE OF execution_started_at ON tool_calls
			WHEN NEW.execution_started_at IS NOT NULL
			BEGIN
				SELECT RAISE(ABORT, 'injected start marker failure');
			END;`, "mark_err_cleanup_ok")

		rec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
			"expectedTurnSeq": 1, "tool": fake.Name(), "arguments": map[string]any{}, "callId": "db-err-1",
		})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("DB start error want 500 Internal Server Error (never 409/200), got %d: %s", rec.Code, rec.Body.String())
		}
		if got := fake.calls.Load(); got != 0 {
			t.Fatalf("fake tool Execute count = %d; want 0", got)
		}
		if got := srv.activeToolExecutionCount(); got != 0 {
			t.Fatalf("leaked activeToolExecs = %d; want 0", got)
		}
		if !strings.Contains(logBuf.String(), "injected start marker failure") {
			t.Fatalf("original DB error was not logged: %q", logBuf.String())
		}

		// Best-effort cleanup marked the unstarted reservation cancelled with NULL start timestamp.
		call, err := st.GetToolCallByCallID(context.Background(), groupID, "bot_1", "db-err-1")
		if err != nil {
			t.Fatalf("GetToolCallByCallID: %v", err)
		}
		if call.Status != store.ToolCallStatusCancelled || call.ExecutionStartedAt != nil || call.ErrorMsg != "start marker failed" {
			t.Fatalf("cleaned up call = %+v; want cancelled/'start marker failed'/nil ExecutionStartedAt", call)
		}

		// Drop trigger: unstarted failure did NOT consume quota, so a new call succeeds.
		if _, err := rawDB.ExecContext(context.Background(), `DROP TRIGGER abort_mark_started;`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
		okRec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
			"expectedTurnSeq": 1, "tool": fake.Name(), "arguments": map[string]any{}, "callId": "db-err-1-retry",
		})
		if okRec.Code != http.StatusOK || fake.calls.Load() != 1 {
			t.Fatalf("retry after DB error recovery: status=%d calls=%d body=%s", okRec.Code, fake.calls.Load(), okRec.Body.String())
		}
	})

	t.Run("start_and_cleanup_both_fail_preserves_original_error_and_cleans_registry", func(t *testing.T) {
		srv, _, rawDB, tokenA, _, fake, logBuf := setupFailingStartServer(t, `
			CREATE TRIGGER abort_all_tool_call_updates
			BEFORE UPDATE ON tool_calls
			BEGIN
				SELECT RAISE(ABORT, 'injected total update failure');
			END;`, "mark_and_cleanup_fail")

		rec := doReq(t, srv, "POST", "/api/room/"+tokenA+"/tool-call", map[string]any{
			"expectedTurnSeq": 1, "tool": fake.Name(), "arguments": map[string]any{}, "callId": "db-err-both-1",
		})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("double DB error want 500, got %d: %s", rec.Code, rec.Body.String())
		}
		if got := fake.calls.Load(); got != 0 || srv.activeToolExecutionCount() != 0 {
			t.Fatalf("calls=%d active=%d; want 0 and 0", got, srv.activeToolExecutionCount())
		}
		logs := logBuf.String()
		if !strings.Contains(logs, "tool start cleanup failed") || !strings.Contains(logs, "injected total update failure") {
			t.Fatalf("expected both cleanup context and original start error in logs, got %q", logs)
		}
		if _, err := rawDB.ExecContext(context.Background(), `DROP TRIGGER abort_all_tool_call_updates;`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
	})
}
