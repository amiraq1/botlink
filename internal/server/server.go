// Package server is the unified Go HTTP server: REST API + static React
// frontend + health check, in one binary.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amiraq1/botlink/internal/agent"
	"github.com/amiraq1/botlink/internal/store"
)

type Config struct {
	Addr            string // e.g. ":8080"
	DBPath          string
	FrontendDistDir string
	AdminPassword   string
	SessionSecret   []byte
	// SessionSecretEphemeral is true when the secret was generated at
	// startup because SESSION_SECRET was unset (dev only).
	SessionSecretEphemeral bool
	// TrustedProxyHeader names a header set by the edge (e.g. Fly-Client-IP).
	TrustedProxyHeader string
	// TrustedProxies are CIDRs allowed to forward X-Forwarded-For.
	TrustedProxies []*net.IPNet
	// TrustHeaderAlways skips the peer check; only enable when every
	// request is guaranteed to pass through the trusted edge.
	TrustHeaderAlways bool
	// ClientIPHeader, when non-empty, tells clientIP to extract the client
	// identity strictly from this request header (e.g. X-Real-IP on Railway).
	ClientIPHeader string
	// ClientIPHeaderTrustAlways accepts ClientIPHeader from any peer. Only set it
	// when the platform edge always overwrites that header and the app port is not
	// reachable around the edge (Railway). Otherwise the header is accepted only
	// from TrustedProxies.
	ClientIPHeaderTrustAlways bool
	TurnTimeoutSec            int64
	// AgentMaxConcurrency bounds simultaneous managed-agent provider calls.
	// Zero uses the runner default.
	AgentMaxConcurrency int
	// ProviderBaseURL overrides the provider origin for local integration
	// tests with a fake provider. Ignored in production.
	ProviderBaseURL string
	// MetricsToken optionally authorizes GET /metrics via Bearer or X-Metrics-Token
	// in addition to the standard admin session cookie.
	MetricsToken string
	// AlertWebhookURL enables optional asynchronous signed alerts when set.
	AlertWebhookURL string
	// AlertWebhookSecret sets the HMAC-SHA256 signing key (X-Botlink-Signature).
	AlertWebhookSecret string
	// AlertMaxRetries sets transient failure retry attempts (default 3; -1 disables).
	AlertMaxRetries int
	// AlertTimeoutMs overrides the per-attempt webhook HTTP timeout (default 5000ms).
	AlertTimeoutMs int64
	// AlertBackoffBase overrides exponential retry delay base (useful in tests).
	AlertBackoffBase time.Duration
	// AlertAllowPrivateHosts permits loopback/private webhook destinations in non-production.
	AlertAllowPrivateHosts bool
	// Optional pluggable implementations for testing or future external backends.
	// When nil, default bounded in-memory implementations are used.
	EventBroker     EventBroker
	TurnScheduler   TurnScheduler
	RoomGETLimiter  RateLimiter
	RoomPOSTLimiter RateLimiter
	RoomIPLimiter   RateLimiter
	BadTokenLimiter RateLimiter
	ToolCallLimiter RateLimiter
	// Production indicates the server is running in production mode (enforcing secure cookies).
	Production bool
	// CookieSecure explicitly forces the Secure attribute on cookies.
	CookieSecure bool
	// Logger, when provided, overrides the default logger (useful for tests to capture output race-free).
	Logger *log.Logger
	// Clock, when provided, overrides the millisecond time source for testing.
	Clock func() int64
}

type activeToolExecution struct {
	groupID    int64
	botID      string
	turnSeq    int64
	turnEpoch  int64
	toolCallID int64
	cancel     context.CancelFunc
}

type Server struct {
	cfg           Config
	store         *store.Store
	mux           *http.ServeMux
	log           *log.Logger
	adminPassword string
	sessionSecret []byte
	metricsToken  string
	clock         func() int64

	clientIPHeader            string
	clientIPHeaderTrustAlways bool
	trustedProxyHeader        string
	trustedProxies            []*net.IPNet
	trustHeaderAlways         bool
	production                bool
	cookieSecure              bool

	loginMu      sync.Mutex
	loginAttempt map[string][]time.Time
	loginGlobal  []time.Time
	loginPruneAt time.Time

	lastLoginSaturationLog time.Time
	saturationLogMu        sync.Mutex

	roomGETLimiter  RateLimiter
	roomPOSTLimiter RateLimiter
	roomIPLimiter   RateLimiter
	badTokenLimiter RateLimiter
	toolCallLimiter RateLimiter
	noteLimiter     RateLimiter

	webhookClient *SafeWebhookClient

	// llmTransport is the transport used for provider requests. It is nil in
	// production (the provider builds a hardened default) and is only set by
	// tests to use a fake provider. It never carries a configurable origin.
	llmTransport    http.RoundTripper
	providerBaseURL string

	toolCancelsMu   sync.Mutex
	activeToolExecs map[int64]activeToolExecution

	broker       EventBroker
	sched        TurnScheduler
	agentRunner  *agent.Runner
	alerts       *AlertDispatcher
	streamCtx    context.Context
	streamCancel context.CancelFunc

	onBeforeGetRoomState     func()      // hook for testing concurrent token mutation
	onBeforeRegisterToolExec func(int64) // hook for testing pre-registration race
	onBeforeMarkToolStarted  func(int64) // hook for testing pre-start cancellation race
}

const (
	maxEventSubscribers         = 512
	maxEventSubscribersPerGroup = 128
	streamHeartbeat             = 20 * time.Second
	streamLifetime              = 2 * time.Minute
	streamWriteDeadline         = 30 * time.Second
	streamRetryMs               = 3000
)

func New(cfg Config, st *store.Store) *Server {
	clock := cfg.Clock
	if clock == nil {
		clock = func() int64 { return time.Now().UnixMilli() }
	}
	logger := cfg.Logger
	providerBaseURL := cfg.ProviderBaseURL
	if cfg.Production {
		providerBaseURL = ""
	}
	if logger == nil {
		logger = log.New(os.Stdout, "botlink: ", log.LstdFlags)
	}
	s := &Server{
		cfg:                       cfg,
		store:                     st,
		mux:                       http.NewServeMux(),
		log:                       logger,
		adminPassword:             cfg.AdminPassword,
		sessionSecret:             cfg.SessionSecret,
		metricsToken:              strings.TrimSpace(cfg.MetricsToken),
		clock:                     clock,
		clientIPHeader:            cfg.ClientIPHeader,
		clientIPHeaderTrustAlways: cfg.ClientIPHeaderTrustAlways,
		trustedProxyHeader:        cfg.TrustedProxyHeader,
		trustedProxies:            cfg.TrustedProxies,
		trustHeaderAlways:         cfg.TrustHeaderAlways,
		production:                cfg.Production,
		cookieSecure:              cfg.CookieSecure,
		providerBaseURL:           providerBaseURL,
		loginAttempt:              map[string][]time.Time{},
		roomGETLimiter:            orRateLimiter(cfg.RoomGETLimiter, func() RateLimiter { return newWindowLimiter(60, time.Minute, 8192) }),
		roomPOSTLimiter:           orRateLimiter(cfg.RoomPOSTLimiter, func() RateLimiter { return newWindowLimiter(10, time.Minute, 8192) }),
		roomIPLimiter:             orRateLimiter(cfg.RoomIPLimiter, func() RateLimiter { return newWindowLimiter(180, time.Minute, 8192) }),
		badTokenLimiter:           orRateLimiter(cfg.BadTokenLimiter, func() RateLimiter { return newWindowLimiter(15, time.Minute, 4096) }),
		toolCallLimiter:           orRateLimiter(cfg.ToolCallLimiter, func() RateLimiter { return newWindowLimiter(20, time.Minute, 8192) }),
		noteLimiter:               newWindowLimiter(6, time.Minute, 4096),
		webhookClient:             NewSafeWebhookClient(AllowPrivateHostsConfig(), AllowHTTPConfig(cfg.Production), 15*time.Second),
		activeToolExecs:           make(map[int64]activeToolExecution),
	}
	s.streamCtx, s.streamCancel = context.WithCancel(context.Background())
	if cfg.EventBroker != nil {
		s.broker = cfg.EventBroker
	} else {
		s.broker = newEventBroker(maxEventSubscribers, maxEventSubscribersPerGroup)
	}
	if cfg.TurnScheduler != nil {
		s.sched = cfg.TurnScheduler
	} else {
		s.sched = newTurnScheduler(st, s.turnTimeoutMs, s.log, s.clock, nil)
	}
	s.agentRunner = agent.NewRunner(st, agent.Config{
		MaxConcurrency: cfg.AgentMaxConcurrency,
		TurnTimeoutMs:  cfg.TurnTimeoutSec * 1000,
		Transport:      s.llmTransport,
		BaseURL:        s.providerBaseURL,
		Clock:          s.clock,
		Logger:         s.log,
	})
	s.alerts = newAlertDispatcher(s.streamCtx, cfg, s.log)
	st.SetChangeHook(s.onGroupChange)
	st.SetToolCancelHook(s.cancelToolCallsByIDs)
	st.SetAlertHook(func(ev store.AlertEvent) {
		if s.alerts != nil {
			s.alerts.Enqueue(ev)
		}
	})
	if len(s.trustedProxies) == 0 {
		s.trustedProxies = parseCIDRs(DefaultTrustedProxies)
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.gzipMiddleware(s.securityHeaders(s.mux))
}

// Close stops live event streams and releases their subscriptions. Call it
// before http.Server.Shutdown so graceful shutdown is not held open.
func (s *Server) Close() {
	s.cancelAllToolExecutions()
	if s.agentRunner != nil {
		s.agentRunner.Close()
	}
	if s.streamCancel != nil {
		s.streamCancel()
	}
	if s.alerts != nil {
		s.alerts.Wait()
	}
	if s.broker != nil {
		s.broker.CloseAll()
	}
}

func (s *Server) onGroupChange(groupID int64) {
	s.broker.Publish(groupID)
	s.sched.Wake()
	if s.agentRunner != nil {
		s.agentRunner.Wake()
	}
}

func orRateLimiter(custom RateLimiter, fallback func() RateLimiter) RateLimiter {
	if custom != nil {
		return custom
	}
	return fallback()
}

func (s *Server) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	// Auth (public).
	s.mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/auth/me", s.handleMe)

	// Public agent room: never requires auth, never leaks tokens.
	s.mux.HandleFunc("GET /api/room/{token}", s.handleRoomState)
	s.mux.HandleFunc("POST /api/room/{token}/reply", s.handleRoomReply)
	s.mux.HandleFunc("POST /api/room/{token}/note", s.handleRoomNote)
	s.mux.HandleFunc("POST /api/room/{token}/tool-call", s.handleRoomToolCall)
	s.mux.HandleFunc("GET /api/room/{token}/events", s.handleRoomEvents)

	// Admin API: cookie auth enforced on every route.
	s.mux.HandleFunc("GET /api/admin/groups", s.requireAdmin(s.handleListGroups))
	s.mux.HandleFunc("POST /api/admin/groups", s.requireAdmin(s.handleCreateGroup))
	s.mux.HandleFunc("GET /api/admin/groups/{id}", s.requireAdmin(s.handleGetGroup))
	s.mux.HandleFunc("DELETE /api/admin/groups/{id}", s.requireAdmin(s.handleDeleteGroup))
	s.mux.HandleFunc("GET /api/admin/groups/{id}/health", s.requireAdmin(s.handleGetGroupHealth))
	s.mux.HandleFunc("GET /api/admin/groups/{id}/runs", s.requireAdmin(s.handleListGroupRuns))
	s.mux.HandleFunc("GET /api/admin/runs/{runId}/turns", s.requireAdmin(s.handleListRunTurns))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/budget", s.requireAdmin(s.handleSetGroupBudget))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/policy", s.requireAdmin(s.handleSetGroupPolicy))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/moderate-stop", s.requireAdmin(s.handleModerateStop))
	s.mux.HandleFunc("GET /api/admin/policies", s.requireAdmin(s.handleListPolicies))
	s.mux.HandleFunc("GET /api/admin/templates", s.requireAdmin(s.handleListTemplates))
	s.mux.HandleFunc("GET /api/admin/templates/{slug}", s.requireAdmin(s.handleGetTemplate))
	s.mux.HandleFunc("POST /api/admin/groups/from-template", s.requireAdmin(s.handleCreateGroupFromTemplate))
	s.mux.HandleFunc("GET /api/admin/personas", s.requireAdmin(s.handleListPersonas))
	s.mux.HandleFunc("POST /api/admin/personas", s.requireAdmin(s.handleCreatePersona))
	s.mux.HandleFunc("GET /api/admin/personas/{id}", s.requireAdmin(s.handleGetPersona))
	s.mux.HandleFunc("PATCH /api/admin/personas/{id}", s.requireAdmin(s.handleUpdatePersona))
	s.mux.HandleFunc("DELETE /api/admin/personas/{id}", s.requireAdmin(s.handleDeletePersona))
	s.mux.HandleFunc("POST /api/admin/policies", s.requireAdmin(s.handleCreatePolicy))
	s.mux.HandleFunc("GET /api/admin/groups/{id}/events.jsonl", s.requireAdmin(s.handleExportGroupEventsJSONL))
	s.mux.HandleFunc("GET /api/admin/groups/{id}/events", s.requireAdmin(s.handleGroupEvents))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/leader-message", s.requireAdmin(s.handleLeaderMessage))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/skip", s.requireAdmin(s.handleSkip))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/pause", s.requireAdmin(s.handlePause))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/resume", s.requireAdmin(s.handleResume))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/stop", s.requireAdmin(s.handleStop))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/turn-mode", s.requireAdmin(s.handleSetTurnMode))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/max-turns", s.requireAdmin(s.handleSetMaxTurns))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/members", s.requireAdmin(s.handleAddMember))
	s.mux.HandleFunc("DELETE /api/admin/groups/{id}/members/{botId}", s.requireAdmin(s.handleRemoveMember))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/members/{botId}/rotate-token", s.requireAdmin(s.handleRotateToken))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/members/{botId}/role-prompt", s.requireAdmin(s.handleSetMemberRolePrompt))
	s.mux.HandleFunc("PUT /api/admin/groups/{id}/shared-context", s.requireAdmin(s.handleSetSharedContext))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/skills", s.requireAdmin(s.handleUpsertGroupSkill))
	s.mux.HandleFunc("DELETE /api/admin/groups/{id}/skills/{skillId}", s.requireAdmin(s.handleDeleteGroupSkill))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/summaries", s.requireAdmin(s.handleApproveRoundSummary))
	s.mux.HandleFunc("POST /api/admin/sessions/revoke-all", s.requireAdmin(s.handleRevokeAllSessions))
	s.mux.HandleFunc("POST /api/admin/backup/export", s.requireAdmin(s.handleBackupExport))
	s.mux.HandleFunc("POST /api/admin/backup/restore", s.requireAdmin(s.handleBackupRestore))

	// Tools Management (admin)
	s.mux.HandleFunc("GET /api/admin/tools", s.requireAdmin(s.handleListTools))
	s.mux.HandleFunc("POST /api/admin/tools", s.requireAdmin(s.handleCreateTool))
	s.mux.HandleFunc("GET /api/admin/tools/{toolId}", s.requireAdmin(s.handleGetTool))
	s.mux.HandleFunc("PUT /api/admin/tools/{toolId}", s.requireAdmin(s.handleUpdateTool))
	s.mux.HandleFunc("POST /api/admin/tools/{toolId}/enable", s.requireAdmin(s.handleEnableTool))
	s.mux.HandleFunc("DELETE /api/admin/tools/{toolId}", s.requireAdmin(s.handleDeleteTool))
	s.mux.HandleFunc("POST /api/admin/tools/{toolId}/test", s.requireAdmin(s.handleTestTool))

	// Group Member Tools (admin)
	s.mux.HandleFunc("GET /api/admin/groups/{id}/member-tools", s.requireAdmin(s.handleListGroupMemberTools))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/members/{botId}/tools/{toolId}", s.requireAdmin(s.handleSetMemberTool))
	s.mux.HandleFunc("DELETE /api/admin/groups/{id}/members/{botId}/tools/{toolId}", s.requireAdmin(s.handleRemoveMemberTool))

	// Tool Calls Audit Log (admin)
	s.mux.HandleFunc("GET /api/admin/groups/{id}/tool-calls", s.requireAdmin(s.handleListToolCallsAudit))

	// Managed agents (admin): create, list, edit and delete a managed member.
	s.mux.HandleFunc("GET /api/admin/groups/{id}/managed-agents", s.requireAdmin(s.handleListManagedAgents))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/managed-agents", s.requireAdmin(s.handleCreateManagedAgent))
	s.mux.HandleFunc("PUT /api/admin/groups/{id}/managed-agents/{botId}", s.requireAdmin(s.handleUpdateManagedAgent))
	s.mux.HandleFunc("DELETE /api/admin/groups/{id}/managed-agents/{botId}", s.requireAdmin(s.handleDeleteManagedAgent))

	// Managed-agent runs (admin): explicit retry/cancel and read-only views.
	s.mux.HandleFunc("GET /api/admin/groups/{id}/agent-runs", s.requireAdmin(s.handleListAgentRuns))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/agent-runs/{runId}/retry", s.requireAdmin(s.handleRetryAgentRun))
	s.mux.HandleFunc("POST /api/admin/groups/{id}/agent-runs/{runId}/cancel", s.requireAdmin(s.handleCancelAgentRun))
	s.mux.HandleFunc("GET /api/admin/groups/{id}/agents/{botId}/usage", s.requireAdmin(s.handleAgentUsage))

	// LLM connections and model prices (admin)
	s.mux.HandleFunc("GET /api/admin/llm/connections", s.requireAdmin(s.handleListLLMConnections))
	s.mux.HandleFunc("POST /api/admin/llm/connections", s.requireAdmin(s.handleCreateLLMConnection))
	s.mux.HandleFunc("PUT /api/admin/llm/connections/{id}", s.requireAdmin(s.handleUpdateLLMConnection))
	s.mux.HandleFunc("DELETE /api/admin/llm/connections/{id}", s.requireAdmin(s.handleDeleteLLMConnection))
	s.mux.HandleFunc("POST /api/admin/llm/connections/{id}/check", s.requireAdmin(s.handleCheckLLMConnection))
	s.mux.HandleFunc("GET /api/admin/llm/connections/{id}/prices", s.requireAdmin(s.handleListModelPrices))
	s.mux.HandleFunc("PUT /api/admin/llm/connections/{id}/prices/{model}", s.requireAdmin(s.handleSetModelPrice))
	s.mux.HandleFunc("DELETE /api/admin/llm/connections/{id}/prices/{model}", s.requireAdmin(s.handleDeleteModelPrice))

	// Static frontend + SPA fallback (everything else).
	s.mux.HandleFunc("/", s.handleStatic)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

const maxRoomPayloadBytes = 64 * 1024

func decodeJSONLimited(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimited(w, r, dst, 1<<20)
}

func decodeRoomJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimited(w, r, dst, maxRoomPayloadBytes)
}

func (s *Server) nowMs() int64 {
	return s.clock()
}

func (s *Server) groupID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, false
	}
	return id, true
}

var tokenHexRegex = regexp.MustCompile(`\b[0-9a-fA-F]{32,64}\b`)

func redactLog(msg string) string {
	// RedactSecrets covers non-hex secrets (API keys, passwords, prefixed tokens,
	// auth headers, kv secrets, room URL tokens); tokenHexRegex covers the
	// 32-64 char hex agent tokens that RedactSecrets does not match.
	msg = store.RedactSecrets(msg, nil)
	return tokenHexRegex.ReplaceAllString(msg, "[REDACTED]")
}

func redactPath(p string) string {
	if strings.HasPrefix(p, "/api/room/") {
		parts := strings.Split(p, "/")
		if len(parts) >= 4 && parts[3] != "" {
			parts[3] = "[REDACTED]"
			return strings.Join(parts, "/")
		}
	}
	if strings.HasPrefix(p, "/a/") {
		parts := strings.Split(p, "/")
		if len(parts) >= 3 && parts[2] != "" {
			parts[2] = "[REDACTED]"
			return strings.Join(parts, "/")
		}
	}
	return p
}

func checkCSRF(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if u, err := url.Parse(origin); err == nil && u.Host != "" && !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

func (s *Server) handleStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrValidation):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "validation error: "))
	default:
		s.log.Printf("store error: %v", redactLog(err.Error()))
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// securityHeaders applies the headers required on every response.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; font-src 'self'; connect-src 'self'; "+
				"frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Vary", "Cookie")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !checkCSRF(r) {
				writeError(w, http.StatusForbidden, "cross-origin request forbidden")
				return
			}
		}
		if !s.isAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

// ---------------------------------------------------------------------------
// Health + auth
// ---------------------------------------------------------------------------

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

// tokenBucketKey never stores the raw agent token in the limiter map.
func tokenBucketKey(ip, token string) string {
	sum := sha256.Sum256([]byte(token))
	return ip + "|" + hex.EncodeToString(sum[:8])
}

// checkIPLimit applies the global per-IP room cap before any database lookup.
func (s *Server) checkIPLimit(w http.ResponseWriter, ip string, now time.Time) bool {
	if ok, retry := s.roomIPLimiter.Allow(ip, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "too many requests from IP, try again later")
		return false
	}
	return true
}

// roomTokenRateOK applies the per-(IP, token) limit and writes a 429 with
// Retry-After when exhausted.
func (s *Server) roomTokenRateOK(w http.ResponseWriter, r *http.Request, token string, post bool) bool {
	ip := s.clientIP(r)
	now := time.Now()
	key := tokenBucketKey(ip, token)
	limiter := s.roomGETLimiter
	if post {
		limiter = s.roomPOSTLimiter
	}
	if ok, retry := limiter.Allow(key, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "too many requests, try again later")
		return false
	}
	return true
}

const (
	// loginAttemptLimit is the per-IP budget of login attempts that fail (or are
	// still being evaluated) inside loginWindow. Successful logins and requests
	// that never reach the password check (bad JSON) are refunded, so they do not
	// use up the budget of a shared address.
	loginAttemptLimit = 10
	// loginGlobalLimit caps failed or in-flight login attempts across all clients
	// per window. 60 a minute is about one wrong guess per second, the throughput
	// of the former serialized check, and it also bounds how many requests can
	// sit in the failure delay at once.
	loginGlobalLimit = 60
	// loginWindow is the sliding window of both budgets.
	loginWindow = time.Minute
	// maxLoginAttemptKeys bounds the number of tracked source IPs so a stream
	// of unique addresses cannot grow the map without limit.
	maxLoginAttemptKeys = 8192
	// loginPruneInterval bounds how often the whole map is swept.
	loginPruneInterval = time.Minute
	// loginFailureDelay slows down a wrong password. It is served after the
	// attempt is recorded and without holding any lock, so it never queues
	// other logins behind it.
	loginFailureDelay = time.Second
)

// loginAllowed reserves one attempt in the per-IP budget (10 per minute). The
// reservation is kept when the password turns out to be wrong and returned with
// loginRefund otherwise. The map is swept periodically and hard-capped, because
// pruning only the requesting IP would let inactive keys of other clients
// accumulate forever.
func (s *Server) loginAllowed(ip string, now time.Time) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()

	s.pruneLoginAttemptsLocked(now, false)

	windowStart := now.Add(-loginWindow)
	attempts := s.loginAttempt[ip]
	kept := attempts[:0]
	for _, t := range attempts {
		if t.After(windowStart) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= loginAttemptLimit {
		s.loginAttempt[ip] = kept
		return false
	}
	if len(kept) == 0 && len(attempts) > 0 {
		delete(s.loginAttempt, ip)
	}
	// A new IP must not grow the map past the cap. Sweep once more so expired
	// buckets are reclaimed; if the map is still full, every tracked IP is
	// genuinely active and the new key is refused rather than evicting state
	// that still guards a live bucket.
	if _, known := s.loginAttempt[ip]; !known && len(s.loginAttempt) >= maxLoginAttemptKeys {
		s.pruneLoginAttemptsLocked(now, true)
		if len(s.loginAttempt) >= maxLoginAttemptKeys {
			return false
		}
	}
	s.loginAttempt[ip] = append(kept, now)
	return true
}

// loginRefund returns one reservation made by loginAllowed.
func (s *Server) loginRefund(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	a := s.loginAttempt[ip]
	switch {
	case len(a) == 0:
	case len(a) == 1:
		delete(s.loginAttempt, ip)
	default:
		s.loginAttempt[ip] = a[:len(a)-1]
	}
}

// loginRetryAfter returns the seconds until the oldest counted attempt of ip leaves the window.
func (s *Server) loginRetryAfter(ip string, now time.Time) int {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if a := s.loginAttempt[ip]; len(a) > 0 {
		return retryAfterSeconds(now, a[0].Add(loginWindow))
	}
	return 1
}

// loginGlobalAllowed reserves one attempt in the server-wide budget.
func (s *Server) loginGlobalAllowed(now time.Time) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	windowStart := now.Add(-loginWindow)
	kept := s.loginGlobal[:0]
	for _, t := range s.loginGlobal {
		if t.After(windowStart) {
			kept = append(kept, t)
		}
	}
	s.loginGlobal = kept
	if len(s.loginGlobal) >= loginGlobalLimit {
		return false
	}
	s.loginGlobal = append(s.loginGlobal, now)
	return true
}

// loginGlobalRefund returns one reservation made by loginGlobalAllowed.
func (s *Server) loginGlobalRefund() {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if n := len(s.loginGlobal); n > 0 {
		s.loginGlobal = s.loginGlobal[:n-1]
	}
}

func (s *Server) loginGlobalRetryAfter(now time.Time) int {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if len(s.loginGlobal) > 0 {
		return retryAfterSeconds(now, s.loginGlobal[0].Add(loginWindow))
	}
	return 1
}

// pruneLoginAttemptsLocked drops buckets whose newest attempt is outside the
// window. loginMu must be held. It runs at most once per interval, or on demand
// (force) when a new key arrives at the cap.
func (s *Server) pruneLoginAttemptsLocked(now time.Time, force bool) {
	if !force && now.Sub(s.loginPruneAt) < loginPruneInterval {
		return
	}
	windowStart := now.Add(-loginWindow)
	for k, attempts := range s.loginAttempt {
		if len(attempts) == 0 || !attempts[len(attempts)-1].After(windowStart) {
			delete(s.loginAttempt, k)
		}
	}
	s.loginPruneAt = now
}

func (s *Server) logLoginThrottled() {
	s.saturationLogMu.Lock()
	defer s.saturationLogMu.Unlock()
	now := time.Now()
	if now.Sub(s.lastLoginSaturationLog) >= 10*time.Second {
		s.lastLoginSaturationLog = now
		s.log.Println("login throttled: server-wide failed-attempt ceiling reached, rejecting with 429")
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Vary", "Cookie")
	if s.adminPassword == "" {
		writeError(w, http.StatusServiceUnavailable, "admin login is not configured: set ADMIN_PASSWORD")
		return
	}

	// Extend WriteDeadline using ResponseController so the failure delay is not cut off by WriteTimeout
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))

	now := time.Now()
	ip := s.clientIP(r)

	// 1. Reserve an attempt in the per-IP and the server-wide budget before any
	// work is done. Only attempts that end in a wrong password keep their
	// reservation, so junk requests and the real admin's successful login do not
	// consume the budget of a shared address.
	if !s.loginAllowed(ip, now) {
		w.Header().Set("Retry-After", strconv.Itoa(s.loginRetryAfter(ip, now)))
		writeError(w, http.StatusTooManyRequests, "too many login attempts, try again later")
		return
	}
	if !s.loginGlobalAllowed(now) {
		s.loginRefund(ip)
		s.logLoginThrottled()
		w.Header().Set("Retry-After", strconv.Itoa(s.loginGlobalRetryAfter(now)))
		writeError(w, http.StatusTooManyRequests, "login temporarily throttled, try again shortly")
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		s.loginRefund(ip)
		s.loginGlobalRefund()
		return
	}

	// 2. Constant-time comparison. No lock is held, so concurrent attempts never
	// queue behind each other.
	if !constantTimeEqual(body.Password, s.adminPassword) {
		// The reservation stays as the failure record. The delay slows guessing
		// and is served without holding any lock.
		select {
		case <-time.After(loginFailureDelay):
		case <-r.Context().Done():
		}
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	s.loginRefund(ip)
	s.loginGlobalRefund()

	sessionID, err := store.NewSessionID()
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if err := s.store.CreateAdminSession(r.Context(), sessionID,
		now.UnixMilli(), now.Add(sessionTTL).UnixMilli()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	s.setSessionCookie(w, r, newSessionToken(s.sessionSecret, sessionID, now))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Vary", "Cookie")
	if !checkCSRF(r) {
		writeError(w, http.StatusForbidden, "cross-origin request forbidden")
		return
	}
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if id, ok := verifySessionToken(s.sessionSecret, c.Value, time.Now()); ok {
			_ = s.store.RevokeAdminSession(r.Context(), id, s.nowMs())
		}
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Vary", "Cookie")
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": s.isAuthenticated(r)})
}

// ---------------------------------------------------------------------------
// Public room
// ---------------------------------------------------------------------------

func writeNull(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("null"))
}

func (s *Server) handleRoomState(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	ip := s.clientIP(r)
	now := time.Now()

	// 1. Check global per-IP limit before reading database
	if !s.checkIPLimit(w, ip, now) {
		return
	}

	// 2. Read-only token check (does not update presence or touch DB write locks)
	exists, err := s.store.MemberExistsByToken(r.Context(), token)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if !exists {
		if ok, retry := s.badTokenLimiter.Check(ip, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "too many bad token attempts, try again later")
			return
		}
		s.badTokenLimiter.Hit(ip, now)
		// Unknown token: JSON null, mirroring the old ?RoomState.
		writeNull(w)
		return
	}

	// 3. Token rate limit check BEFORE updating presence
	if !s.roomTokenRateOK(w, r, token, false) {
		return
	}

	if s.onBeforeGetRoomState != nil {
		s.onBeforeGetRoomState()
	}

	// 4. Retrieve state and update presence
	state, err := s.store.GetRoomState(r.Context(), token, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if state == nil {
		// Member was deleted or rotated concurrently after the existence check
		writeNull(w)
		return
	}
	writeJSONConditional(w, r, roomETagSeed(state), state)
}

// roomETagSeed fingerprints every visible field of a room response, so a 304
// is only returned when nothing the agent can see has changed.
func roomETagSeed(state *store.RoomState) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%d|%d|%s|%s|%s|%s|%s|%s|%s|%t|%d|",
		state.Status, state.TurnSeq, state.MaxTurns, state.BotID, state.BotName,
		state.RoleTitle, state.RolePrompt, state.GroupName, state.TurnMode, state.Topic, state.IsYourTurn, len(state.Messages))
	for _, name := range state.OnlineNames {
		b.WriteString(name)
		b.WriteByte(0)
	}
	if n := len(state.Messages); n > 0 {
		fmt.Fprintf(&b, "%d|%d", state.Messages[0].ID, state.Messages[n-1].ID)
	}
	fmt.Fprintf(&b, "|%d|%s|%d|", len(state.Tools), state.SharedContext, len(state.Skills))
	// Every field a bot can see about a tool must change the validator, or a
	// conditional GET would keep answering 304 with a stale definition.
	for _, tool := range state.Tools {
		b.WriteString(tool.Name)
		b.WriteByte(0)
		b.WriteString(tool.Description)
		b.WriteByte(0)
		b.Write(tool.InputSchema)
		fmt.Fprintf(&b, "|%d", tool.TimeoutMs)
		b.WriteByte(0)
	}
	for _, sk := range state.Skills {
		b.WriteString(sk.Name)
		b.WriteByte(0)
		b.WriteString(sk.Content)
		b.WriteByte(0)
	}
	fmt.Fprintf(&b, "|%d|", len(state.Summaries))
	for _, sm := range state.Summaries {
		fmt.Fprintf(&b, "%d:%d:%s|", sm.SummarySeq, sm.TurnSeq, sm.Content)
	}
	fmt.Fprintf(&b, "|%d|", len(state.SharedNotes))
	for _, n := range state.SharedNotes {
		fmt.Fprintf(&b, "%d:%s:%s|", n.ID, n.BotID, n.Content)
	}
	if pc := state.PeerContext; pc != nil {
		fmt.Fprintf(&b, "|%d|", len(pc.Messages))
		for _, m := range pc.Messages {
			fmt.Fprintf(&b, "%d:%s:%s:%t|", m.ID, m.Intent, strings.Join(m.AddressedTo, ","), m.ToYou)
		}
	}
	return b.String()
}

func (s *Server) handleRoomReply(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	ip := s.clientIP(r)
	now := time.Now()

	// 1. Check global per-IP limit before reading database or parsing body
	if !s.checkIPLimit(w, ip, now) {
		return
	}

	// 2. Read-only token check (does not update presence or read request body)
	exists, err := s.store.MemberExistsByToken(r.Context(), token)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if !exists {
		if ok, retry := s.badTokenLimiter.Check(ip, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "too many bad token attempts, try again later")
			return
		}
		s.badTokenLimiter.Hit(ip, now)
		writeError(w, http.StatusNotFound, "member not found")
		return
	}

	// 3. Token rate limit check BEFORE reading body or updating presence
	if !s.roomTokenRateOK(w, r, token, true) {
		return
	}

	// 4. Parse request body capped at 64KB
	// addressedTo is deliberately absent: mentions are derived on the server.
	var body struct {
		ExpectedTurnSeq int64              `json:"expectedTurnSeq"`
		Content         string             `json:"content"`
		Intent          string             `json:"intent"`
		ReplyToID       int64              `json:"replyToId"`
		Tokens          *store.UsageTokens `json:"tokens"`
		Cost            *store.UsageCost   `json:"cost"`
	}
	if !decodeRoomJSON(w, r, &body) {
		return
	}

	// 5. Submit reply, optional usage, and update presence
	accepted, recordedTokens, recordedCost, err := s.store.SubmitBotReplyWithEnvelope(
		r.Context(), token,
		store.ReplyInput{
			ExpectedTurnSeq: body.ExpectedTurnSeq,
			Content:         body.Content,
			Intent:          body.Intent,
			ReplyToID:       body.ReplyToID,
		},
		store.ReplyUsageInput{Tokens: body.Tokens, Cost: body.Cost},
		s.nowMs(),
	)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	// Stale/duplicate submits return {accepted:false} with HTTP 200, never an error.
	resp := map[string]any{"accepted": accepted}
	if accepted {
		if recordedTokens != nil {
			resp["tokens"] = recordedTokens
		}
		if recordedCost != nil {
			resp["cost"] = recordedCost
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleRoomNote stores one short shared note for the whole group. It is
// additive: bots that never call it behave exactly as before.
func (s *Server) handleRoomNote(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	ip := s.clientIP(r)
	now := time.Now()

	if !s.checkIPLimit(w, ip, now) {
		return
	}
	exists, err := s.store.MemberExistsByToken(r.Context(), token)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if !exists {
		if ok, retry := s.badTokenLimiter.Check(ip, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "too many bad token attempts, try again later")
			return
		}
		s.badTokenLimiter.Hit(ip, now)
		writeError(w, http.StatusNotFound, "member not found")
		return
	}
	if !s.roomTokenRateOK(w, r, token, true) {
		return
	}
	if ok, retry := s.noteLimiter.Allow(tokenBucketKey(ip, token), now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "too many notes, try again later")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if !decodeRoomJSON(w, r, &body) {
		return
	}
	note, err := s.store.AddGroupNote(r.Context(), token, body.Content, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, note)
}

// ---------------------------------------------------------------------------
// Admin groups
// ---------------------------------------------------------------------------

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.ListGroups(r.Context(), s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in store.CreateGroupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	id, err := s.store.CreateGroup(r.Context(), in, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	beforeID, afterID, limit := int64(0), int64(0), int64(100)
	if raw := r.URL.Query().Get("before_id"); raw != "" {
		beforeID, _ = strconv.ParseInt(raw, 10, 64)
	}
	if raw := r.URL.Query().Get("after_id"); raw != "" {
		afterID, _ = strconv.ParseInt(raw, 10, 64)
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 200 {
		limit = 100
	}
	detail, err := s.store.GetGroupDetailPaged(r.Context(), id, s.nowMs(), beforeID, afterID, limit)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSONConditional(w, r, groupDetailETagSeed(id, beforeID, afterID, detail), detail)
}

// memberTokenFingerprint avoids storing the raw agent token in the ETag seed
// while keeping the validator sensitive to token rotation.
func memberTokenFingerprint(tok string) string {
	if tok == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:4])
}

// groupDetailETagSeed fingerprints the admin group view. lastSeenAt is
// deliberately excluded: the UI renders the boolean online flag, so presence
// write churn must not invalidate the cache, while a change in online state
// does.
func groupDetailETagSeed(id, beforeID, afterID int64, d *store.GroupDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%d|%d|%s|%s|%s|%s|%s|%s|%d|%d|",
		id, beforeID, afterID, d.Group.ID, d.Group.Name, d.Group.Description,
		d.Group.Topic, d.Group.SharedContext, d.Group.Status, d.Group.TurnMode, d.Group.MaxTurns, d.Group.TurnSeq)
	if d.Group.CurrentTurnBotID != nil {
		b.WriteString(*d.Group.CurrentTurnBotID)
	}
	b.WriteByte('|')
	for _, queued := range d.Group.TurnQueue {
		b.WriteString(queued)
		b.WriteByte(',')
	}
	fmt.Fprintf(&b, "|%d|%d|%d|%d|%d|%d|", d.Group.MockDelaySec, d.Group.TurnStartedAt,
		d.Group.SkipStreak, d.Group.DirectedStreak, d.Group.LastHandoffAt, d.Group.UpdatedAt)
	for _, m := range d.Members {
		fmt.Fprintf(&b, "%s:%s:%s:%s:%s:%t:%t:%t:%d:%d:%d:%d:%d:%d:%s:%s|", m.BotID, m.Name, m.RoleTitle,
			m.RolePrompt, m.AccentColor, m.IsMock, m.IsManaged, m.Online,
			m.ConsecutiveFailures, m.SkipCount, m.AvgLatencyMs, m.P95LatencyMs, m.LastActivityAt,
			m.CooldownUntil, m.CooldownReason, memberTokenFingerprint(m.AgentToken))
	}
	if d.Usage != nil {
		fmt.Fprintf(&b, "|u:%t:%d:%d:%d:%t:%d:%d:%s|",
			d.Usage.HasTokenUsage, d.Usage.PromptTokens, d.Usage.CompletionTokens, d.Usage.TotalTokens,
			d.Usage.HasCostUsage, d.Usage.CostMicros, d.Usage.ReportedTurns, d.Usage.Currency)
	}
	fmt.Fprintf(&b, "%t|%d|%d|%d|%d|", d.HasMore, d.MessageCount, len(d.Messages), len(d.Skills), len(d.Summaries))
	for _, sk := range d.Skills {
		fmt.Fprintf(&b, "%d:%d:%s|", sk.ID, sk.UpdatedAt, sk.Name)
	}
	for _, sm := range d.Summaries {
		fmt.Fprintf(&b, "%d:%d|", sm.SummarySeq, sm.TurnSeq)
	}
	if n := len(d.Messages); n > 0 {
		fmt.Fprintf(&b, "%d|%d", d.Messages[0].ID, d.Messages[n-1].ID)
	}
	return b.String()
}

func (s *Server) handleLeaderMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SendLeaderMessage(r.Context(), id, body.Text, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) simpleGroupAction(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, id int64, now int64) error) {
	s.groupAction(w, r, fn, nil)
}

// groupAction runs one group mutation, then invokes after (if any) only on
// success. Pause/Skip/Stop use it to abort in-flight managed runs after the
// store has atomically cancelled their rows.
func (s *Server) groupAction(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, id int64, now int64) error, after func(groupID int64)) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	if err := fn(r.Context(), id, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if after != nil {
		after(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) registerToolExecution(groupID int64, botID string, turnSeq, turnEpoch, toolCallID int64, cancel context.CancelFunc) {
	s.toolCancelsMu.Lock()
	defer s.toolCancelsMu.Unlock()
	s.activeToolExecs[toolCallID] = activeToolExecution{
		groupID:    groupID,
		botID:      botID,
		turnSeq:    turnSeq,
		turnEpoch:  turnEpoch,
		toolCallID: toolCallID,
		cancel:     cancel,
	}
}

func (s *Server) unregisterToolExecution(toolCallID int64) {
	s.toolCancelsMu.Lock()
	defer s.toolCancelsMu.Unlock()
	delete(s.activeToolExecs, toolCallID)
}

func (s *Server) activeToolExecutionCount() int {
	s.toolCancelsMu.Lock()
	defer s.toolCancelsMu.Unlock()
	return len(s.activeToolExecs)
}

// cancelToolCallsByIDs cancels only the active in-memory execution contexts
// whose database reservations were just committed as cancelled.
func (s *Server) cancelToolCallsByIDs(callIDs []int64) {
	if len(callIDs) == 0 {
		return
	}
	s.toolCancelsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(callIDs))
	for _, id := range callIDs {
		if exec, ok := s.activeToolExecs[id]; ok {
			delete(s.activeToolExecs, id)
			if exec.cancel != nil {
				cancels = append(cancels, exec.cancel)
			}
		}
	}
	s.toolCancelsMu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (s *Server) cancelAllToolExecutions() {
	s.toolCancelsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.activeToolExecs))
	for id, exec := range s.activeToolExecs {
		delete(s.activeToolExecs, id)
		if exec.cancel != nil {
			cancels = append(cancels, exec.cancel)
		}
	}
	s.toolCancelsMu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

// cancelGroupAgentRuns aborts the in-flight provider request of a group after
// the store's turn transaction has cancelled its open run rows.
func (s *Server) cancelGroupAgentRuns(groupID int64) {
	if s.agentRunner != nil {
		s.agentRunner.CancelGroup(groupID)
	}
}

func (s *Server) toolCallRateOK(w http.ResponseWriter, r *http.Request, token string) bool {
	ip := s.clientIP(r)
	now := time.Now()
	key := tokenBucketKey(ip, token)
	if ok, retry := s.toolCallLimiter.Allow(key, now); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, http.StatusTooManyRequests, "too many tool calls, try again later")
		return false
	}
	return true
}

func (s *Server) handleSkip(w http.ResponseWriter, r *http.Request) {
	s.groupAction(w, r, s.store.SkipCurrentTurn, s.cancelGroupAgentRuns)
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	s.groupAction(w, r, s.store.PauseGroup, s.cancelGroupAgentRuns)
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	s.simpleGroupAction(w, r, s.store.ResumeGroup)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	s.groupAction(w, r, s.store.StopGroup, s.cancelGroupAgentRuns)
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	if err := s.store.DeleteGroup(r.Context(), id); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	s.cancelGroupAgentRuns(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetTurnMode(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetTurnMode(r.Context(), id, body.Mode, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetMaxTurns(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		MaxTurns int64 `json:"maxTurns"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetMaxTurns(r.Context(), id, body.MaxTurns, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListGroupRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	limit := int64(50)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	runs, err := s.store.ListRuns(r.Context(), id, limit)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handleListRunTurns(w http.ResponseWriter, r *http.Request) {
	runID, err := strconv.ParseInt(r.PathValue("runId"), 10, 64)
	if err != nil || runID < 1 {
		writeError(w, http.StatusBadRequest, "invalid run id")
		return
	}
	limit := int64(200)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	turns, err := s.store.ListTurns(r.Context(), runID, limit)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, turns)
}

func (s *Server) handleSetGroupBudget(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		BudgetMicros int64 `json:"budgetMicros"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetGroupBudget(r.Context(), id, body.BudgetMicros, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetGroupPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		PolicyID int64 `json:"policyId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetGroupPolicy(r.Context(), id, body.PolicyID, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleModerateStop(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	if err := s.store.ModeratorDecide(r.Context(), id, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	ps, err := s.store.ListPolicies(r.Context())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func (s *Server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var in store.Policy
	if !decodeJSON(w, r, &in) {
		return
	}
	id, err := s.store.CreatePolicy(r.Context(), in, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleListPersonas(w http.ResponseWriter, r *http.Request) {
	ps, err := s.store.ListPersonas(r.Context())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func (s *Server) handleCreatePersona(w http.ResponseWriter, r *http.Request) {
	var in store.Persona
	if !decodeJSON(w, r, &in) {
		return
	}
	id, err := s.store.CreatePersona(r.Context(), in, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleGetPersona(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	p, err := s.store.GetPersona(r.Context(), id)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUpdatePersona(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in store.Persona
	if !decodeJSON(w, r, &in) {
		return
	}
	in.ID = id
	if err := s.store.UpdatePersona(r.Context(), in, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeletePersona(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.store.DeletePersona(r.Context(), id); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddMember(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var in store.MemberInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.store.AddMember(r.Context(), id, in, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	if err := s.store.RemoveMember(r.Context(), id, r.PathValue("botId"), s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	token, err := s.store.RotateToken(r.Context(), id, r.PathValue("botId"), s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agentToken": token})
}

func (s *Server) handleSetMemberRolePrompt(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		RolePrompt string `json:"rolePrompt"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetMemberRolePrompt(r.Context(), id, r.PathValue("botId"), body.RolePrompt, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetSharedContext(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		SharedContext string `json:"sharedContext"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.store.SetSharedContext(r.Context(), id, body.SharedContext, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpsertGroupSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	sk, err := s.store.UpsertGroupSkill(r.Context(), id, body.Name, body.Content, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

func (s *Server) handleDeleteGroupSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	skillID, err := strconv.ParseInt(r.PathValue("skillId"), 10, 64)
	if err != nil || skillID < 1 {
		writeError(w, http.StatusBadRequest, "invalid skill id")
		return
	}
	if err := s.store.DeleteGroupSkill(r.Context(), id, skillID, s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleApproveRoundSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	var body struct {
		Content string `json:"content"`
		TurnSeq *int64 `json:"turnSeq"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	entry, err := s.store.ApproveRoundSummary(r.Context(), id, body.Content, body.TurnSeq, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handleGetGroupHealth(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	report, err := s.store.GetGroupHealth(r.Context(), id, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleExportGroupEventsJSONL(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	payload, err := s.store.BuildRoomEventsJSONL(
		r.Context(), id,
		s.adminPassword, s.metricsToken, s.cfg.AlertWebhookSecret,
	)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="botlink-group-%d-events.jsonl"`, id))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

const maxBackupUploadBytes = 32 << 20 // 32 MiB hard upload cap

func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Passphrase string `json:"passphrase"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	payload, err := s.store.ExportBackup(r.Context(), body.Passphrase, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="botlink-backup.botlink"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBackupUploadBytes)
	ct := strings.ToLower(r.Header.Get("Content-Type"))

	var passphrase string
	var archiveBytes []byte
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "backup file exceeds maximum size")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid multipart backup request")
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		passphrase = r.FormValue("passphrase")
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing .botlink backup file")
			return
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, maxBackupUploadBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "backup file exceeds maximum size")
				return
			}
			writeError(w, http.StatusBadRequest, "failed to read uploaded backup file")
			return
		}
		if int64(len(raw)) > maxBackupUploadBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "backup file exceeds maximum size")
			return
		}
		archiveBytes = raw
	} else {
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxBackupUploadBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "backup request exceeds maximum size")
				return
			}
			writeError(w, http.StatusBadRequest, "failed to read backup request")
			return
		}
		if int64(len(raw)) > maxBackupUploadBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "backup request exceeds maximum size")
			return
		}
		var body struct {
			Passphrase string `json:"passphrase"`
			Data       string `json:"data"`
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid backup restore payload")
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body.Data))
		if err != nil || len(decoded) == 0 {
			writeError(w, http.StatusBadRequest, "invalid .botlink base64 payload")
			return
		}
		passphrase = body.Passphrase
		archiveBytes = decoded
	}

	summary, err := s.store.RestoreBackup(r.Context(), archiveBytes, passphrase, s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	s.cancelAllToolExecutions()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) metricsAuthorized(r *http.Request) bool {
	if s.metricsToken != "" {
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && bearer != "" {
			if constantTimeEqual(bearer, s.metricsToken) {
				return true
			}
		}
		if hdr := r.Header.Get("X-Metrics-Token"); hdr != "" {
			if constantTimeEqual(hdr, s.metricsToken) {
				return true
			}
		}
	}
	return s.isAuthenticated(r)
}

func escapePromLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.metricsAuthorized(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	snap, err := s.store.CollectPrometheusMetrics(r.Context(), s.nowMs())
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	var b strings.Builder
	b.WriteString("# HELP botlink_groups_total Number of groups by status.\n")
	b.WriteString("# TYPE botlink_groups_total gauge\n")
	for _, st := range []string{"running", "waiting_for_leader", "paused", "completed", "stopped"} {
		fmt.Fprintf(&b, "botlink_groups_total{status=\"%s\"} %d\n", st, snap.GroupsByStatus[st])
	}
	b.WriteString("# HELP botlink_turns_total Cumulative turn sequence counter across all groups.\n")
	b.WriteString("# TYPE botlink_turns_total counter\n")
	fmt.Fprintf(&b, "botlink_turns_total %d\n", snap.TurnsTotal)

	b.WriteString("# HELP botlink_bot_online Whether a bot member is currently considered online (1=online, 0=offline).\n")
	b.WriteString("# TYPE botlink_bot_online gauge\n")
	b.WriteString("# HELP botlink_bot_cooldown Whether a bot member is currently in automatic cooldown (1=cooldown, 0=active).\n")
	b.WriteString("# TYPE botlink_bot_cooldown gauge\n")
	b.WriteString("# HELP botlink_bot_health Derived health state per bot (1=current state, 0=otherwise).\n")
	b.WriteString("# TYPE botlink_bot_health gauge\n")
	b.WriteString("# HELP botlink_bot_responses_total Completed turns answered by each bot.\n")
	b.WriteString("# TYPE botlink_bot_responses_total counter\n")
	b.WriteString("# HELP botlink_bot_skips_total Skipped or timed-out turns recorded for each bot.\n")
	b.WriteString("# TYPE botlink_bot_skips_total counter\n")
	b.WriteString("# HELP botlink_bot_consecutive_failures Current consecutive failure streak for each bot.\n")
	b.WriteString("# TYPE botlink_bot_consecutive_failures gauge\n")
	b.WriteString("# HELP botlink_bot_latency_last_ms Most recent reply latency in milliseconds per bot.\n")
	b.WriteString("# TYPE botlink_bot_latency_last_ms gauge\n")
	b.WriteString("# HELP botlink_bot_latency_avg_ms Mean reply latency in milliseconds per bot.\n")
	b.WriteString("# TYPE botlink_bot_latency_avg_ms gauge\n")
	b.WriteString("# HELP botlink_bot_latency_p95_ms 95th-percentile reply latency in milliseconds per bot (up to 64 recent samples).\n")
	b.WriteString("# TYPE botlink_bot_latency_p95_ms gauge\n")
	b.WriteString("# HELP botlink_bot_tokens_total Reported total tokens consumed per bot.\n")
	b.WriteString("# TYPE botlink_bot_tokens_total counter\n")
	b.WriteString("# HELP botlink_bot_cost_micros_total Reported total cost in currency micros per bot.\n")
	b.WriteString("# TYPE botlink_bot_cost_micros_total counter\n")

	for _, bot := range snap.Bots {
		gid := strconv.FormatInt(bot.GroupID, 10)
		bid := escapePromLabel(bot.BotID)
		kind := escapePromLabel(bot.Kind)
		labels := fmt.Sprintf("group_id=\"%s\",bot_id=\"%s\",kind=\"%s\"", gid, bid, kind)
		onlineVal := 0
		if bot.Online {
			onlineVal = 1
		}
		cooldownVal := 0
		if bot.InCooldown {
			cooldownVal = 1
		}
		fmt.Fprintf(&b, "botlink_bot_online{%s} %d\n", labels, onlineVal)
		fmt.Fprintf(&b, "botlink_bot_cooldown{%s} %d\n", labels, cooldownVal)
		for _, hs := range []string{store.HealthLive, store.HealthDegraded, store.HealthDown} {
			hv := 0
			if bot.HealthStatus == hs {
				hv = 1
			}
			fmt.Fprintf(&b, "botlink_bot_health{%s,status=\"%s\"} %d\n", labels, hs, hv)
		}
		fmt.Fprintf(&b, "botlink_bot_responses_total{%s} %d\n", labels, bot.ResponseCount)
		fmt.Fprintf(&b, "botlink_bot_skips_total{%s} %d\n", labels, bot.SkipCount)
		fmt.Fprintf(&b, "botlink_bot_consecutive_failures{%s} %d\n", labels, bot.ConsecutiveFailures)
		fmt.Fprintf(&b, "botlink_bot_latency_last_ms{%s} %d\n", labels, bot.LastLatencyMs)
		fmt.Fprintf(&b, "botlink_bot_latency_avg_ms{%s} %d\n", labels, bot.AvgLatencyMs)
		fmt.Fprintf(&b, "botlink_bot_latency_p95_ms{%s} %d\n", labels, bot.P95LatencyMs)
		fmt.Fprintf(&b, "botlink_bot_tokens_total{%s} %d\n", labels, bot.Usage.TotalTokens)
		fmt.Fprintf(&b, "botlink_bot_cost_micros_total{%s} %d\n", labels, bot.Usage.CostMicros)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// ---------------------------------------------------------------------------
// Static frontend (SPA fallback)
// ---------------------------------------------------------------------------

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dist := s.cfg.FrontendDistDir
	upath := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
	// Never serve outside the dist dir. path.Clean already drops ".." segments,
	// but Windows treats "\" as a separator while path.Clean does not, so a
	// "..\" segment would survive cleaning and escape the join below.
	if strings.ContainsAny(upath, "\\\x00") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	candidate := filepath.Join(dist, filepath.FromSlash(upath))
	// Defence in depth: the resolved path must still be inside dist.
	if rel, err := filepath.Rel(dist, candidate); err != nil || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		if strings.HasPrefix(upath, "/assets/") {
			// Vite content-hashes every asset file name.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		serveStaticFile(w, r, candidate, info)
		return
	}
	// A missing hashed asset is a real 404. Answering it with the SPA shell
	// would both hide the mistake and cache index.html under an asset URL for
	// a year, so a later deploy of that asset could never replace it.
	if strings.HasPrefix(upath, "/assets/") {
		w.Header().Set("Cache-Control", "no-cache")
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	index := filepath.Join(dist, "index.html")
	indexInfo, err := os.Stat(index)
	if err != nil || indexInfo.IsDir() {
		writeError(w, http.StatusServiceUnavailable, "frontend not built: run pnpm build first")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	serveStaticFile(w, r, index, indexInfo)
}

func (s *Server) handleRevokeAllSessions(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeAllAdminSessions(r.Context(), s.nowMs()); err != nil {
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// StartTurnSweeper starts the precise turn scheduler (mock replies and
// silent-bot timeouts at their exact due time) and the 15-second safety net
// for sessions, retention and any event the scheduler missed.
func (s *Server) StartTurnSweeper(ctx context.Context) {
	go s.sched.Run(ctx)
	go s.agentRunner.Run(ctx)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ids, err := s.store.RunningGroupIDs(ctx)
			if err == nil {
				now := s.nowMs()
				for _, id := range ids {
					due, err := s.store.NextDue(ctx, id, now, s.turnTimeoutMs())
					if err == nil && due.Kind != "" && due.DueAt <= now {
						s.cancelGroupAgentRuns(id)
					}
				}
			}
			if err := s.store.SweepTurns(ctx, s.nowMs(), s.turnTimeoutMs()); err != nil {
				s.log.Printf("turn sweep error: %v", err)
			}
			if err := s.store.SweepToolCalls(ctx, s.nowMs()); err != nil {
				s.log.Printf("tool call sweep error: %v", err)
			}
		}
	}
}

func (s *Server) turnTimeoutMs() int64 { return s.cfg.TurnTimeoutSec * 1000 }
