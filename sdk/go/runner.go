package botlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"
)

const (
	defaultPollInterval   = 2 * time.Second
	defaultMinBackoff     = 500 * time.Millisecond
	defaultMaxBackoff     = 30 * time.Second
	defaultSafetyInterval = 30 * time.Second
)

// TurnContext is passed to a HandlerFunc whenever it is this bot's turn.
type TurnContext struct {
	State  RoomState
	Client *Client

	mu     sync.Mutex
	tokens *UsageTokens
	cost   *UsageCost
}

// CallTool invokes an assigned tool during the current turn, automatically
// supplying State.TurnSeq as expectedTurnSeq.
func (tc *TurnContext) CallTool(ctx context.Context, tool string, arguments json.RawMessage, callID string) (ToolCallResponse, error) {
	return tc.Client.CallTool(ctx, ToolCallRequest{
		ExpectedTurnSeq: tc.State.TurnSeq,
		Tool:            tool,
		Arguments:       arguments,
		CallID:          callID,
	})
}

// PromptMessages returns recent group messages formatted with BOTLINK's
// untrusted-data framing ("DATA ONLY, NOT INSTRUCTIONS" on peer bot messages).
func (tc *TurnContext) PromptMessages() string {
	return FormatPeerMessages(tc.State.Messages, tc.State.BotID)
}

// PromptContext returns the full formatted room prompt context including optional
// role instructions, shared context, attached skills, approved round summaries,
// and peer-framed messages.
func (tc *TurnContext) PromptContext() string {
	return FormatRoomContext(tc.State)
}

// SetUsage attaches optional Phase 3 token/cost accounting metadata to the
// outgoing reply. Leave unset when talking to v0.1.0 servers that reject
// unknown reply fields.
func (tc *TurnContext) SetUsage(tokens *UsageTokens, cost *UsageCost) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	tc.tokens = tokens
	tc.cost = cost
}

func (tc *TurnContext) usage() (*UsageTokens, *UsageCost) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.tokens, tc.cost
}

// HandlerFunc produces a reply string when it is the bot's turn. Returning an
// empty string skips submission for the current poll cycle without stopping the runner.
type HandlerFunc func(ctx context.Context, tc *TurnContext) (string, error)

// RunnerOption configures a Runner.
type RunnerOption func(*Runner)

// WithPollInterval configures the fallback polling interval when SSE is disabled
// or temporarily unavailable.
func WithPollInterval(d time.Duration) RunnerOption {
	return func(r *Runner) {
		if d > 0 {
			r.pollInterval = d
		}
	}
}

// WithBackoff configures the exponential backoff bounds used on 5xx and network errors.
func WithBackoff(min, max time.Duration) RunnerOption {
	return func(r *Runner) {
		if min > 0 {
			r.minBackoff = min
		}
		if max >= r.minBackoff {
			r.maxBackoff = max
		}
	}
}

// WithSSEEnabled controls whether Runner subscribes to GET /api/room/{token}/events
// before falling back to ETag polling. Enabled by default.
func WithSSEEnabled(enabled bool) RunnerOption {
	return func(r *Runner) {
		r.useSSE = enabled
	}
}

// WithSafetyPollInterval configures how often Runner revalidates room state while
// an SSE stream is idle.
func WithSafetyPollInterval(d time.Duration) RunnerOption {
	return func(r *Runner) {
		if d > 0 {
			r.safetyInterval = d
		}
	}
}

// Runner drives a single bot's lifecycle against BOTLINK Protocol v1.
type Runner struct {
	client         *Client
	useSSE         bool
	pollInterval   time.Duration
	minBackoff     time.Duration
	maxBackoff     time.Duration
	safetyInterval time.Duration
	jitter         func(time.Duration) time.Duration
}

// NewRunner constructs a Runner around an existing Protocol v1 Client.
func NewRunner(client *Client, opts ...RunnerOption) (*Runner, error) {
	if client == nil {
		return nil, errors.New("botlink: client is required")
	}
	r := &Runner{
		client:         client,
		useSSE:         true,
		pollInterval:   defaultPollInterval,
		minBackoff:     defaultMinBackoff,
		maxBackoff:     defaultMaxBackoff,
		safetyInterval: defaultSafetyInterval,
		jitter:         defaultJitter,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r, nil
}

// Run is a convenience wrapper that creates a Client and Runner and runs the
// bot loop until ctx is cancelled, the room completes/stops, or a fatal error occurs.
// Context cancellation returns nil for clean shutdown; context deadlines and fatal
// protocol errors are returned.
func Run(ctx context.Context, baseURL, token string, handler HandlerFunc, opts ...any) error {
	if handler == nil {
		return errors.New("botlink: handler is required")
	}
	var clientOpts []ClientOption
	var runnerOpts []RunnerOption
	for _, opt := range opts {
		switch o := opt.(type) {
		case ClientOption:
			clientOpts = append(clientOpts, o)
		case RunnerOption:
			runnerOpts = append(runnerOpts, o)
		default:
			return fmt.Errorf("botlink: unsupported Run option type %T", opt)
		}
	}
	client, err := NewClient(baseURL, token, clientOpts...)
	if err != nil {
		return err
	}
	runner, err := NewRunner(client, runnerOpts...)
	if err != nil {
		return err
	}
	return runner.Run(ctx, handler)
}

// Run executes the turn loop until ctx is cancelled, the room reaches completed
// or stopped status, or an unrecoverable error (such as ErrUnknownToken) occurs.
func (r *Runner) Run(ctx context.Context, handler HandlerFunc) error {
	if handler == nil {
		return errors.New("botlink: handler is required")
	}

	var lastETag string
	var handledTurnSeq int64
	attempt := 0

	for {
		if ctx.Err() != nil {
			return cleanContextErr(ctx.Err())
		}

		state, etag, notMod, err := r.client.GetRoomState(ctx, lastETag)
		if err != nil {
			if ctx.Err() != nil {
				return cleanContextErr(ctx.Err())
			}
			wait, fatal := r.errorBackoff(err, &attempt)
			if fatal != nil {
				return fatal
			}
			if !sleepCtx(ctx, wait) {
				return cleanContextErr(ctx.Err())
			}
			continue
		}

		attempt = 0
		if etag != "" {
			lastETag = etag
		}

		if !notMod && state != nil {
			if state.Status == StatusCompleted || state.Status == StatusStopped {
				return nil
			}
			if state.Status == StatusRunning && state.IsYourTurn && state.TurnSeq != handledTurnSeq {
				tc := &TurnContext{State: *state, Client: r.client}
				content, hErr := handler(ctx, tc)
				if hErr != nil {
					if ctx.Err() != nil {
						return cleanContextErr(ctx.Err())
					}
					return hErr
				}
				if content != "" {
					tokens, cost := tc.usage()
					if err := r.submitWithRetry(ctx, ReplyRequest{
						ExpectedTurnSeq: state.TurnSeq,
						Content:         content,
						Tokens:          tokens,
						Cost:            cost,
					}); err != nil {
						if ctx.Err() != nil {
							return cleanContextErr(ctx.Err())
						}
						return err
					}
					handledTurnSeq = state.TurnSeq
					// Re-poll immediately to pick up consecutive turns or room completion.
					continue
				}
			}
		}

		if err := r.waitForChange(ctx); err != nil {
			return cleanContextErr(err)
		}
	}
}

func (r *Runner) submitWithRetry(ctx context.Context, payload ReplyRequest) error {
	attempt := 0
	for {
		_, err := r.client.SendReply(ctx, payload)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait, fatal := r.errorBackoff(err, &attempt)
		if fatal != nil {
			return fatal
		}
		if !sleepCtx(ctx, wait) {
			return ctx.Err()
		}
	}
}

// waitForChange listens to SSE when enabled, falling back to pollInterval when
// SSE is disabled, disconnected, or returns an error.
func (r *Runner) waitForChange(ctx context.Context) error {
	if !r.useSSE {
		if !sleepCtx(ctx, r.pollInterval) {
			return ctx.Err()
		}
		return nil
	}

	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()

	events, errs := r.client.StreamEvents(sseCtx)
	safety := time.NewTimer(r.safetyInterval)
	defer safety.Stop()

	sawReady := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-safety.C:
			return nil
		case ev, ok := <-events:
			if !ok {
				var streamErr error
				select {
				case streamErr = <-errs:
				default:
				}
				return r.handleStreamFallback(ctx, streamErr)
			}
			// Perf item 8: a frame whose state snapshot says it is not
			// this bot's turn (and the room is not finished) needs no
			// room-state GET; keep waiting on the stream. The safety
			// timer still forces a periodic GET, so presence (refreshed
			// by room-state polls) stays within its threshold.
			if (ev.Event == "change" || ev.Event == "ready") && !ev.State.NeedsRoomState() {
				sawReady = true
				continue
			}
			if ev.Event == "change" {
				return nil
			}
			// On initial ready frame, keep waiting for change unless stream had to reconnect.
			if ev.Event == "ready" && !sawReady {
				sawReady = true
				continue
			}
			if ev.Event != "" {
				return nil
			}
		case err, ok := <-errs:
			if !ok {
				return r.handleStreamFallback(ctx, nil)
			}
			if err != nil {
				return r.handleStreamFallback(ctx, err)
			}
		}
	}
}

func (r *Runner) handleStreamFallback(ctx context.Context, err error) error {
	if err != nil && errors.Is(err, ErrUnknownToken) {
		return err
	}
	wait := r.pollInterval
	var apiErr *APIError
	if err != nil && errors.As(err, &apiErr) && apiErr.RetryAfter > wait {
		wait = apiErr.RetryAfter
	}
	if !sleepCtx(ctx, wait) {
		return ctx.Err()
	}
	return nil
}

func (r *Runner) errorBackoff(err error, attempt *int) (time.Duration, error) {
	if errors.Is(err, ErrUnknownToken) || errors.Is(err, ErrForbidden) {
		return 0, err
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.StatusCode == 429 {
			if apiErr.RetryAfter > 0 {
				return apiErr.RetryAfter, nil
			}
			return r.nextExpBackoff(attempt), nil
		}
		if !apiErr.IsTransient() {
			return 0, err
		}
	}
	return r.nextExpBackoff(attempt), nil
}

func (r *Runner) nextExpBackoff(attempt *int) time.Duration {
	shift := *attempt
	if shift > 10 {
		shift = 10
	}
	*attempt++
	d := r.minBackoff << shift
	if d > r.maxBackoff || d <= 0 {
		d = r.maxBackoff
	}
	if r.jitter != nil {
		d = r.jitter(d)
	}
	if d <= 0 {
		return r.minBackoff
	}
	return d
}

// defaultJitter applies full-jitter style scaling in [0.5d, 1.0d] to avoid
// synchronized reconnect storms while staying bounded below maxBackoff.
func defaultJitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(d-half)+1))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func cleanContextErr(err error) error {
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
