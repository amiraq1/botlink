package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	botlink "github.com/amiraq1/botlink/sdk/go"
)

// TestIntegrationParallelFlowThreeBotsWithBotlinkRun launches three concurrent
// SDK botlink.Run runners against a live HTTP test server in "parallel" mode.
// It proves:
//  1. Bot 1 submits its Round-1 reply BEFORE Bots 2 & 3 enter Round 1, yet Bot 2's
//     pre-round ETag returns 304 Not Modified and neither Bot 2 nor Bot 3 receives
//     Bot 1's open-round reply while answering Round 1 (anti-bias isolation).
//  2. Once all three bots submit Round-1 replies, the group advances to Round 2
//     and every bot sees all three Round-1 replies before completing Round 2.
func TestIntegrationParallelFlowThreeBotsWithBotlinkRun(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Parallel Council Integration",
		Topic:    "Evaluate caching trade-offs independently",
		TurnMode: "parallel",
		MaxTurns: 2,
		Members: []store.MemberInput{
			{Name: "BotA", RoleTitle: "Planner"},
			{Name: "BotB", RoleTitle: "Auditor"},
			{Name: "BotC", RoleTitle: "Synthesizer"},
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

	// Mark Bot 1 online first via one read-only GET, then capture Bot 2's ETag
	// BEFORE Bot 1 submits in Round 1 so OnlineNames stays identical across the test.
	c1, err := botlink.NewClient(ts.URL, tokens["bot_1"])
	if err != nil {
		t.Fatalf("NewClient(bot_1): %v", err)
	}
	if _, _, _, err := c1.GetRoomState(context.Background(), ""); err != nil {
		t.Fatalf("initial bot_1 GetRoomState: %v", err)
	}

	c2, err := botlink.NewClient(ts.URL, tokens["bot_2"])
	if err != nil {
		t.Fatalf("NewClient(bot_2): %v", err)
	}
	st2Init, etag2Before, notMod, err := c2.GetRoomState(context.Background(), "")
	if err != nil || notMod || st2Init == nil {
		t.Fatalf("initial bot_2 GetRoomState = (%v, %v, %v)", st2Init, notMod, err)
	}
	if !st2Init.IsYourTurn || st2Init.TurnSeq != 1 || st2Init.TurnMode != "parallel" {
		t.Fatalf("bot_2 initial room = turn:%v seq:%d mode:%q", st2Init.IsYourTurn, st2Init.TurnSeq, st2Init.TurnMode)
	}

	// Gate ensures Bot 2 and Bot 3 do not poll/handle Round 1 until AFTER Bot 1's Round-1 reply
	// has been committed to SQLite, directly testing open-round peer isolation over HTTP + botlink.Run.
	bot1Round1Committed := make(chan struct{})
	var closeBot1Committed sync.Once

	var (
		mu       sync.Mutex
		r1SeenBy = map[string]string{}
		r2SeenBy = map[string]string{}
		runErrs  = make(chan error, 3)
		wg       sync.WaitGroup
	)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	makeHandler := func(botID string) botlink.HandlerFunc {
		return func(_ context.Context, tc *botlink.TurnContext) (string, error) {
			prompt := tc.PromptMessages()
			mu.Lock()
			if tc.State.TurnSeq == 1 {
				r1SeenBy[botID] = prompt
			} else if tc.State.TurnSeq == 2 {
				r2SeenBy[botID] = prompt
			}
			mu.Unlock()
			return fmt.Sprintf("SECRET_%s_R%d: independent perspective for round %d", botID, tc.State.TurnSeq, tc.State.TurnSeq), nil
		}
	}

	// Start Bot 1 first and wait until Round 1's Bot 1 message hits the database (while Bots 2 & 3 haven't replied yet).
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := botlink.Run(ctx, ts.URL, tokens["bot_1"], func(c context.Context, tc *botlink.TurnContext) (string, error) {
			if tc.State.TurnSeq == 1 {
				defer func() {
					go func() {
						deadline := time.Now().Add(3 * time.Second)
						for time.Now().Before(deadline) {
							d, err := st.GetGroupDetail(context.Background(), gid, time.Now().UnixMilli())
							if err == nil && len(d.Messages) >= 1 && d.Messages[0].SenderBotID == "bot_1" {
								closeBot1Committed.Do(func() { close(bot1Round1Committed) })
								return
							}
							time.Sleep(15 * time.Millisecond)
						}
					}()
				}()
			}
			return makeHandler("bot_1")(c, tc)
		}, botlink.WithPollInterval(50*time.Millisecond), botlink.WithSafetyPollInterval(150*time.Millisecond))
		runErrs <- err
	}()

	select {
	case <-bot1Round1Committed:
	case <-ctx.Done():
		t.Fatal("timed out waiting for bot_1 Round-1 reply to commit")
	}

	// Prove Bot 2's ETag from before Bot 1 replied STILL yields 304 Not Modified and zero leak in 200 GET!
	_, _, stillNotMod, err := c2.GetRoomState(ctx, etag2Before)
	if err != nil {
		t.Fatalf("c2 conditional GET: %v", err)
	}
	if !stillNotMod {
		t.Fatal("expected bot_2 ETag to remain 304 Not Modified while round 1 is still open")
	}
	reqLeak := httptest.NewRequest(http.MethodGet, "/api/room/"+tokens["bot_2"], nil)
	recLeak := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recLeak, reqLeak)
	var room2 store.RoomState
	if err := json.Unmarshal(recLeak.Body.Bytes(), &room2); err != nil {
		t.Fatal(err)
	}
	for _, msg := range room2.Messages {
		if strings.Contains(msg.Content, "SECRET_bot_1_R1") {
			t.Fatalf("HTTP GET leaked bot_1 round-1 reply to bot_2 before round completed: %+v", room2.Messages)
		}
	}

	// Launch Bot 2 and Bot 3 now that Bot 1's Round-1 reply is already stored.
	for _, botID := range []string{"bot_2", "bot_3"} {
		id := botID
		wg.Add(1)
		go func() {
			defer wg.Done()
			runErrs <- botlink.Run(ctx, ts.URL, tokens[id], makeHandler(id),
				botlink.WithPollInterval(50*time.Millisecond),
				botlink.WithSafetyPollInterval(150*time.Millisecond),
			)
		}()
	}

	wg.Wait()
	close(runErrs)
	for err := range runErrs {
		if err != nil {
			t.Fatalf("botlink.Run returned error: %v", err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	// Verify Round-1 isolation: neither Bot 2 nor Bot 3 saw Bot 1's Round-1 secret while replying in Round 1.
	for _, peer := range []string{"bot_2", "bot_3"} {
		seen := r1SeenBy[peer]
		if strings.Contains(seen, "SECRET_bot_1_R1") || strings.Contains(seen, "SECRET_bot_2_R1") || strings.Contains(seen, "SECRET_bot_3_R1") {
			t.Fatalf("%s Round-1 handler leaked peer reply from open round 1: %q", peer, seen)
		}
	}
	// Verify Round-2 collective visibility: ALL 3 bots saw ALL 3 Round-1 replies when Round 2 started.
	for _, botID := range []string{"bot_1", "bot_2", "bot_3"} {
		seen := r2SeenBy[botID]
		for _, author := range []string{"bot_1", "bot_2", "bot_3"} {
			needle := fmt.Sprintf("SECRET_%s_R1", author)
			if !strings.Contains(seen, needle) {
				t.Fatalf("%s Round-2 prompt missing revealed Round-1 reply %q (got %q)", botID, needle, seen)
			}
		}
	}

	finalDetail, err := st.GetGroupDetail(context.Background(), gid, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("final GetGroupDetail: %v", err)
	}
	if finalDetail.Group.Status != "completed" {
		t.Fatalf("final status = %s; want completed", finalDetail.Group.Status)
	}
	if len(finalDetail.Messages) != 6 {
		t.Fatalf("final message count = %d; want 6 (3 per round x 2 rounds)", len(finalDetail.Messages))
	}
}
