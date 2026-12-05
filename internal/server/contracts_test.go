package server

import (
	"context"
	"log"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

// RunEventBrokerContractTests executes the shared behavioral contract for any
// EventBroker implementation (in-memory default or future distributed backends).
func RunEventBrokerContractTests(t *testing.T, newBroker func(maxTotal, maxPerGroup int) EventBroker) {
	t.Helper()

	t.Run("subscribe_publish_and_group_isolation", func(t *testing.T) {
		b := newBroker(16, 4)
		defer b.CloseAll()

		sub1, ok := b.Subscribe(101)
		if !ok || sub1 == nil {
			t.Fatal("Subscribe(101) = false; want true")
		}
		sub2, ok := b.Subscribe(202)
		if !ok || sub2 == nil {
			t.Fatal("Subscribe(202) = false; want true")
		}
		if got := b.TotalSubscribers(); got != 2 {
			t.Fatalf("TotalSubscribers = %d; want 2", got)
		}

		// Publish to group 101 must wake sub1 and must not wake sub2.
		b.Publish(101)
		select {
		case <-sub1.Events():
		case <-time.After(500 * time.Millisecond):
			t.Fatal("sub1 timed out waiting for publish on group 101")
		}
		select {
		case <-sub2.Events():
			t.Fatal("sub2 received event for unrelated group 101")
		default:
		}

		// Coalescing: rapid back-to-back publishes must not block and wake once unread.
		for i := 0; i < 10; i++ {
			b.Publish(202)
		}
		select {
		case <-sub2.Events():
		case <-time.After(500 * time.Millisecond):
			t.Fatal("sub2 timed out waiting for coalesced publish")
		}
	})

	t.Run("unsubscribe_closes_channel_and_frees_capacity", func(t *testing.T) {
		b := newBroker(4, 2)
		defer b.CloseAll()

		s1, ok := b.Subscribe(1)
		if !ok {
			t.Fatal("Subscribe #1 failed")
		}
		s2, ok := b.Subscribe(1)
		if !ok {
			t.Fatal("Subscribe #2 failed")
		}
		// Per-group cap reached.
		if extra, ok := b.Subscribe(1); ok || extra != nil {
			t.Fatal("expected per-group capacity enforcement")
		}

		b.Unsubscribe(1, s1)
		b.Unsubscribe(1, s1) // idempotent repeat must be safe

		select {
		case <-s1.Closing():
		default:
			t.Fatal("Unsubscribe did not close Closing() channel")
		}
		if got := b.TotalSubscribers(); got != 1 {
			t.Fatalf("TotalSubscribers after Unsubscribe = %d; want 1", got)
		}

		// Slot freed in group 1; global cap (4) can also fill remaining slots.
		s3, ok := b.Subscribe(1)
		if !ok {
			t.Fatal("Subscribe #3 after Unsubscribe failed")
		}
		_, ok = b.Subscribe(2)
		_, _ = b.Subscribe(3)
		if !ok {
			t.Fatal("Subscribe group 2 failed")
		}
		if b.TotalSubscribers() != 4 {
			t.Fatalf("TotalSubscribers = %d; want 4", b.TotalSubscribers())
		}
		if over, ok := b.Subscribe(4); ok || over != nil {
			t.Fatal("expected global maxTotal capacity enforcement")
		}

		b.CloseAll()
		select {
		case <-s2.Closing():
		default:
			t.Fatal("CloseAll did not close active s2")
		}
		select {
		case <-s3.Closing():
		default:
			t.Fatal("CloseAll did not close active s3")
		}
		if got := b.TotalSubscribers(); got != 0 {
			t.Fatalf("TotalSubscribers after CloseAll = %d; want 0", got)
		}
	})

	t.Run("concurrent_publish_subscribe_unsubscribe", func(t *testing.T) {
		b := newBroker(128, 32)
		defer b.CloseAll()

		var wg sync.WaitGroup
		for i := 0; i < 24; i++ {
			wg.Add(1)
			go func(gid int64) {
				defer wg.Done()
				sub, ok := b.Subscribe(gid)
				if !ok {
					return
				}
				b.Publish(gid)
				b.Publish(gid)
				b.Unsubscribe(gid, sub)
			}(int64(i % 4))
		}
		wg.Wait()
		if got := b.TotalSubscribers(); got != 0 {
			t.Fatalf("TotalSubscribers after concurrent cleanup = %d; want 0", got)
		}
	})
}

// RunTurnSchedulerContractTests executes the shared behavioral contract for any
// TurnScheduler implementation.
func RunTurnSchedulerContractTests(t *testing.T, newSched func(st *store.Store, timeoutMs func() int64, clock func() int64) TurnScheduler) {
	t.Helper()

	t.Run("executes_due_turn_and_stops_cleanly_on_cancel", func(t *testing.T) {
		st := openTestStore(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		delaySec := int64(1)
		now := time.Now().UnixMilli()
		gid, err := st.CreateGroup(ctx, store.CreateGroupInput{
			Name:         "SchedulerContract",
			TurnMode:     "auto_round_robin",
			MaxTurns:     10,
			MockDelaySec: &delaySec,
			Members: []store.MemberInput{
				{Name: "Human", AccentColor: "#3B82F6"},
				{Name: "Mocky", AccentColor: "#A855F7", IsMock: true},
			},
		}, now)
		if err != nil {
			t.Fatalf("CreateGroup: %v", err)
		}
		d, err := st.GetGroupDetail(ctx, gid, now)
		if err != nil {
			t.Fatal(err)
		}
		tok1 := d.Members[0].AgentToken
		if _, err := st.GetRoomState(ctx, tok1, now); err != nil {
			t.Fatal(err)
		}

		sched := newSched(st, func() int64 { return 90_000 }, nil)
		done := make(chan struct{})
		go func() {
			defer close(done)
			sched.Run(ctx)
		}()

		if ok, err := st.SubmitBotReply(ctx, tok1, 1, "kickoff", time.Now().UnixMilli()); err != nil || !ok {
			t.Fatalf("SubmitBotReply = %v, %v", ok, err)
		}
		sched.Wake()

		eventually(t, 4*time.Second, 20*time.Millisecond, func() bool {
			due, err := st.NextDue(ctx, gid, time.Now().UnixMilli(), 90_000)
			return err == nil && due.Kind != "mock"
		})

		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("TurnScheduler.Run did not exit promptly after context cancel")
		}
		// Wake after exit must never block.
		sched.Wake()
	})
}

// RunRateLimiterContractTests executes the shared behavioral contract for any
// RateLimiter implementation.
func RunRateLimiterContractTests(t *testing.T, newLimiter func(limit int, window time.Duration, maxKeys int) RateLimiter) {
	t.Helper()

	t.Run("window_limit_isolation_and_reset", func(t *testing.T) {
		lim := newLimiter(3, 10*time.Second, 64)
		t0 := time.Unix(1000, 0)

		for i := 0; i < 3; i++ {
			ok, retry := lim.Allow("ip-a", t0.Add(time.Duration(i)*time.Second))
			if !ok || retry != 0 {
				t.Fatalf("attempt %d allowed = (%v, %d); want (true, 0)", i+1, ok, retry)
			}
		}
		if ok, retry := lim.Allow("ip-a", t0.Add(3*time.Second)); ok || retry < 1 {
			t.Fatalf("4th attempt = (%v, %d); want (false, >=1)", ok, retry)
		}
		// Other keys remain independent.
		if ok, _ := lim.Allow("ip-b", t0.Add(3*time.Second)); !ok {
			t.Fatal("independent key ip-b was unexpectedly denied")
		}
		// Window expires cleanly.
		if ok, _ := lim.Allow("ip-a", t0.Add(11*time.Second)); !ok {
			t.Fatal("ip-a still denied after window elapsed")
		}
	})

	t.Run("check_is_read_only_and_hit_consumes_quota", func(t *testing.T) {
		lim := newLimiter(2, time.Minute, 32)
		t0 := time.Unix(2000, 0)

		for i := 0; i < 5; i++ {
			if ok, _ := lim.Check("bad-ip", t0); !ok {
				t.Fatalf("Check(%d) consumed quota", i)
			}
		}
		lim.Hit("bad-ip", t0)
		if ok, _ := lim.Check("bad-ip", t0); !ok {
			t.Fatal("Check denied after 1 Hit with limit=2")
		}
		lim.Hit("bad-ip", t0)
		if ok, retry := lim.Check("bad-ip", t0); ok || retry < 1 {
			t.Fatalf("Check after 2 Hits = (%v, %d); want (false, >=1)", ok, retry)
		}
		if ok, _ := lim.Allow("bad-ip", t0); ok {
			t.Fatal("Allow succeeded after quota exhausted via Hit")
		}
	})

	t.Run("bounded_keys_and_concurrency", func(t *testing.T) {
		lim := newLimiter(5, time.Minute, 8)
		t0 := time.Unix(3000, 0)
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				key := "k-" + itoa(int64(idx))
				_, _ = lim.Allow(key, t0)
				_, _ = lim.Check(key, t0)
				lim.Hit(key, t0)
			}(i)
		}
		wg.Wait()
	})
}

func TestInMemoryEventBrokerContract(t *testing.T) {
	RunEventBrokerContractTests(t, NewInMemoryEventBroker)
}

func TestInMemoryTurnSchedulerContract(t *testing.T) {
	RunTurnSchedulerContractTests(t, func(st *store.Store, timeoutMs func() int64, clock func() int64) TurnScheduler {
		return NewInMemoryTurnScheduler(st, timeoutMs, log.New(log.Writer(), "test-sched: ", 0), clock, nil)
	})
}

func TestInMemoryRateLimiterContract(t *testing.T) {
	RunRateLimiterContractTests(t, NewInMemoryRateLimiter)
}

type stubRateLimiter struct {
	allowCalls atomic.Int32
}

func (s *stubRateLimiter) Allow(string, time.Time) (bool, int) {
	s.allowCalls.Add(1)
	return true, 0
}
func (s *stubRateLimiter) Check(string, time.Time) (bool, int) { return true, 0 }
func (s *stubRateLimiter) Hit(string, time.Time)               {}

type stubScheduler struct {
	wakes atomic.Int32
}

func (s *stubScheduler) Wake()                   { s.wakes.Add(1) }
func (s *stubScheduler) Run(ctx context.Context) { <-ctx.Done() }

func TestServerAcceptsCustomPluggableImplementations(t *testing.T) {
	st := openTestStore(t)
	secret, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatal(err)
	}
	broker := NewInMemoryEventBroker(4, 2)
	sched := &stubScheduler{}
	ipLimiter := &stubRateLimiter{}

	srv := New(Config{
		Addr:            ":0",
		DBPath:          filepath.Join(t.TempDir(), "plug.db"),
		FrontendDistDir: t.TempDir(),
		AdminPassword:   "secret123",
		SessionSecret:   secret,
		EventBroker:     broker,
		TurnScheduler:   sched,
		RoomIPLimiter:   ipLimiter,
	}, st)
	defer srv.Close()

	now := time.Now().UnixMilli()
	gid, err := st.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "Plugged",
		TurnMode: "auto_round_robin",
		MaxTurns: 4,
		Members: []store.MemberInput{
			{Name: "A", RoleTitle: "P"},
			{Name: "B", RoleTitle: "R"},
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}

	if rec := doReq(t, srv, "GET", "/api/room/"+d.Members[0].AgentToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET room = %d", rec.Code)
	}
	if ipLimiter.allowCalls.Load() == 0 {
		t.Fatal("custom RoomIPLimiter was not invoked by Server")
	}
	if sched.wakes.Load() == 0 {
		t.Fatal("custom TurnScheduler.Wake was not invoked on group change")
	}
}
