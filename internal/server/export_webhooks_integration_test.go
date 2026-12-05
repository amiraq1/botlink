package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

func TestJSONLExportEndpointAuthChronologyAndRedaction(t *testing.T) {
	adminPass := "admin-pass-jsonl-1"
	metricsTok := "metrics-tok-jsonl-1"
	webhookSec := "webhook-sec-jsonl-1"

	st := openTestStore(t)
	secret, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		Addr:               ":0",
		DBPath:             filepath.Join(t.TempDir(), "x.db"),
		FrontendDistDir:    t.TempDir(),
		AdminPassword:      adminPass,
		SessionSecret:      secret,
		MetricsToken:       metricsTok,
		AlertWebhookSecret: webhookSec,
	}, st)
	t.Cleanup(func() { srv.Close() })
	loginRec := doReq(t, srv, "POST", "/api/auth/login", map[string]string{"password": adminPass})
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == "botlink_admin" {
			cookie = c
			break
		}
	}
	if cookie == nil {
		t.Fatal("missing admin session cookie")
	}

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "JSONL HTTP Group",
		TurnMode: "auto_round_robin",
		MaxTurns: 4,
		Members: []store.MemberInput{
			{Name: "Alpha", RoleTitle: "Planner"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := d.Members[0].AgentToken
	tok2 := d.Members[1].AgentToken

	if err := st.SendLeaderMessage(context.Background(), gid,
		"Do not leak "+adminPass+" or "+metricsTok+" or /api/room/"+tok1, now+10); err != nil {
		t.Fatal(err)
	}
	p, comp := int64(15), int64(5)
	if ok, _, _, err := st.SubmitBotReplyWithUsage(context.Background(), tok1, 1,
		"Echo X-Botlink-Signature=bad and webhook_secret="+webhookSec, store.ReplyUsageInput{
			Tokens: &store.UsageTokens{PromptTokens: &p, CompletionTokens: &comp},
		}, now+20); err != nil || !ok {
		t.Fatalf("reply = %v, %v", ok, err)
	}

	// Unauthenticated export blocked (401).
	if rec := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(gid)+"/events.jsonl", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth events.jsonl = %d; want 401", rec.Code)
	}
	// Missing group -> 404.
	if rec := doReq(t, srv, "GET", "/api/admin/groups/99999/events.jsonl", nil, cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("missing group events.jsonl = %d; want 404", rec.Code)
	}

	// Authenticated export -> 200 application/x-ndjson, clean headers & zero leaked secrets.
	rec := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(gid)+"/events.jsonl", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET events.jsonl = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/x-ndjson") {
		t.Fatalf("Content-Type = %q; want application/x-ndjson", ct)
	}
	if disp := rec.Header().Get("Content-Disposition"); !strings.Contains(disp, "events.jsonl") {
		t.Fatalf("Content-Disposition = %q", disp)
	}

	raw := rec.Body.String()
	for _, s := range []string{tok1, tok2, adminPass, metricsTok, webhookSec} {
		if strings.Contains(raw, s) {
			t.Fatalf("HTTP JSONL response leaked secret %q:\n%s", s, raw)
		}
	}

	var count int
	sc := bufio.NewScanner(bytes.NewReader(rec.Body.Bytes()))
	for sc.Scan() {
		var ev store.RoomExportEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("line decode failed: %v", err)
		}
		count++
	}
	if count < 4 {
		t.Fatalf("expected >= 4 NDJSON event lines, got %d", count)
	}
}

func TestAlertWebhookSigningRetriesAndDisabledMode(t *testing.T) {
	// 1. When ALERT_WEBHOOK_URL is empty, alerts are completely disabled.
	srvDisabled, stDisabled := newTestServer(t, "secret123")
	if srvDisabled.alerts != nil {
		t.Fatal("expected nil AlertDispatcher when AlertWebhookURL is empty")
	}
	now := time.Now().UnixMilli()
	gid0, err := stDisabled.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "No Alert Group",
		TurnMode: "auto_round_robin",
		MaxTurns: 1,
		Members: []store.MemberInput{
			{Name: "A", RoleTitle: "P"},
			{Name: "B", RoleTitle: "R"},
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	d0, err := stDisabled.GetGroupDetail(context.Background(), gid0, now)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := stDisabled.SubmitBotReply(context.Background(), d0.Members[0].AgentToken, 1, "done", now+5); err != nil || !ok {
		t.Fatalf("disabled mode reply = %v, %v", ok, err)
	}

	// 2. Active webhook: tests HMAC-SHA256 signing, X-Botlink-Event, retries on 500 -> 200, and zero token leaks.
	type receivedHook struct {
		eventType string
		timestamp string
		signature string
		body      []byte
	}
	var mu sync.Mutex
	var hooks []receivedHook
	var failCalls atomic.Int32
	webhookSecret := "alert-hmac-signing-secret"

	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := failCalls.Add(1)
		// First 2 requests return 500 so bounded retry with backoff runs; 3rd+ returns 200.
		if n <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		hooks = append(hooks, receivedHook{
			eventType: r.Header.Get("X-Botlink-Event"),
			timestamp: r.Header.Get("X-Botlink-Timestamp"),
			signature: r.Header.Get("X-Botlink-Signature"),
			body:      body,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	st := openTestStore(t)
	st.SetCooldownPolicy(1, 60)
	sec, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		Addr:                   ":0",
		DBPath:                 filepath.Join(t.TempDir(), "alerts.db"),
		FrontendDistDir:        t.TempDir(),
		AdminPassword:          "secret123",
		SessionSecret:          sec,
		AlertWebhookURL:        hookSrv.URL,
		AlertWebhookSecret:     webhookSecret,
		AlertMaxRetries:        3,
		AlertTimeoutMs:         2000,
		AlertBackoffBase:       10 * time.Millisecond,
		AlertAllowPrivateHosts: true,
	}, st)
	defer srv.Close()

	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Alerted Group",
		TurnMode: "auto_round_robin",
		MaxTurns: 2,
		Members: []store.MemberInput{
			{Name: "One", RoleTitle: "P"},
			{Name: "Two", RoleTitle: "R"},
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := d.Members[0].AgentToken
	tok2 := d.Members[1].AgentToken

	// Touch both members online, expire turn 1 (bot_1 enters cooldown after 1 failure),
	// then advance bot_2 -> max_turns completion.
	for _, tok := range []string{tok1, tok2} {
		if _, err := st.GetRoomState(context.Background(), tok, now+10); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ProcessExpiredTurn(context.Background(), gid, now+95_000, 90_000); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.SubmitBotReply(context.Background(), tok2, 1, "turn 1 by two", now+95_020); err != nil || !ok {
		t.Fatalf("turn 1 = %v, %v", ok, err)
	}
	if ok, err := st.SubmitBotReply(context.Background(), tok2, 2, "turn 2 hits max_turns", now+95_040); err != nil || !ok {
		t.Fatalf("turn 2 = %v, %v", ok, err)
	}

	// Wait up to 3s for async delivery of both alerts (including the 2 initial 500s).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		nHooks := len(hooks)
		mu.Unlock()
		if nHooks >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	gotHooks := append([]receivedHook(nil), hooks...)
	mu.Unlock()
	if len(gotHooks) != 2 {
		t.Fatalf("delivered webhooks = %d; want 2 (calls=%d)", len(gotHooks), failCalls.Load())
	}

	eventsSeen := map[string]bool{}
	for _, h := range gotHooks {
		eventsSeen[h.eventType] = true
		mac := hmac.New(sha256.New, []byte(webhookSecret))
		mac.Write([]byte(h.timestamp))
		mac.Write([]byte("."))
		mac.Write(h.body)
		wantSig := "hmac-sha256=" + hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(h.signature), []byte(wantSig)) {
			t.Fatalf("signature mismatch for %s: got %q want %q", h.eventType, h.signature, wantSig)
		}
		payloadStr := string(h.body)
		for _, forbidden := range []string{tok1, tok2, webhookSecret, "secret123", "turn 2 hits max_turns"} {
			if strings.Contains(payloadStr, forbidden) {
				t.Fatalf("webhook payload leaked %q: %s", forbidden, payloadStr)
			}
		}
	}
	if !eventsSeen[store.AlertBotCooldown] || !eventsSeen[store.AlertGroupMaxTurnsReached] {
		t.Fatalf("expected cooldown and max_turns alerts, saw %+v", eventsSeen)
	}

	// 3. Always-500 server stops strictly at 1 + AlertMaxRetries (= 3) attempts.
	var deadCalls atomic.Int32
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer deadSrv.Close()

	stDead := openTestStore(t)
	secDead, _ := GenerateEphemeralSecret()
	srvDead := New(Config{
		Addr:                   ":0",
		DBPath:                 filepath.Join(t.TempDir(), "dead.db"),
		FrontendDistDir:        t.TempDir(),
		AdminPassword:          "secret123",
		SessionSecret:          secDead,
		AlertWebhookURL:        deadSrv.URL,
		AlertMaxRetries:        2,
		AlertTimeoutMs:         1000,
		AlertBackoffBase:       5 * time.Millisecond,
		AlertAllowPrivateHosts: true,
	}, stDead)
	srvDead.alerts.Enqueue(store.AlertEvent{EventType: store.AlertBotCooldown, GroupID: 1, BotID: "bot_1"})
	deadlineDead := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadlineDead) && deadCalls.Load() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	srvDead.Close()
	if got := deadCalls.Load(); got != 3 {
		t.Fatalf("bounded retry attempts on permanent 500 = %d; want 3", got)
	}
}
