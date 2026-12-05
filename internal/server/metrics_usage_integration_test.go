package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	botlink "github.com/amiraq1/botlink/sdk/go"
)

func TestPrometheusMetricsAuthFormatAndZeroLeaks(t *testing.T) {
	st := openTestStore(t)
	secret, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatalf("GenerateEphemeralSecret: %v", err)
	}
	srv := New(Config{
		Addr: ":0", DBPath: filepath.Join(t.TempDir(), "x.db"),
		FrontendDistDir: t.TempDir(), AdminPassword: "secret123",
		SessionSecret: secret, MetricsToken: "metrics-scrape-token",
	}, st)
	t.Cleanup(func() { srv.Close() })
	cookie := login(t, srv)

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Secret Prompt Group",
		Topic:    "TopSecretTopic",
		TurnMode: "auto_round_robin",
		MaxTurns: 6,
		Members: []store.MemberInput{
			{Name: "SecretBotAlpha", RoleTitle: "Planner", RolePrompt: "SECRET_ROLE_PROMPT"},
			{Name: "MockBeta", RoleTitle: "Verifier", IsMock: true},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if err := st.SetSharedContext(context.Background(), gid, "CONFIDENTIAL_SHARED_CONTEXT_XYZ", now); err != nil {
		t.Fatalf("SetSharedContext: %v", err)
	}
	d, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := d.Members[0].AgentToken
	pTok, cTok := int64(50), int64(25)
	costMicros := int64(1200)
	cur := "USD"
	if ok, _, _, err := st.SubmitBotReplyWithUsage(context.Background(), tok1, 1, "SENSITIVE_CHAT_CONTENT_DO_NOT_LEAK", store.ReplyUsageInput{
		Tokens: &store.UsageTokens{PromptTokens: &pTok, CompletionTokens: &cTok},
		Cost:   &store.UsageCost{CostMicros: &costMicros, Currency: &cur},
	}, now+15); err != nil || !ok {
		t.Fatalf("SubmitBotReplyWithUsage = %v, %v", ok, err)
	}

	// 1. Unauthenticated /metrics -> 401
	if rec := doReq(t, srv, "GET", "/metrics", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /metrics = %d; want 401", rec.Code)
	}

	// 2. Wrong Bearer token -> 401
	reqBad := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong-token")
	recBad := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("wrong bearer /metrics = %d; want 401", recBad.Code)
	}

	// 3. Valid METRICS_TOKEN -> 200 text/plain; version=0.0.4
	reqTok := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqTok.Header.Set("Authorization", "Bearer metrics-scrape-token")
	recTok := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recTok, reqTok)
	if recTok.Code != http.StatusOK {
		t.Fatalf("token /metrics = %d (%s); want 200", recTok.Code, recTok.Body.String())
	}
	if ct := recTok.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") || !strings.Contains(ct, "version=0.0.4") {
		t.Fatalf("Content-Type = %q; want Prometheus text/plain version=0.0.4", ct)
	}
	body := recTok.Body.String()
	for _, want := range []string{
		"botlink_groups_total{status=\"running\"} 1",
		"botlink_turns_total ",
		"botlink_bot_health{group_id=\"1\",bot_id=\"bot_1\",kind=\"real\",status=\"live\"} 1",
		"botlink_bot_latency_p95_ms{group_id=\"1\",bot_id=\"bot_1\",kind=\"real\"} ",
		"botlink_bot_tokens_total{group_id=\"1\",bot_id=\"bot_1\",kind=\"real\"} 75",
		"botlink_bot_cost_micros_total{group_id=\"1\",bot_id=\"bot_1\",kind=\"real\"} 1200",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing %q in:\n%s", want, body)
		}
	}
	// Never expose tokens, prompts, sharedContext, member names, or conversation content.
	for _, secret := range []string{
		tok1,
		"CONFIDENTIAL_SHARED_CONTEXT_XYZ",
		"SECRET_ROLE_PROMPT",
		"SENSITIVE_CHAT_CONTENT_DO_NOT_LEAK",
		"SecretBotAlpha",
	} {
		if strings.Contains(body, secret) {
			t.Fatalf("/metrics leaked sensitive string %q", secret)
		}
	}

	// 4. Admin session cookie also works when METRICS_TOKEN is empty.
	srvCookieOnly, _ := newTestServer(t, "secret123")
	cOnly := login(t, srvCookieOnly)
	if rec := doReq(t, srvCookieOnly, "GET", "/metrics", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-only unauth /metrics = %d; want 401", rec.Code)
	}
	if rec := doReq(t, srvCookieOnly, "GET", "/metrics", nil, cOnly); rec.Code != http.StatusOK {
		t.Fatalf("cookie-only admin /metrics = %d; want 200", rec.Code)
	}

	// 5. Admin health endpoint returns report + usage and blocks unauthenticated callers.
	if rec := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(gid)+"/health", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /health = %d; want 401", rec.Code)
	}
	recHealth := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(gid)+"/health", nil, cookie)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("admin /health = %d (%s)", recHealth.Code, recHealth.Body.String())
	}
	var report store.GroupHealthReport
	if err := json.Unmarshal(recHealth.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode GroupHealthReport: %v", err)
	}
	if report.Usage == nil || report.Usage.TotalTokens != 75 || report.Usage.CostMicros != 1200 {
		t.Fatalf("report.Usage = %+v; want total=75 cost=1200", report.Usage)
	}
}

func TestReplyUsageContractAndSDKIntegration(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	cookie := login(t, srv)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Usage Integration Group",
		Topic:    "Metered Turns",
		TurnMode: "auto_round_robin",
		MaxTurns: 2,
		Members: []store.MemberInput{
			{Name: "One", RoleTitle: "Worker"},
			{Name: "Two", RoleTitle: "Reviewer"},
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

	// Validate ReplyRequest with tokens & cost against updated reply-request.schema.json.
	reqPayload := map[string]any{
		"expectedTurnSeq": 1,
		"content":         "Metered HTTP reply",
		"tokens": map[string]any{
			"promptTokens":     10,
			"completionTokens": 5,
		},
		"cost": map[string]any{
			"costMicros":    250,
			"currency":      "USD",
			"costBasis":     "usage",
			"costConfirmed": true,
		},
	}
	rawReq, _ := json.Marshal(reqPayload)
	reqVal := decodeJSONValue(t, rawReq)
	if err := reg.validateSchema("schemas/reply-request.schema.json", reg.docs["schemas/reply-request.schema.json"], reqVal, "$"); err != nil {
		t.Fatalf("ReplyRequest with usage violated schema: %v", err)
	}

	// Invalid negative usage returns 400 error contract.
	badRec := doReq(t, srv, "POST", "/api/room/"+tok1+"/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "invalid usage",
		"tokens":          map[string]any{"promptTokens": -5},
	})
	assertErrorContract(t, reg, badRec, http.StatusBadRequest)

	// Run two Go SDK bots where turn 1 is submitted with explicit usage via SetUsage
	// and turn 2 omits usage, proving graceful mixed reporting.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	runBot := func(tok string, withUsage bool) {
		defer wg.Done()
		errCh <- botlink.Run(ctx, ts.URL, tok, func(_ context.Context, tc *botlink.TurnContext) (string, error) {
			if withUsage {
				p, comp := int64(30), int64(20)
				micros := int64(500)
				cur := "USD"
				tc.SetUsage(
					&botlink.UsageTokens{PromptTokens: &p, CompletionTokens: &comp},
					&botlink.UsageCost{CostMicros: &micros, Currency: &cur},
				)
			}
			return "reply turn " + itoa(tc.State.TurnSeq), nil
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(150*time.Millisecond))
	}
	wg.Add(2)
	go runBot(tok1, true)
	go runBot(tok2, false)
	wg.Wait()
	close(errCh)
	for runErr := range errCh {
		if runErr != nil {
			t.Fatalf("botlink.Run error: %v", runErr)
		}
	}

	recHealth := doReq(t, srv, "GET", "/api/admin/groups/"+itoa(gid)+"/health", nil, cookie)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("GET health = %d", recHealth.Code)
	}
	var report store.GroupHealthReport
	if err := json.Unmarshal(recHealth.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Usage == nil || report.Usage.TotalTokens != 50 || report.Usage.CostMicros != 500 || report.Usage.ReportedTurns != 1 {
		t.Fatalf("unexpected SDK aggregated usage = %+v; want total=50 cost=500 reportedTurns=1", report.Usage)
	}
}
