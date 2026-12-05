package botlink_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/server"
	"github.com/amiraq1/botlink/internal/store"
	"github.com/amiraq1/botlink/internal/tools"
	_ "github.com/amiraq1/botlink/internal/tools/builtin"
	botlink "github.com/amiraq1/botlink/sdk/go"
)

// TestIntegrationTwoBotsWithProtocolV1Server runs two live Go SDK Runners
// against an actual BOTLINK server instance, exercising SSE notifications,
// ETag polling, tool calls, expectedTurnSeq deduplication, and clean completion.
func TestIntegrationTwoBotsWithProtocolV1Server(t *testing.T) {
	encKey := []byte("0123456789abcdef0123456789abcdef")
	st, err := store.Open(filepath.Join(t.TempDir(), "sdk_integration.db"), encKey)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now().UnixMilli()
	if err := tools.SyncBuiltinTools(context.Background(), st, now); err != nil {
		t.Fatalf("SyncBuiltinTools: %v", err)
	}

	secret, err := server.GenerateEphemeralSecret()
	if err != nil {
		t.Fatalf("GenerateEphemeralSecret: %v", err)
	}
	srv := server.New(server.Config{
		Addr:            ":0",
		DBPath:          filepath.Join(t.TempDir(), "unused.db"),
		FrontendDistDir: t.TempDir(),
		AdminPassword:   "integration-secret-pass",
		SessionSecret:   secret,
	}, st)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})

	groupID, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:        "Go SDK Integration",
		Description: "Two live bots over Protocol v1",
		Topic:       "Verify SSE and tool calls",
		TurnMode:    "auto_round_robin",
		MaxTurns:    4,
		Members: []store.MemberInput{
			{Name: "Alpha", RoleTitle: "Calculator"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	calcTool, err := st.GetToolByName(context.Background(), "calculate")
	if err != nil {
		t.Fatalf("GetToolByName: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), groupID, "bot_1", calcTool.ID, true, 2); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}

	detail, err := st.GetGroupDetail(context.Background(), groupID, now)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	tokens := map[string]string{}
	for _, m := range detail.Members {
		tokens[m.BotID] = m.AgentToken
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	// Bot 1 (Alpha): calls the builtin 'calculate' tool on its turns and replies.
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_1"], func(ctx context.Context, tc *botlink.TurnContext) (string, error) {
			res, err := tc.CallTool(ctx, "calculate", json.RawMessage(`{"expression":"21 * 2"}`),
				fmt.Sprintf("alpha-turn-%d", tc.State.TurnSeq))
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Alpha computed %s on turn %d", string(res.Result), tc.State.TurnSeq), nil
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(250*time.Millisecond))
		if err != nil {
			errCh <- fmt.Errorf("Alpha runner: %w", err)
		}
	}()

	// Bot 2 (Beta): reads peer-framed messages and replies cleanly.
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_2"], func(ctx context.Context, tc *botlink.TurnContext) (string, error) {
			_ = tc.PromptMessages()
			return fmt.Sprintf("Beta reviewed turn %d", tc.State.TurnSeq), nil
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(250*time.Millisecond))
		if err != nil {
			errCh <- fmt.Errorf("Beta runner: %w", err)
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	finalDetail, err := st.GetGroupDetail(context.Background(), groupID, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("final GetGroupDetail: %v", err)
	}
	if finalDetail.Group.Status != "completed" {
		t.Fatalf("group status = %q; want completed", finalDetail.Group.Status)
	}
	if len(finalDetail.Messages) != 4 {
		t.Fatalf("messages = %d; want 4", len(finalDetail.Messages))
	}
	for i, msg := range finalDetail.Messages {
		if msg.TurnSeq == nil || *msg.TurnSeq != int64(i+1) {
			t.Fatalf("msg[%d].TurnSeq = %v; want %d", i, msg.TurnSeq, i+1)
		}
	}
}
