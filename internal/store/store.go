// Package store is the SQLite persistence + turn-engine layer for BOTLINK.
// It is a faithful port of src/backend/lib/groups.mo and lib/rooms.mo:
// the same group statuses, turn modes, 45-second presence window, atomic
// turnSeq deduplication and mock-partner behaviour, on top of SQLite.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	// directedStreakLimit is the number of consecutive @mention-directed turns
	// after which auto_round_robin falls back to silent rotation.
	directedStreakLimit = int64(3)
	// peerContextDefault caps messages in the condensed peer context.
	peerContextDefault = int64(12)
	peerContextMax     = int64(30)
	// MaxNoteRunes / MaxNotesPerTurn / MaxSharedNotesRunes bound group notes.
	MaxNoteRunes      = int64(280)
	MaxNotesPerTurn   = int64(3)
	MaxSharedNotesRun = int64(1200)
)

var peerContextLimit = peerContextDefault

// SetPeerContextLimit overrides the peer-context message count (clamped).
func SetPeerContextLimit(n int64) {
	if n >= 1 && n <= peerContextMax {
		peerContextLimit = n
	}
}

const (
	// OnlineWindowMs mirrors groups.mo onlineWindowNs (45 seconds).
	OnlineWindowMs = int64(45_000)

	DefaultGroupName           = "فريق البوتات"
	DefaultGroupDescription    = "مجموعة خاصة لتنسيق المهام وتطوير المشاريع"
	DefaultMaxTurns            = int64(20)
	DefaultMockDelaySec        = int64(12)
	DefaultTurnTimeoutSec      = int64(90)
	DefaultCooldownThreshold   = int64(2)
	DefaultCooldownDurationSec = int64(180)
	MaxRolePromptRunes         = 1000
	MaxSharedContextRunes      = 4000
	MaxGroupSkills             = 10
	MaxSkillNameRunes          = 80
	MaxSkillContentRunes       = 2000
	MaxSummaryRunes            = 2000
	MaxLatencySamples          = 64
)

var (
	ErrNotFound   = errors.New("not found")
	ErrValidation = errors.New("validation error")

	// maxTurnsLimit caps conversation length; configurable at startup.
	maxTurnsLimit = int64(500)
	// messageRetention is the maximum number of messages kept per group.
	messageRetention = int64(2000)
)

func wrapErr(kind error, msg string) error {
	return fmt.Errorf("%w: %s", kind, msg)
}

// SetMaxTurnsLimit overrides the upper bound used by validateMaxTurns.
func SetMaxTurnsLimit(n int64) {
	if n >= 1 {
		maxTurnsLimit = n
	}
}

// SetMessageRetention overrides the per-group message cap.
func SetMessageRetention(n int64) {
	if n >= 1 {
		messageRetention = n
	}
}

// PruneOldMessages keeps storage bounded by dropping messages beyond the
// retention window (oldest first) from every group. It skips the scan
// entirely when no message was inserted since the previous prune and uses a
// single window-function statement instead of one delete per group.
func (s *Store) PruneOldMessages(ctx context.Context) error {
	if messageRetention <= 0 {
		return nil
	}
	var maxID int64
	if err := s.readExec().QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM messages").Scan(&maxID); err != nil {
		return err
	}
	if maxID == s.lastPruneMaxID.Load() {
		return nil
	}
	if _, err := s.writeExec().ExecContext(ctx,
		`DELETE FROM messages WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY group_id ORDER BY id DESC) AS rn
				FROM messages
			) AS ranked WHERE rn > ?
		)`, messageRetention); err != nil {
		return err
	}
	s.lastPruneMaxID.Store(maxID)
	return nil
}

func validateMaxTurns(n int64) (int64, error) {
	if n < 1 || n > maxTurnsLimit {
		return 0, wrapErr(ErrValidation,
			fmt.Sprintf("maxTurns must be between 1 and %d", maxTurnsLimit))
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// Types (JSON shapes match the old Candid records; timestamps are Unix ms)
// ---------------------------------------------------------------------------

type Group struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Topic         string `json:"topic"`
	SharedContext string `json:"sharedContext"`
	Status        string `json:"status"` // running | waiting_for_leader | paused | completed | stopped
	TurnMode      string `json:"turnMode"`
	MaxTurns      int64  `json:"maxTurns"`
	TurnSeq       int64  `json:"turnSeq"`
	// TurnEpoch identifies the current turn assignment. It stays fixed across
	// pause/resume, server restarts and explicit retries, and increments
	// whenever a turn is assigned to a speaker (including a new assignment
	// after skip cycles).
	TurnEpoch        int64    `json:"turnEpoch"`
	CurrentTurnBotID *string  `json:"currentTurnBotId"`
	TurnQueue        []string `json:"turnQueue"`
	MockDelaySec     int64    `json:"mockDelaySec"`
	TurnStartedAt    int64    `json:"turnStartedAt"`
	SkipStreak       int64    `json:"skipStreak"`
	// DirectedStreak counts consecutive @mention-directed turns in
	// auto_round_robin; reaching directedStreakLimit falls back to rotation.
	DirectedStreak int64 `json:"directedStreak"`
	LastHandoffAt  int64 `json:"lastHandoffAt"`
	// BudgetMicros is the optional cost ceiling of one run. Zero means the
	// group is not limited, so existing groups keep working unchanged.
	BudgetMicros int64  `json:"budgetMicros,omitempty"`
	PolicyID     *int64 `json:"policyId,omitempty"`
	// TemplateSlug records the built-in template a group was created from.
	// It stays empty for custom groups and for every group created before v20.
	TemplateSlug string `json:"templateSlug,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`

	// endReason / endNote are transaction-local hints for the run ledger.
	// They are never persisted on the group row and never leave the process.
	endReason string
	endNote   string
}

// GroupTurnState is the minimal turn snapshot carried in SSE change frames
// (perf item 8). It lets a bot decide whether a full room-state GET is
// needed at all: only the member holding the turn (or a terminal status)
// needs the messages, everyone else keeps waiting on the stream. It never
// carries tokens or message text. IsYourTurn is set only for room streams,
// where the member is known; admin streams omit it.
type GroupTurnState struct {
	Status           string  `json:"status"`
	TurnSeq          int64   `json:"turnSeq"`
	MaxTurns         int64   `json:"maxTurns"`
	CurrentTurnBotID *string `json:"currentTurnBotId"`
	IsYourTurn       *bool   `json:"isYourTurn,omitempty"`
}

type Member struct {
	GroupID     int64  `json:"groupId"`
	BotID       string `json:"botId"`
	Name        string `json:"name"`
	RoleTitle   string `json:"roleTitle"`
	RolePrompt  string `json:"rolePrompt"`
	AccentColor string `json:"accentColor"`
	IsMock      bool   `json:"isMock"`
	// IsManaged marks a member managed via managed_agents (enabled or disabled).
	// ManagedEnabled tracks whether that managed agent is enabled so disabled
	// managed agents do not count as automatically online for turn routing.
	IsManaged           bool    `json:"isManaged"`
	ManagedEnabled      bool    `json:"-"`
	PersonaID           *int64  `json:"personaId,omitempty"`
	MemberType          string  `json:"memberType,omitempty"`
	AgentToken          string  `json:"agentToken"`
	TokenHash           string  `json:"-"`
	TokenEnc            string  `json:"-"`
	LastSeenAt          int64   `json:"lastSeenAt"`
	Online              bool    `json:"online"`
	ConsecutiveFailures int64   `json:"consecutiveFailures"`
	LastLatencyMs       int64   `json:"lastLatencyMs"`
	AvgLatencyMs        int64   `json:"avgLatencyMs"`
	P95LatencyMs        int64   `json:"p95LatencyMs"`
	LatencySamples      []int64 `json:"-"`
	ResponseCount       int64   `json:"responseCount"`
	SkipCount           int64   `json:"skipCount"`
	LastActivityAt      int64   `json:"lastActivityAt"`
	CooldownUntil       int64   `json:"cooldownUntil"`
	CooldownReason      string  `json:"cooldownReason,omitempty"`
}

const (
	HealthLive     = "live"
	HealthDegraded = "degraded"
	HealthDown     = "down"
)

type UsageTokens struct {
	PromptTokens     *int64 `json:"promptTokens,omitempty"`
	CompletionTokens *int64 `json:"completionTokens,omitempty"`
	TotalTokens      *int64 `json:"totalTokens,omitempty"`
}

type UsageCost struct {
	CostMicros    *int64  `json:"costMicros,omitempty"`
	EstCostMicros *int64  `json:"estCostMicros,omitempty"`
	Currency      *string `json:"currency,omitempty"`
	CostBasis     *string `json:"costBasis,omitempty"`
	CostConfirmed *bool   `json:"costConfirmed,omitempty"`
}

type ReplyUsageInput struct {
	Tokens *UsageTokens `json:"tokens,omitempty"`
	Cost   *UsageCost   `json:"cost,omitempty"`
}

type UsageSummary struct {
	HasTokenUsage       bool   `json:"hasTokenUsage"`
	PromptTokens        int64  `json:"promptTokens"`
	CompletionTokens    int64  `json:"completionTokens"`
	TotalTokens         int64  `json:"totalTokens"`
	HasCostUsage        bool   `json:"hasCostUsage"`
	CostMicros          int64  `json:"costMicros"`
	EstCostMicros       int64  `json:"estCostMicros"`
	ConfirmedCostMicros int64  `json:"confirmedCostMicros"`
	Currency            string `json:"currency,omitempty"`
	ReportedTurns       int64  `json:"reportedTurns"`
}

type MemberHealthView struct {
	BotID               string        `json:"botId"`
	Name                string        `json:"name"`
	RoleTitle           string        `json:"roleTitle"`
	AccentColor         string        `json:"accentColor"`
	IsMock              bool          `json:"isMock"`
	IsManaged           bool          `json:"isManaged"`
	Online              bool          `json:"online"`
	HealthStatus        string        `json:"healthStatus"`
	ResponseCount       int64         `json:"responseCount"`
	SkipCount           int64         `json:"skipCount"`
	ConsecutiveFailures int64         `json:"consecutiveFailures"`
	LastLatencyMs       int64         `json:"lastLatencyMs"`
	AvgLatencyMs        int64         `json:"avgLatencyMs"`
	P95LatencyMs        int64         `json:"p95LatencyMs"`
	LastActivityAt      int64         `json:"lastActivityAt"`
	CooldownUntil       int64         `json:"cooldownUntil"`
	CooldownReason      string        `json:"cooldownReason,omitempty"`
	Usage               *UsageSummary `json:"usage,omitempty"`
}

type GroupHealthReport struct {
	GroupID     int64              `json:"groupId"`
	GroupName   string             `json:"groupName"`
	GroupStatus string             `json:"groupStatus"`
	GeneratedAt int64              `json:"generatedAt"`
	Members     []MemberHealthView `json:"members"`
	Usage       *UsageSummary      `json:"usage,omitempty"`
}

type PrometheusBotSnapshot struct {
	GroupID             int64
	BotID               string
	Kind                string // real | mock | managed
	HealthStatus        string // live | degraded | down
	Online              bool
	InCooldown          bool
	ResponseCount       int64
	SkipCount           int64
	ConsecutiveFailures int64
	LastLatencyMs       int64
	AvgLatencyMs        int64
	P95LatencyMs        int64
	LastActivityAt      int64
	Usage               UsageSummary
}

type PrometheusMetricsSnapshot struct {
	GroupsByStatus map[string]int64
	TurnsTotal     int64
	Bots           []PrometheusBotSnapshot
}

const (
	AlertBotCooldown          = "bot.cooldown"
	AlertGroupMaxTurnsReached = "group.max_turns_reached"
)

// AlertEvent describes a critical lifecycle event emitted asynchronously to an
// optional signed operator webhook. It never contains secrets or raw chat text.
type AlertEvent struct {
	EventType   string `json:"eventType"`
	GroupID     int64  `json:"groupId"`
	GroupName   string `json:"groupName"`
	GroupStatus string `json:"groupStatus"`
	BotID       string `json:"botId,omitempty"`
	BotName     string `json:"botName,omitempty"`
	Reason      string `json:"reason,omitempty"`
	TurnSeq     int64  `json:"turnSeq"`
	MaxTurns    int64  `json:"maxTurns"`
	OccurredAt  int64  `json:"occurredAt"`
}

type Message struct {
	ID          int64  `json:"id"`
	GroupID     int64  `json:"groupId"`
	TurnSeq     *int64 `json:"turnSeq"`
	SenderBotID string `json:"senderBotId"`
	SenderName  string `json:"senderName"`
	SenderColor string `json:"senderColor"`
	Role        string `json:"role"` // bot | leader
	Content     string `json:"content"`
	// Intent is the optional envelope intent (proposal|question|answer|...).
	Intent string `json:"intent,omitempty"`
	// ReplyToID is the message this reply answers (0 = none). Validated to
	// belong to the same group before it is stored.
	ReplyToID int64 `json:"replyToId,omitempty"`
	// AddressedTo lists member bot ids derived from @mentions on the server.
	AddressedTo []string `json:"addressedTo,omitempty"`
	// ToYou is a per-viewer flag set on the condensed peer context only.
	ToYou     bool  `json:"toYou,omitempty"`
	CreatedAt int64 `json:"createdAt"`
}

// SharedNote is a short note one member stores for the whole group.
type SharedNote struct {
	ID        int64  `json:"id"`
	BotID     string `json:"botId"`
	BotName   string `json:"botName"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"createdAt"`
}

// PeerSummary is the one-line per-member line of the condensed peer context.
type PeerSummary struct {
	BotID          string `json:"botId"`
	Name           string `json:"name"`
	Online         bool   `json:"online"`
	IsTurn         bool   `json:"isTurn"`
	LastIntent     string `json:"lastIntent,omitempty"`
	LastActivityAt int64  `json:"lastActivityAt"`
}

// PeerContext is the condensed dialogue snapshot handed to one bot: the newest
// messages (directed ones first) plus a one-line summary per member.
type PeerContext struct {
	Messages []Message     `json:"messages"`
	Peers    []PeerSummary `json:"peers"`
}

type GroupSummary struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Topic        string `json:"topic"`
	Status       string `json:"status"`
	TurnMode     string `json:"turnMode"`
	TurnSeq      int64  `json:"turnSeq"`
	MaxTurns     int64  `json:"maxTurns"`
	MemberCount  int64  `json:"memberCount"`
	OnlineCount  int64  `json:"onlineCount"`
	MessageCount int64  `json:"messageCount"`
	// LastEndReason is the explicit end reason of the newest run, if any.
	LastEndReason string `json:"endReason,omitempty"`
	// BudgetMicros is the optional per-run cost ceiling (0 = unlimited).
	BudgetMicros int64  `json:"budgetMicros,omitempty"`
	PolicyID     *int64 `json:"policyId,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type GroupSkill struct {
	ID        int64  `json:"id"`
	GroupID   int64  `json:"groupId,omitempty"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"createdAt,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

type RoomSkill struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type GroupSummaryEntry struct {
	ID         int64  `json:"id,omitempty"`
	GroupID    int64  `json:"groupId,omitempty"`
	SummarySeq int64  `json:"summarySeq"`
	TurnSeq    int64  `json:"turnSeq"`
	Content    string `json:"content"`
	CreatedAt  int64  `json:"createdAt"`
}

type GroupDetail struct {
	Group        Group               `json:"group"`
	Members      []Member            `json:"members"`
	Messages     []Message           `json:"messages"`
	MessageCount int64               `json:"messageCount"`
	HasMore      bool                `json:"hasMore"`
	Skills       []GroupSkill        `json:"skills"`
	Summaries    []GroupSummaryEntry `json:"summaries"`
	Usage        *UsageSummary       `json:"usage,omitempty"`
}

// RoomState is the public agent-room view. It NEVER contains agent tokens.
type RoomState struct {
	Status        string              `json:"status"`
	BotID         string              `json:"botId"`
	BotName       string              `json:"botName"`
	RoleTitle     string              `json:"roleTitle"`
	RolePrompt    string              `json:"rolePrompt,omitempty"`
	GroupName     string              `json:"groupName"`
	TurnMode      string              `json:"turnMode,omitempty"`
	OnlineNames   []string            `json:"onlineNames"`
	TurnSeq       int64               `json:"turnSeq"`
	MaxTurns      int64               `json:"maxTurns"`
	Topic         string              `json:"topic"`
	SharedContext string              `json:"sharedContext,omitempty"`
	Skills        []RoomSkill         `json:"skills,omitempty"`
	Summaries     []GroupSummaryEntry `json:"summaries,omitempty"`
	// SharedNotes are the newest group notes for this bot (bounded total size).
	SharedNotes []SharedNote `json:"sharedNotes,omitempty"`
	// PeerContext is the condensed dialogue snapshot (messages + peer lines).
	PeerContext *PeerContext `json:"peerContext,omitempty"`
	IsYourTurn  bool         `json:"isYourTurn"`
	Messages    []Message    `json:"messages"`
	Tools       []PublicTool `json:"tools"`
}

type MemberInput struct {
	Name        string `json:"name"`
	RoleTitle   string `json:"roleTitle"`
	RolePrompt  string `json:"rolePrompt"`
	AccentColor string `json:"accentColor"`
	IsMock      bool   `json:"isMock"`
	PersonaID   *int64 `json:"personaId,omitempty"`
	MemberType  string `json:"memberType,omitempty"`
}

type CreateGroupInput struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Topic        string `json:"topic"`
	TurnMode     string `json:"turnMode"`
	MaxTurns     int64  `json:"maxTurns"`
	MockDelaySec *int64 `json:"mockDelaySec"`
	// BudgetMicros is the optional per-run cost ceiling in micro-USD
	// (1,000,000 micros = 1 USD). Zero (or nil) means no ceiling.
	BudgetMicros *int64        `json:"budgetMicros,omitempty"`
	PolicyID     *int64        `json:"policyId,omitempty"`
	Members      []MemberInput `json:"members"`
	// TemplateSlug is set internally by CreateGroupFromTemplate and is never
	// read from the legacy POST /api/admin/groups request body.
	TemplateSlug string `json:"-"`
}

// ---------------------------------------------------------------------------
// Store
// ---------------------------------------------------------------------------

type presenceEntry struct {
	lastSeenMs int64
	lastDBMs   int64
	groupID    int64
	botID      string
}

type presenceTouch struct {
	token string
	nowMs int64
}

type Store struct {
	dbPath  string
	dialect dbDialect

	// db is the writer pool (MaxOpenConns=1 on SQLite; connection pool on Postgres).
	db *sql.DB
	// ro is the read pool (separate WAL reader pool on SQLite; same pool on Postgres).
	ro *sql.DB
	w  sqlExecutor
	r  sqlExecutor

	encryptionKey []byte

	presenceMu   sync.Mutex
	presence     map[string]presenceEntry
	botSeen      map[int64]map[string]int64
	lastPruneMs  int64
	presenceCh   chan presenceTouch
	presenceStop chan struct{}
	presenceWG   sync.WaitGroup
	closeOnce    sync.Once

	lastPruneMaxID atomic.Int64

	changeMu     sync.Mutex
	onChange     func(int64)
	onToolCancel func([]int64)
	onAlert      func(AlertEvent)

	turnTimeoutMs      int64
	cooldownThreshold  int64
	cooldownDurationMs int64

	// Turn ledger writer. The channel is bounded and writes are non-blocking,
	// so no reply or SSE stream ever waits on turn recording.
	//
	// turnsMu guards the close of turnsCh (turnsClosed): a managed reply can
	// still call enqueueTurn while Close runs, and sending on a closed channel
	// panics. Senders hold the read lock for the duration of the send, so the
	// close waits for them instead of racing them.
	turnsCh      chan Turn
	turnsFlushCh chan chan struct{}
	turnsWG      sync.WaitGroup
	turnsMu      sync.RWMutex
	turnsClosed  bool
	turnMu       sync.Mutex
	turnHist     map[int64][]string

	// Per-run monotonic sequence counter for turns. Seeded from the DB on first
	// use so async (deferred) inserts cannot reuse a seq.
	runSeqMu sync.Mutex
	runSeq   map[int64]int64
}

// SetEncryptionKey sets the AES-256-GCM encryption key used for securing agent tokens at rest.
func (s *Store) SetEncryptionKey(key []byte) {
	if len(key) >= 32 {
		s.encryptionKey = append([]byte(nil), key[:32]...)
	}
}

func (s *Store) key() []byte {
	return s.encryptionKey
}

func (s *Store) readExec() sqlExecutor {
	if s.r != nil {
		return s.r
	}
	return dialectExecutor{inner: s.ro, dialect: s.dialect}
}

func (s *Store) writeExec() sqlExecutor {
	if s.w != nil {
		return s.w
	}
	return dialectExecutor{inner: s.db, dialect: s.dialect}
}

// CurrentSchemaVersion is the latest SQLite migration version applied by Open.
const CurrentSchemaVersion = 20

const (
	// PresenceWriteInterval is the minimum gap between two database writes
	// of the same member's last_seen_at. 30s stays inside the 45s online
	// window while turning almost every room GET into a pure read.
	PresenceWriteInterval = int64(30_000)
	presencePruneInterval = int64(5 * 60_000)
	presenceFlushInterval = time.Second
	presenceQueueSize     = 1024
	DefaultReadPoolSize   = 4
	maxReadPoolSize       = 16
)

// SetChangeHook registers a callback invoked after a group row is saved, so
// the HTTP layer can push live events and wake its turn scheduler.
func (s *Store) SetChangeHook(fn func(groupID int64)) {
	s.changeMu.Lock()
	s.onChange = fn
	s.changeMu.Unlock()
}

func (s *Store) notifyGroup(id int64) {
	s.changeMu.Lock()
	fn := s.onChange
	s.changeMu.Unlock()
	if fn != nil {
		fn(id)
	}
}

// SetToolCancelHook registers a callback invoked strictly after a write
// transaction commits when pending tool_calls rows were marked cancelled.
func (s *Store) SetToolCancelHook(fn func(callIDs []int64)) {
	s.changeMu.Lock()
	s.onToolCancel = fn
	s.changeMu.Unlock()
}

func (s *Store) notifyToolCancels(ids []int64) {
	if len(ids) == 0 {
		return
	}
	s.changeMu.Lock()
	fn := s.onToolCancel
	s.changeMu.Unlock()
	if fn != nil {
		fn(append([]int64(nil), ids...))
	}
}

// SetAlertHook registers a callback invoked after transaction COMMIT whenever
// a critical alert event occurs (e.g. member cooldown or max_turns completion).
func (s *Store) SetAlertHook(fn func(AlertEvent)) {
	s.changeMu.Lock()
	s.onAlert = fn
	s.changeMu.Unlock()
}

func (s *Store) notifyAlerts(events []AlertEvent) {
	if len(events) == 0 {
		return
	}
	s.changeMu.Lock()
	fn := s.onAlert
	s.changeMu.Unlock()
	if fn != nil {
		for _, ev := range events {
			if ev.Reason != "" {
				ev.Reason = RedactSecrets(ev.Reason, nil)
			}
			fn(ev)
		}
	}
}

func readPoolSize() int {
	n := runtime.NumCPU()
	if n < DefaultReadPoolSize {
		n = DefaultReadPoolSize
	}
	if n > maxReadPoolSize {
		n = maxReadPoolSize
	}
	return n
}

// Open creates parent directories and opens SQLite (default) or PostgreSQL
// when path starts with postgres:// or postgresql://.
// An encryption key of at least 32 bytes is required for token encryption.
func Open(path string, encryptionKey ...[]byte) (*Store, error) {
	if len(encryptionKey) == 0 || len(encryptionKey[0]) < 32 {
		return nil, errors.New("store: TOKEN_ENCRYPTION_KEY is required (at least 32 bytes)")
	}
	if isPostgresDSN(path) {
		pgDB, err := openPostgres(context.Background(), path)
		if err != nil {
			return nil, err
		}
		if err := migratePostgres(context.Background(), pgDB); err != nil {
			_ = pgDB.Close()
			return nil, err
		}
		exec := dialectExecutor{inner: pgDB, dialect: dialectPostgres}
		s := &Store{
			dbPath:             path,
			dialect:            dialectPostgres,
			db:                 pgDB,
			ro:                 pgDB,
			w:                  exec,
			r:                  exec,
			presence:           map[string]presenceEntry{},
			botSeen:            map[int64]map[string]int64{},
			presenceCh:         make(chan presenceTouch, presenceQueueSize),
			presenceStop:       make(chan struct{}),
			lastPruneMs:        time.Now().UnixMilli(),
			turnTimeoutMs:      DefaultTurnTimeoutSec * 1000,
			cooldownThreshold:  DefaultCooldownThreshold,
			cooldownDurationMs: DefaultCooldownDurationSec * 1000,
		}
		s.SetEncryptionKey(encryptionKey[0])
		s.startTurnWriter()
		s.presenceWG.Add(1)
		go s.presenceLoop()
		return s, nil
	}

	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Serialize writes: one connection is enough for this workload and
	// keeps BEGIN IMMEDIATE transactions free of busy errors.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{
		dbPath:             path,
		dialect:            dialectSQLite,
		db:                 db,
		w:                  db,
		presence:           map[string]presenceEntry{},
		botSeen:            map[int64]map[string]int64{},
		presenceCh:         make(chan presenceTouch, presenceQueueSize),
		presenceStop:       make(chan struct{}),
		lastPruneMs:        time.Now().UnixMilli(),
		turnTimeoutMs:      DefaultTurnTimeoutSec * 1000,
		cooldownThreshold:  DefaultCooldownThreshold,
		cooldownDurationMs: DefaultCooldownDurationSec * 1000,
	}
	s.SetEncryptionKey(encryptionKey[0])
	// MaxOpenConns=1 pins every PRAGMA below to the single writer conn.
	// Read-side tuning (temp_store, cache_size, mmap) travels in the read DSN:
	// on the writer those pragmas measurably slowed small commits.
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA foreign_keys=ON",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA journal_size_limit=67108864",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}

	// Read-only pool. PRAGMAs are per connection, so they travel in the DSN:
	// every pooled reader gets them, not just the first one Exec ran on.
	// mmap is read-pool-only: memory-mapped reads are much faster, while the
	// single writer commits small transactions and pays the dirty-page cost.
	roDSN := sqliteFileURI(path) + "?mode=ro" +
		"&_pragma=busy_timeout(5000)&_pragma=query_only(1)" +
		"&_pragma=temp_store(2)&_pragma=cache_size(-20000)&_pragma=mmap_size(67108864)"
	ro, err := sql.Open("sqlite", roDSN)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open read pool: %w", err)
	}
	poolSize := readPoolSize()
	ro.SetMaxOpenConns(poolSize)
	ro.SetMaxIdleConns(poolSize)
	if err := ro.Ping(); err != nil {
		ro.Close()
		db.Close()
		return nil, fmt.Errorf("ping read pool: %w", err)
	}
	s.ro = ro
	s.r = ro

	s.startTurnWriter()
	s.presenceWG.Add(1)
	go s.presenceLoop()
	return s, nil
}

// sqliteURIPathEscaper escapes the characters that terminate or reparse a URI
// path component. DB_PATH is operator-supplied, so a directory such as
// "data#1" must stay part of the path: unescaped, "#" starts a URI fragment
// and the read pool silently opens a different file than the writer, which
// fails every read with "no such table" instead of reporting the bad path.
// "%" is escaped first so existing escapes cannot be reintroduced.
var sqliteURIPathEscaper = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F")

// sqliteFileURI returns the "file:" URI for a SQLite database path.
func sqliteFileURI(path string) string {
	return "file:" + sqliteURIPathEscaper.Replace(filepath.ToSlash(path))
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.stopTurnWriter()
		close(s.presenceStop)
		s.presenceWG.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.FlushPresence(ctx)
		cancel()
	})
	if s.ro != nil && s.ro != s.db {
		_ = s.ro.Close()
	}
	return s.db.Close()
}

// touchPresence records a room touch. It updates the in-memory presence on
// EVERY request so the online decision is always instant and accurate.
// Writes to SQLite are queued periodically (at most once every 30 seconds)
// so a polling room never blocks on database transactions.
func (s *Store) touchPresence(m Member, nowMs int64) {
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()

	// Update botSeen map for fast group-level online lookups
	if s.botSeen[m.GroupID] == nil {
		s.botSeen[m.GroupID] = map[string]int64{}
	}
	s.botSeen[m.GroupID][m.BotID] = nowMs

	entry, seen := s.presence[m.AgentToken]
	if !seen {
		entry = presenceEntry{
			lastSeenMs: nowMs,
			lastDBMs:   nowMs,
			groupID:    m.GroupID,
			botID:      m.BotID,
		}
		s.presence[m.AgentToken] = entry
		select {
		case s.presenceCh <- presenceTouch{token: m.AgentToken, nowMs: nowMs}:
		default:
		}
	} else {
		// In-memory presence is always refreshed on every request
		entry.lastSeenMs = nowMs
		// Database write is queued only if PresenceWriteInterval elapsed
		if nowMs-entry.lastDBMs >= PresenceWriteInterval {
			entry.lastDBMs = nowMs
			select {
			case s.presenceCh <- presenceTouch{token: m.AgentToken, nowMs: nowMs}:
			default:
			}
		}
		s.presence[m.AgentToken] = entry
	}

	if nowMs-s.lastPruneMs > presencePruneInterval {
		for k, e := range s.presence {
			if nowMs-e.lastSeenMs > presencePruneInterval {
				delete(s.presence, k)
			}
		}
		for gid, bmap := range s.botSeen {
			for bid, at := range bmap {
				if nowMs-at > presencePruneInterval {
					delete(bmap, bid)
				}
			}
			if len(bmap) == 0 {
				delete(s.botSeen, gid)
			}
		}
		s.lastPruneMs = nowMs
	}
	if len(s.presence) > 8192 {
		for k, e := range s.presence {
			if nowMs-e.lastSeenMs > PresenceWriteInterval {
				delete(s.presence, k)
			}
			if len(s.presence) <= 4096 {
				break
			}
		}
	}
}

// FlushPresence drains the queue and writes every pending last_seen_at in a
// single transaction. Safe to call concurrently with touchPresence.
func (s *Store) FlushPresence(ctx context.Context) error {
	pending := make(map[string]int64, len(s.presenceCh))
	for {
		select {
		case p := <-s.presenceCh:
			if p.nowMs > pending[p.token] {
				pending[p.token] = p.nowMs
			}
			continue
		default:
		}
		break
	}
	if len(pending) == 0 {
		return nil
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		stmt, err := conn.PrepareContext(ctx,
			"UPDATE bot_members SET last_seen_at = ? WHERE token_hash = ?")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for token, at := range pending {
			h := HashToken(token)
			if _, err := stmt.ExecContext(ctx, at, h); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) presenceLoop() {
	defer s.presenceWG.Done()
	ticker := time.NewTicker(presenceFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.presenceStop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.FlushPresence(ctx)
			cancel()
		}
	}
}

// onlinePresence returns the bot IDs of one group that touched the room
// within the online window, so a member's first read already sees itself
// online even though the database write is still queued.
func (s *Store) onlinePresence(groupID, nowMs int64) map[string]bool {
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	var out map[string]bool
	if mGroup, ok := s.botSeen[groupID]; ok {
		for botID, seenAt := range mGroup {
			if nowMs-seenAt <= OnlineWindowMs {
				if out == nil {
					out = map[string]bool{}
				}
				out[botID] = true
			}
		}
	}
	// Fallback to presence token map for any unmapped tokens
	for _, e := range s.presence {
		if e.groupID == groupID && nowMs-e.lastSeenMs <= OnlineWindowMs {
			if out == nil {
				out = map[string]bool{}
			}
			out[e.botID] = true
		}
	}
	return out
}

func (s *Store) clearGroupPresence(groupID int64) {
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	delete(s.botSeen, groupID)
	for token, entry := range s.presence {
		if entry.groupID == groupID {
			delete(s.presence, token)
		}
	}
}

// MemberExistsByToken performs a read-only lookup verifying if a token belongs to
// an existing member. It does NOT update presence or mutate any database state.
func (s *Store) MemberExistsByToken(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	h := HashToken(token)
	var count int
	err := s.readExec().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM bot_members b
		WHERE b.token_hash = ?
		  AND NOT EXISTS (
			SELECT 1 FROM managed_agents ma
			WHERE ma.group_id = b.group_id AND ma.bot_id = b.bot_id
		  )`,
		h).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// SetTurnTimeout configures the sweep timeout for silent real bots.
func (s *Store) SetTurnTimeout(seconds int64) {
	if seconds > 0 {
		s.turnTimeoutMs = seconds * 1000
	}
}

// SetCooldownPolicy configures consecutive failures/timeouts before a member
// enters automatic cooldown and how long (in seconds) that cooldown lasts.
func (s *Store) SetCooldownPolicy(threshold, durationSec int64) {
	if threshold >= 1 {
		s.cooldownThreshold = threshold
	}
	if durationSec >= 1 {
		s.cooldownDurationMs = durationSec * 1000
	}
}

type schemaMigration struct {
	version int
	name    string
	apply   func(ctx context.Context, conn sqlExecutor) error
}

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  applied_at INTEGER NOT NULL
);
`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	migrations := []schemaMigration{
		{
			version: 1,
			name:    "001_initial_tables",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS groups (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  topic TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'waiting_for_leader',
  turn_mode TEXT NOT NULL DEFAULT 'auto_round_robin',
  max_turns INTEGER NOT NULL DEFAULT 20,
  turn_seq INTEGER NOT NULL DEFAULT 1,
  current_turn_bot_id TEXT,
  turn_queue TEXT NOT NULL DEFAULT '[]',
  mock_delay_sec INTEGER NOT NULL DEFAULT 12,
  turn_started_at INTEGER NOT NULL DEFAULT 0,
  skip_streak INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS bot_members (
  group_id INTEGER NOT NULL REFERENCES groups(id),
  bot_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  role_title TEXT NOT NULL DEFAULT '',
  accent_color TEXT NOT NULL DEFAULT '',
  is_mock INTEGER NOT NULL DEFAULT 0,
  token_hash TEXT NOT NULL DEFAULT '',
  token_enc TEXT NOT NULL DEFAULT '',
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (group_id, bot_id)
);
CREATE TABLE IF NOT EXISTS messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id),
  turn_seq INTEGER,
  sender_bot_id TEXT NOT NULL DEFAULT '',
  sender_name TEXT NOT NULL DEFAULT '',
  sender_color TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'bot',
  content TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS admin_sessions (
  id TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_active_at INTEGER NOT NULL DEFAULT 0,
  revoked_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_messages_group ON messages(group_id, id);
CREATE INDEX IF NOT EXISTS idx_members_group_mock ON bot_members(group_id, is_mock);
CREATE INDEX IF NOT EXISTS idx_groups_updated ON groups(updated_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_groups_status ON groups(status);
CREATE INDEX IF NOT EXISTS idx_admin_sessions_expires ON admin_sessions(expires_at);
DROP INDEX IF EXISTS idx_members_group;
DROP INDEX IF EXISTS idx_members_presence;
`)
				return err
			},
		},
		{
			version: 2,
			name:    "002_harden_tokens_and_turn_uniqueness",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "bot_members", "token_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				if _, err := ensureConnColumn(ctx, conn, "bot_members", "token_enc", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				// System auto-pause messages historically shared turn_seq with the bot
				// reply that triggered the pause. Null them out before creating the
				// unique turn index; future system messages are inserted with NULL.
				if _, err := conn.ExecContext(ctx,
					`UPDATE messages SET turn_seq = NULL WHERE sender_bot_id = 'system' AND turn_seq IS NOT NULL;`); err != nil {
					return fmt.Errorf("migration 2: clear system turn_seq: %w", err)
				}
				dupRows, err := conn.QueryContext(ctx,
					`SELECT group_id, turn_seq, COUNT(*) c
					 FROM messages
					 WHERE turn_seq IS NOT NULL
					 GROUP BY group_id, turn_seq
					 HAVING c > 1`)
				if err != nil {
					return fmt.Errorf("migration 2: check duplicate turn_seq: %w", err)
				}
				var conflicts []string
				for dupRows.Next() {
					var groupID, turnSeq, count int64
					if err := dupRows.Scan(&groupID, &turnSeq, &count); err != nil {
						dupRows.Close()
						return fmt.Errorf("migration 2: scan duplicate turn_seq: %w", err)
					}
					conflicts = append(conflicts, fmt.Sprintf("group=%d turn_seq=%d count=%d", groupID, turnSeq, count))
				}
				if err := dupRows.Err(); err != nil {
					dupRows.Close()
					return fmt.Errorf("migration 2: iterate duplicate turn_seq: %w", err)
				}
				dupRows.Close()
				if len(conflicts) > 0 {
					return fmt.Errorf("migration 2: duplicate (group_id, turn_seq) rows remain; resolve before creating idx_messages_group_turn: %s", strings.Join(conflicts, "; "))
				}
				if _, err := conn.ExecContext(ctx,
					`CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_group_turn ON messages(group_id, turn_seq) WHERE turn_seq IS NOT NULL;`); err != nil {
					return err
				}
				if _, err := conn.ExecContext(ctx,
					`CREATE INDEX IF NOT EXISTS idx_members_token_hash ON bot_members(token_hash);`); err != nil {
					return err
				}
				return nil
			},
		},
		{
			version: 3,
			name:    "003_drop_agent_token_column",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				hasCol, err := hasConnColumn(ctx, conn, "bot_members", "agent_token")
				if err != nil {
					return err
				}
				if !hasCol {
					return nil
				}
				if _, err := conn.ExecContext(ctx, "ALTER TABLE bot_members DROP COLUMN agent_token;"); err != nil {
					// Legacy schemas may declare agent_token as UNIQUE; SQLite cannot
					// DROP COLUMN on UNIQUE-constrained columns. Rebuild the table.
					if !strings.Contains(err.Error(), "cannot drop UNIQUE column") {
						return err
					}
					if err := rebuildBotMembersWithoutAgentToken(ctx, conn); err != nil {
						return fmt.Errorf("migration 3: rebuild bot_members without agent_token: %w", err)
					}
				}
				return nil
			},
		},
		{
			version: 4,
			name:    "004_tools",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS tools (
  id                  INTEGER PRIMARY KEY AUTOINCREMENT,
  name                TEXT    NOT NULL,
  description         TEXT    NOT NULL DEFAULT '',
  input_schema        TEXT    NOT NULL DEFAULT '{}',
  timeout_ms          INTEGER NOT NULL DEFAULT 5000,
  enabled             INTEGER NOT NULL DEFAULT 1,
  kind                TEXT    NOT NULL DEFAULT 'builtin',
  webhook_url         TEXT    NOT NULL DEFAULT '',
  webhook_headers_enc TEXT    NOT NULL DEFAULT '',
  webhook_secret_enc  TEXT    NOT NULL DEFAULT '',
  created_at          INTEGER NOT NULL DEFAULT 0,
  updated_at          INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tools_name ON tools(name);

CREATE TABLE IF NOT EXISTS member_tools (
  group_id         INTEGER NOT NULL,
  bot_id           TEXT    NOT NULL,
  tool_id          INTEGER NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
  enabled          INTEGER NOT NULL DEFAULT 1,
  max_calls_per_turn INTEGER NOT NULL DEFAULT 3,
  PRIMARY KEY (group_id, bot_id, tool_id),
  FOREIGN KEY (group_id, bot_id) REFERENCES bot_members(group_id, bot_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_member_tools_tool ON member_tools(tool_id);

CREATE TABLE IF NOT EXISTS tool_calls (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id     INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id       TEXT    NOT NULL,
  tool_id      INTEGER NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
  call_id      TEXT    NOT NULL,
  turn_seq     INTEGER NOT NULL,
  status       TEXT    NOT NULL DEFAULT 'pending',
  arguments    TEXT    NOT NULL DEFAULT '{}',
  result       TEXT    NOT NULL DEFAULT '',
  error_msg    TEXT    NOT NULL DEFAULT '',
  duration_ms  INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL DEFAULT 0,
  completed_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE (group_id, bot_id, call_id)
);
CREATE INDEX IF NOT EXISTS idx_tool_calls_group   ON tool_calls(group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_tool_calls_pending ON tool_calls(status) WHERE status = 'pending';
`)
				return err
			},
		},
		{
			version: 5,
			name:    "005_managed_agents",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// llm_connections holds one provider connection. The API key is
				// AES-256-GCM encrypted with AAD bound to the row ID; there is no
				// base_url column because the provider origin is fixed in code.
				// llm_model_prices hangs prices off (connection, model), not the
				// connection alone, because two models can cost different amounts.
				// managed_agents links a real bot_members row (no token) to a model
				// and its limits. agent_runs records one attempt per row; the
				// unique (group, bot, turn_seq, turn_started_at, attempt) key plus
				// the partial open-run index make a second automatic run for the
				// same turn instance impossible at the storage level, while an
				// explicit admin retry still appends a new attempt.
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS llm_connections (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  provider          TEXT    NOT NULL,
  label             TEXT    NOT NULL DEFAULT '',
  api_key_enc       TEXT    NOT NULL DEFAULT '',
  api_key_last4     TEXT    NOT NULL DEFAULT '',
  model_hint        TEXT    NOT NULL DEFAULT '',
  last_checked_at   INTEGER NOT NULL DEFAULT 0,
  last_check_status TEXT    NOT NULL DEFAULT '',
  last_check_error  TEXT    NOT NULL DEFAULT '',
  created_at        INTEGER NOT NULL DEFAULT 0,
  updated_at        INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_connections_provider ON llm_connections(provider);

CREATE TABLE IF NOT EXISTS llm_model_prices (
  connection_id        INTEGER NOT NULL REFERENCES llm_connections(id) ON DELETE CASCADE,
  model                TEXT    NOT NULL,
  input_micros_per_1m  INTEGER NOT NULL DEFAULT 0,
  output_micros_per_1m INTEGER NOT NULL DEFAULT 0,
  currency             TEXT    NOT NULL DEFAULT 'USD',
  updated_at           INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (connection_id, model)
);

CREATE TABLE IF NOT EXISTS managed_agents (
  id                   INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id             INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id               TEXT    NOT NULL,
  connection_id        INTEGER NOT NULL REFERENCES llm_connections(id) ON DELETE RESTRICT,
  model                TEXT    NOT NULL DEFAULT '',
  persona              TEXT    NOT NULL DEFAULT '',
  max_output_tokens    INTEGER NOT NULL DEFAULT 512,
  context_max_messages INTEGER NOT NULL DEFAULT 20,
  context_max_chars    INTEGER NOT NULL DEFAULT 12000,
  daily_run_limit      INTEGER NOT NULL DEFAULT 50,
  daily_budget_micros  INTEGER,
  enabled              INTEGER NOT NULL DEFAULT 1,
  created_at           INTEGER NOT NULL DEFAULT 0,
  updated_at           INTEGER NOT NULL DEFAULT 0,
  UNIQUE (group_id, bot_id),
  FOREIGN KEY (group_id, bot_id) REFERENCES bot_members(group_id, bot_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_managed_agents_connection ON managed_agents(connection_id);

CREATE TABLE IF NOT EXISTS agent_runs (
  id                INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id          INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id            TEXT    NOT NULL,
  agent_id          INTEGER REFERENCES managed_agents(id) ON DELETE SET NULL,
  turn_seq          INTEGER NOT NULL,
  turn_started_at   INTEGER NOT NULL DEFAULT 0,
  attempt           INTEGER NOT NULL DEFAULT 1 CHECK (attempt >= 1),
  retry_of          INTEGER REFERENCES agent_runs(id) ON DELETE SET NULL,
  status            TEXT    NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued','running','completed','failed','interrupted','cancelled','discarded')),
  provider          TEXT    NOT NULL DEFAULT '',
  model             TEXT    NOT NULL DEFAULT '',
  request_msg_count INTEGER NOT NULL DEFAULT 0,
  request_chars     INTEGER NOT NULL DEFAULT 0,
  prompt_tokens     INTEGER,
  completion_tokens INTEGER,
  total_tokens      INTEGER,
  est_cost_micros   INTEGER,
  cost_micros       INTEGER,
  cost_basis        TEXT    NOT NULL DEFAULT 'none'
                    CHECK (cost_basis IN ('none','estimate','usage')),
  response_chars    INTEGER NOT NULL DEFAULT 0,
  message_id        INTEGER REFERENCES messages(id) ON DELETE SET NULL,
  error_code        TEXT    NOT NULL DEFAULT '',
  error_msg         TEXT    NOT NULL DEFAULT '',
  created_at        INTEGER NOT NULL DEFAULT 0,
  started_at        INTEGER NOT NULL DEFAULT 0,
  finished_at       INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_attempt
  ON agent_runs(group_id, bot_id, turn_seq, turn_started_at, attempt);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_open
  ON agent_runs(group_id, bot_id, turn_seq, turn_started_at)
  WHERE status IN ('queued','running');
CREATE INDEX IF NOT EXISTS idx_agent_runs_group ON agent_runs(group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_agent_runs_agent_day ON agent_runs(agent_id, created_at);
CREATE INDEX IF NOT EXISTS idx_agent_runs_status ON agent_runs(status);
`)
				return err
			},
		},
		{
			version: 6,
			name:    "006_agent_run_turn_identity",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// A turn is identified by (group_id, bot_id, turn_seq). The
				// clock may move on resume, skip or retry without starting a
				// new turn, so the uniqueness defences must not include it.
				// Any duplicate open run left by the old clock-based index
				// is discarded first (the earliest attempt is kept).
				_, err := conn.ExecContext(ctx, `
DROP INDEX IF EXISTS idx_agent_runs_attempt;
DROP INDEX IF EXISTS idx_agent_runs_open;
UPDATE agent_runs
SET attempt = (
  SELECT COUNT(*) FROM agent_runs AS a
  WHERE a.group_id = agent_runs.group_id
    AND a.bot_id = agent_runs.bot_id
    AND a.turn_seq = agent_runs.turn_seq
    AND a.id <= agent_runs.id
);
UPDATE agent_runs
SET status = 'discarded',
    error_code = 'duplicate_open_run',
    error_msg = 'superseded while tightening the turn identity',
    finished_at = CAST(strftime('%s','now') AS INTEGER) * 1000
WHERE status IN ('queued','running')
  AND id NOT IN (
    SELECT MIN(id) FROM agent_runs
    WHERE status IN ('queued','running')
    GROUP BY group_id, bot_id, turn_seq
  );
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_attempt
  ON agent_runs(group_id, bot_id, turn_seq, attempt);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_open
  ON agent_runs(group_id, bot_id, turn_seq)
  WHERE status IN ('queued','running');
`)
				return err
			},
		},
		{
			version: 7,
			name:    "007_turn_epoch_and_cost_confirmation",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// turn_epoch is the stable identity of one turn assignment. It
				// never changes on pause/resume, restart or retry, and changes
				// on every new assignment (reply advance, skip rotation, leader
				// assignment, reassignment after a member leaves).
				groupsAdded, err := ensureConnColumn(ctx, conn, "groups", "turn_epoch",
					"INTEGER NOT NULL DEFAULT 0")
				if err != nil {
					return err
				}
				runsAdded, err := ensureConnColumn(ctx, conn, "agent_runs", "turn_epoch",
					"INTEGER NOT NULL DEFAULT 0")
				if err != nil {
					return err
				}
				// cost_confirmed=1 means the provider reported the cost itself;
				// 0 means the cost was computed from reported usage and a stored
				// price. Historical rows cannot be told apart, so they stay 0.
				if _, err := ensureConnColumn(ctx, conn, "agent_runs", "cost_confirmed",
					"INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				if groupsAdded {
					if _, err := conn.ExecContext(ctx, "UPDATE groups SET turn_epoch = turn_seq"); err != nil {
						return err
					}
				}
				if runsAdded {
					if _, err := conn.ExecContext(ctx, "UPDATE agent_runs SET turn_epoch = turn_seq"); err != nil {
						return err
					}
				}
				_, err = conn.ExecContext(ctx, `
DROP INDEX IF EXISTS idx_agent_runs_attempt;
DROP INDEX IF EXISTS idx_agent_runs_open;
UPDATE agent_runs
SET attempt = (
  SELECT COUNT(*) FROM agent_runs AS a
  WHERE a.group_id = agent_runs.group_id
    AND a.bot_id = agent_runs.bot_id
    AND a.turn_epoch = agent_runs.turn_epoch
    AND a.id <= agent_runs.id
);
UPDATE agent_runs
SET status = 'discarded',
    error_code = 'duplicate_open_run',
    error_msg = 'superseded while tightening the turn identity',
    finished_at = CAST(strftime('%s','now') AS INTEGER) * 1000
WHERE status IN ('queued','running')
  AND id NOT IN (
    SELECT MIN(id) FROM agent_runs
    WHERE status IN ('queued','running')
    GROUP BY group_id, bot_id, turn_epoch
  );
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_attempt
  ON agent_runs(group_id, bot_id, turn_epoch, attempt);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_open
  ON agent_runs(group_id, bot_id, turn_epoch)
  WHERE status IN ('queued','running');
`)
				return err
			},
		},
		{
			version: 8,
			name:    "008_tool_calls_turn_epoch",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "tool_calls", "turn_epoch",
					"INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE INDEX IF NOT EXISTS idx_tool_calls_turn_epoch
  ON tool_calls(group_id, bot_id, tool_id, turn_epoch, status);
`)
				return err
			},
		},
		{
			version: 9,
			name:    "009_tool_calls_execution_started",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "tool_calls", "execution_started_at",
					"INTEGER NULL"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE INDEX IF NOT EXISTS idx_tool_calls_quota_epoch
  ON tool_calls(group_id, bot_id, tool_id, turn_epoch, status, execution_started_at);
`)
				return err
			},
		},
		{
			version: 10,
			name:    "010_revoke_managed_agent_tokens",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				_, err := conn.ExecContext(ctx, `
UPDATE bot_members
SET token_hash = '', token_enc = ''
WHERE (token_hash != '' OR token_enc != '')
  AND EXISTS (
    SELECT 1 FROM managed_agents ma
    WHERE ma.group_id = bot_members.group_id
      AND ma.bot_id = bot_members.bot_id
  );
`)
				return err
			},
		},
		{
			version: 11,
			name:    "011_member_role_prompt",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				_, err := ensureConnColumn(ctx, conn, "bot_members", "role_prompt",
					"TEXT NOT NULL DEFAULT ''")
				return err
			},
		},
		{
			version: 12,
			name:    "012_parallel_round_message_index",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// Parallel rounds store multiple bot replies under the same
				// round turn_seq while preserving one-reply-per-bot-per-turn
				// uniqueness.
				_, err := conn.ExecContext(ctx, `
DROP INDEX IF EXISTS idx_messages_group_turn;
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_group_turn
  ON messages(group_id, turn_seq, sender_bot_id) WHERE turn_seq IS NOT NULL;
`)
				return err
			},
		},
		{
			version: 13,
			name:    "013_member_health_and_cooldown",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				cols := [][2]string{
					{"consecutive_failures", "INTEGER NOT NULL DEFAULT 0"},
					{"last_latency_ms", "INTEGER NOT NULL DEFAULT 0"},
					{"avg_latency_ms", "INTEGER NOT NULL DEFAULT 0"},
					{"response_count", "INTEGER NOT NULL DEFAULT 0"},
					{"cooldown_until", "INTEGER NOT NULL DEFAULT 0"},
					{"cooldown_reason", "TEXT NOT NULL DEFAULT ''"},
				}
				for _, c := range cols {
					if _, err := ensureConnColumn(ctx, conn, "bot_members", c[0], c[1]); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			version: 14,
			name:    "014_shared_context_skills_and_summaries",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "groups", "shared_context",
					"TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS group_skills (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  content TEXT NOT NULL,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE (group_id, name)
);
CREATE INDEX IF NOT EXISTS idx_group_skills_group ON group_skills(group_id, id);

CREATE TABLE IF NOT EXISTS group_summaries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  summary_seq INTEGER NOT NULL,
  turn_seq INTEGER NOT NULL,
  content TEXT NOT NULL,
  created_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE (group_id, summary_seq)
);
CREATE INDEX IF NOT EXISTS idx_group_summaries_group ON group_summaries(group_id, summary_seq);
`)
				return err
			},
		},
		{
			version: 15,
			name:    "015_health_samples_and_usage_metrics",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				cols := [][2]string{
					{"skip_count", "INTEGER NOT NULL DEFAULT 0"},
					{"last_activity_at", "INTEGER NOT NULL DEFAULT 0"},
					{"latency_samples", "TEXT NOT NULL DEFAULT '[]'"},
				}
				for _, c := range cols {
					if _, err := ensureConnColumn(ctx, conn, "bot_members", c[0], c[1]); err != nil {
						return err
					}
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS room_usage_records (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  turn_seq INTEGER NOT NULL,
  prompt_tokens INTEGER,
  completion_tokens INTEGER,
  total_tokens INTEGER,
  cost_micros INTEGER,
  est_cost_micros INTEGER,
  currency TEXT NOT NULL DEFAULT '',
  cost_basis TEXT NOT NULL DEFAULT '',
  cost_confirmed INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_room_usage_group_bot ON room_usage_records(group_id, bot_id);
`)
				return err
			},
		},
		{
			version: 16,
			name:    "016_message_envelope_and_group_notes",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				msgCols := [][2]string{
					{"intent", "TEXT NOT NULL DEFAULT ''"},
					{"reply_to_id", "INTEGER NOT NULL DEFAULT 0"},
					{"addressed_to", "TEXT NOT NULL DEFAULT ''"},
				}
				for _, c := range msgCols {
					if _, err := ensureConnColumn(ctx, conn, "messages", c[0], c[1]); err != nil {
						return err
					}
				}
				grpCols := [][2]string{
					{"directed_streak", "INTEGER NOT NULL DEFAULT 0"},
					{"last_handoff_at", "INTEGER NOT NULL DEFAULT 0"},
				}
				for _, c := range grpCols {
					if _, err := ensureConnColumn(ctx, conn, "groups", c[0], c[1]); err != nil {
						return err
					}
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS group_notes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL DEFAULT '',
  bot_name TEXT NOT NULL DEFAULT '',
  turn_seq INTEGER NOT NULL DEFAULT 0,
  content TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_group_notes_group ON group_notes(group_id, id DESC);
`)
				return err
			},
		},
		{
			version: 17,
			name:    "017_runs_turns_and_budget",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// runs/turns are an additive ledger: groups and bot_members keep
				// their shape, so every existing query and test still works.
				if _, err := ensureConnColumn(ctx, conn, "groups", "budget_micros",
					"INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'active',
  end_reason TEXT NOT NULL DEFAULT '',
  end_note TEXT NOT NULL DEFAULT '',
  tokens_total INTEGER NOT NULL DEFAULT 0,
  cost_micros INTEGER NOT NULL DEFAULT 0,
  budget_micros INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER NOT NULL DEFAULT 0,
  ended_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_runs_group_started ON runs(group_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_group_status ON runs(group_id, status);

CREATE TABLE IF NOT EXISTS turns (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  group_id INTEGER NOT NULL DEFAULT 0,
  member_id TEXT NOT NULL DEFAULT '',
  seq INTEGER NOT NULL DEFAULT 0,
  model TEXT NOT NULL DEFAULT '',
  prompt_snapshot TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  tokens_in INTEGER NOT NULL DEFAULT 0,
  tokens_out INTEGER NOT NULL DEFAULT 0,
  latency_ms INTEGER NOT NULL DEFAULT 0,
  cost_micros INTEGER NOT NULL DEFAULT 0,
  timeout INTEGER NOT NULL DEFAULT 0,
  retries INTEGER NOT NULL DEFAULT 0,
  repetition_score DOUBLE PRECISION NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_turns_run_seq ON turns(run_id, seq);
`)
				return err
			},
		},
		{
			version: 18,
			name:    "018_policies_and_verdict",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "groups", "policy_id",
					"INTEGER"); err != nil {
					return err
				}
				if _, err := ensureConnColumn(ctx, conn, "runs", "policy_id",
					"INTEGER"); err != nil {
					return err
				}
				if _, err := ensureConnColumn(ctx, conn, "runs", "verdict_json",
					"TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS policies (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT 'rules',
  speaker_strategy TEXT NOT NULL DEFAULT 'rules',
  max_rounds INTEGER NOT NULL DEFAULT 20,
  budget_micros INTEGER NOT NULL DEFAULT 0,
  end_rules_json TEXT NOT NULL DEFAULT '',
  judge_rubric_json TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0
);
`)
				return err
			},
		},
		{
			version: 19,
			name:    "019_personas_and_human_member",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				if _, err := ensureConnColumn(ctx, conn, "bot_members", "persona_id",
					"INTEGER"); err != nil {
					return err
				}
				if _, err := ensureConnColumn(ctx, conn, "bot_members", "member_type",
					"TEXT NOT NULL DEFAULT 'bot'"); err != nil {
					return err
				}
				_, err := conn.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS personas (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL DEFAULT '',
  stance TEXT NOT NULL DEFAULT '',
  style TEXT NOT NULL DEFAULT '',
  constraints TEXT NOT NULL DEFAULT '',
  examples_json TEXT NOT NULL DEFAULT '[]',
  is_builtin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
`)
				return err
			},
		},
		{
			version: 20,
			name:    "020_group_templates",
			apply: func(ctx context.Context, conn sqlExecutor) error {
				// template_slug is nullable so every existing group keeps its
				// exact behaviour; only groups created from a template set it.
				_, err := ensureConnColumn(ctx, conn, "groups", "template_slug",
					"TEXT NULL")
				return err
			},
		},
	}

	for _, m := range migrations {
		var applied int
		err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations WHERE version = ?", m.version).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", m.version, err)
		}
		if applied > 0 {
			continue
		}

		if m.version == 3 {
			// Encrypt any plaintext tokens before dropping the legacy agent_token column
			if err := s.migrateUnencryptedTokens(ctx); err != nil {
				return fmt.Errorf("pre-migration 3 token encryption: %w", err)
			}
		}

		err = s.immediateTx(ctx, func(txCtx context.Context, conn sqlExecutor) error {
			if err := m.apply(txCtx, conn); err != nil {
				return fmt.Errorf("apply migration %d (%s): %w", m.version, m.name, err)
			}
			_, err = conn.ExecContext(txCtx,
				"INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)",
				m.version, m.name, time.Now().UnixMilli())
			return err
		})
		if err != nil {
			return err
		}
	}

	if err := s.ensureColumn(ctx, "groups", "skip_streak", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "groups", "current_turn_bot_id", "TEXT"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "token_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "token_enc", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "admin_sessions", "last_active_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "role_prompt", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "consecutive_failures", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "last_latency_ms", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "avg_latency_ms", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "response_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "cooldown_until", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "cooldown_reason", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "groups", "shared_context", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "skip_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "last_activity_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "bot_members", "latency_samples", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "groups", "budget_micros", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}

	return s.migrateUnencryptedTokens(ctx)
}

func hasConnColumn(ctx context.Context, conn sqlExecutor, table, col string) (bool, error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) hasColumn(ctx context.Context, table, col string) (bool, error) {
	rows, err := ctxQuery(ctx, s.db, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ensureConnColumn adds a column when it is missing and reports whether it
// added it now, so a migration can backfill only columns it just created.
func ensureConnColumn(ctx context.Context, conn sqlExecutor, table, col, colDef string) (bool, error) {
	rows, err := conn.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			found = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if !found {
		if _, err := conn.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+col+" "+colDef); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func rebuildBotMembersWithoutAgentToken(ctx context.Context, conn sqlExecutor) error {
	if _, err := conn.ExecContext(ctx, `ALTER TABLE bot_members RENAME TO bot_members_old;`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `
CREATE TABLE bot_members (
  group_id INTEGER NOT NULL REFERENCES groups(id),
  bot_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  role_title TEXT NOT NULL DEFAULT '',
  accent_color TEXT NOT NULL DEFAULT '',
  is_mock INTEGER NOT NULL DEFAULT 0,
  token_hash TEXT NOT NULL DEFAULT '',
  token_enc TEXT NOT NULL DEFAULT '',
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (group_id, bot_id)
);`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `
INSERT INTO bot_members (group_id, bot_id, name, role_title, accent_color, is_mock, token_hash, token_enc, last_seen_at)
SELECT group_id, bot_id, name, role_title, accent_color, is_mock, token_hash, token_enc, last_seen_at
FROM bot_members_old;`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `DROP TABLE bot_members_old;`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_members_group_mock ON bot_members(group_id, is_mock);`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_members_token_hash ON bot_members(token_hash);`); err != nil {
		return err
	}
	return nil
}

func (s *Store) ensureColumn(ctx context.Context, table, col, colDef string) error {
	rows, err := ctxQuery(ctx, s.db, "PRAGMA table_info("+table+")")
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == col {
			found = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+col+" "+colDef); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrateUnencryptedTokens(ctx context.Context) error {
	hasCol, err := s.hasColumn(ctx, "bot_members", "agent_token")
	if err != nil {
		return err
	}
	if !hasCol {
		return nil
	}
	var count int
	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM bot_members WHERE agent_token != '' AND token_hash = ''").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return nil
	}

	var bakPath string
	isMemory := s.dbPath == "" || s.dbPath == ":memory:" || strings.HasPrefix(s.dbPath, "file::memory:")
	if !isMemory {
		bakPath = s.dbPath + ".bak"
		if _, err := os.Stat(bakPath); err == nil {
			bakPath = fmt.Sprintf("%s.pre_migration_%d.bak", s.dbPath, time.Now().UnixNano())
		}
		// Create empty file with 0600 permissions
		f, err := os.OpenFile(bakPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return fmt.Errorf("create backup file: %w", err)
		}
		_ = f.Close()

		escaped := strings.ReplaceAll(filepath.ToSlash(bakPath), "'", "''")
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
			return fmt.Errorf("pre-migration backup failed: %w", err)
		}
	}

	// 1. Enable secure_delete so overwritten plaintext columns are zeroed in database pages
	if _, err := s.db.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
		return fmt.Errorf("enable secure_delete: %w", err)
	}

	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		rows, err := conn.QueryContext(ctx,
			"SELECT group_id, bot_id, agent_token FROM bot_members WHERE agent_token != '' AND token_hash = ''")
		if err != nil {
			return err
		}
		defer rows.Close()

		type unmigrated struct {
			groupID int64
			botID   string
			token   string
		}
		var list []unmigrated
		for rows.Next() {
			var u unmigrated
			if err := rows.Scan(&u.groupID, &u.botID, &u.token); err != nil {
				return err
			}
			list = append(list, u)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		key := s.key()
		for _, u := range list {
			h := HashToken(u.token)
			enc, err := EncryptToken(key, u.token, MemberAAD(u.groupID, u.botID))
			if err != nil {
				return fmt.Errorf("encrypt token for group %d bot %s: %w", u.groupID, u.botID, err)
			}
			// Legacy schemas declare agent_token as UNIQUE NOT NULL. Overwriting with
			// a per-row sentinel avoids UNIQUE collisions while secure_delete+VACUUM
			// purge the original plaintext bytes. Migration 3 drops the column.
			sentinel := fmt.Sprintf("migrated-%d-%s", u.groupID, u.botID)
			if _, err := conn.ExecContext(ctx,
				"UPDATE bot_members SET token_hash = ?, token_enc = ?, agent_token = ? WHERE group_id = ? AND bot_id = ?",
				h, enc, sentinel, u.groupID, u.botID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	var remaining int
	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM bot_members WHERE agent_token != '' AND agent_token NOT LIKE 'migrated-%'").Scan(&remaining); err != nil {
		return err
	}
	if remaining != 0 {
		return fmt.Errorf("migration verification failed: %d plaintext tokens remain", remaining)
	}

	// 2. Decrypt every token_enc with correct AAD and assert HashToken(plain) == token_hash
	// Any failure halts startup and leaves bakPath intact for administrator inspection.
	key := s.key()
	rows, err := s.db.QueryContext(ctx, "SELECT group_id, bot_id, token_hash, token_enc FROM bot_members WHERE token_enc != ''")
	if err != nil {
		return fmt.Errorf("verify token query: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var gid int64
		var bid, th, te string
		if err := rows.Scan(&gid, &bid, &th, &te); err != nil {
			return fmt.Errorf("scan token row: %w", err)
		}
		plain, err := DecryptToken(key, te, MemberAAD(gid, bid))
		if err != nil {
			return fmt.Errorf("migration verification failed: token_enc for group %d bot %s could not be decrypted: %w", gid, bid, err)
		}
		if HashToken(plain) != th {
			return fmt.Errorf("migration verification failed: token hash mismatch for group %d bot %s", gid, bid)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("verify token rows error: %w", err)
	}

	// 3. Checkpoint WAL and truncate so old pages in WAL are committed and truncated
	if _, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return fmt.Errorf("wal checkpoint truncate: %w", err)
	}

	// 4. Repack database with VACUUM so zeroed free-list pages are completely purged
	if _, err := s.db.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}

	// 5. Delete backup only after all verification steps and disk purges succeed
	if bakPath != "" {
		_ = os.Remove(bakPath)
	}
	return nil
}

// ctxQuery is a tiny helper so migrate can use QueryContext uniformly.
func ctxQuery(ctx context.Context, db *sql.DB, query string) (*sql.Rows, error) {
	return db.QueryContext(ctx, query)
}

// immediateTx runs fn inside an atomic serialized write transaction (SQLite
// BEGIN IMMEDIATE or PostgreSQL transaction guarded by advisory xact lock).
// Group changes and alerts are published only after COMMIT succeeds.
func (s *Store) immediateTx(ctx context.Context, fn func(ctx context.Context, conn sqlExecutor) error) error {
	changes := &txChanges{ids: map[int64]struct{}{}}
	txCtx := context.WithValue(ctx, txChangesKey{}, changes)

	if s.dialect == dialectPostgres {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", postgresAdvisoryWriteLockID); err != nil {
			_ = tx.Rollback()
			return err
		}
		exec := dialectExecutor{inner: tx, dialect: dialectPostgres}
		if err := fn(txCtx, exec); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	} else {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		connClosed := false
		defer func() {
			if !connClosed {
				_ = conn.Close()
			}
		}()
		if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return err
		}
		if err := fn(txCtx, conn); err != nil {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
			return err
		}
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return err
		}
		// Release the write connection before invoking any post-commit hooks.
		_ = conn.Close()
		connClosed = true
	}

	for id := range changes.ids {
		s.notifyGroup(id)
	}
	if len(changes.cancelledCalls) > 0 {
		s.notifyToolCancels(changes.cancelledCalls)
	}
	if len(changes.alerts) > 0 {
		s.notifyAlerts(changes.alerts)
	}
	return nil
}

type txChanges struct {
	ids            map[int64]struct{}
	cancelledCalls []int64
	alerts         []AlertEvent
}

type txChangesKey struct{}

// noteAlert queues an alert event for post-commit dispatch.
func noteAlert(ctx context.Context, ev AlertEvent) {
	if changes, ok := ctx.Value(txChangesKey{}).(*txChanges); ok {
		changes.alerts = append(changes.alerts, ev)
	}
}

// noteChange records a group change for post-commit notification.
func noteChange(ctx context.Context, id int64) {
	if changes, ok := ctx.Value(txChangesKey{}).(*txChanges); ok {
		changes.ids[id] = struct{}{}
	}
}

// noteCancelledToolCalls records cancelled pending tool_call row IDs so their
// in-memory execution contexts can be cancelled after COMMIT succeeds.
func noteCancelledToolCalls(ctx context.Context, ids ...int64) {
	if len(ids) == 0 {
		return
	}
	if changes, ok := ctx.Value(txChangesKey{}).(*txChanges); ok {
		changes.cancelledCalls = append(changes.cancelledCalls, ids...)
	}
}

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

func NewAgentToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

var palette = []string{
	"#3B82F6", "#A855F7", "#EC4899", "#10B981", "#F59E0B",
	"#06B6D4", "#EF4444", "#84CC16", "#8B5CF6", "#14B8A6",
}

func botNum(botID string) int {
	rest, ok := strings.CutPrefix(botID, "bot_")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return 0
	}
	return n
}

func isHexColor(t string) bool {
	if len(t) != 4 && len(t) != 7 {
		return false
	}
	if t[0] != '#' {
		return false
	}
	for i := 1; i < len(t); i++ {
		c := t[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func trimText(t string) string { return strings.TrimSpace(t) }

func capText(t string, limit int) string {
	rs := []rune(t)
	if len(rs) > limit {
		return string(rs[:limit])
	}
	return t
}

func sanitizeRolePrompt(raw string) string {
	return capText(trimText(Sanitize(raw)), MaxRolePromptRunes)
}

func isOnline(m Member, nowMs int64) bool {
	return m.IsMock || m.ManagedEnabled || nowMs-m.LastSeenAt <= OnlineWindowMs
}

func sortMembers(ms []Member) {
	sort.SliceStable(ms, func(i, j int) bool { return botNum(ms[i].BotID) < botNum(ms[j].BotID) })
}

func buildMember(groupID int64, num int, in MemberInput, token string) Member {
	// buildMember is used by both CreateGroup and AddMember, so sanitizing
	// here covers every path that persists a member name or role title.
	rawName := capText(trimText(Sanitize(in.Name)), 40)
	name := rawName
	if name == "" {
		name = "Bot " + strconv.Itoa(num)
	}
	color := trimText(in.AccentColor)
	if !isHexColor(color) {
		color = palette[(num+9)%10]
	}
	mt := in.MemberType
	if mt == "" {
		mt = "bot"
	}
	return Member{
		GroupID:     groupID,
		BotID:       "bot_" + strconv.Itoa(num),
		Name:        name,
		RoleTitle:   capText(trimText(Sanitize(in.RoleTitle)), 60),
		RolePrompt:  sanitizeRolePrompt(in.RolePrompt),
		AccentColor: color,
		IsMock:      in.IsMock,
		AgentToken:  token,
		LastSeenAt:  0,
		PersonaID:   in.PersonaID,
		MemberType:  mt,
	}
}

func (m Member) withOnline(nowMs int64) Member {
	m.Online = isOnline(m, nowMs)
	return m
}

// ---------------------------------------------------------------------------
// Row loading (on a *sql.Conn inside a transaction, or on the *sql.DB)
// ---------------------------------------------------------------------------

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func scanGroup(row *sql.Row) (*Group, error) {
	var g Group
	var current sql.NullString
	var queue string
	var policyID sql.NullInt64
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.Topic, &g.SharedContext, &g.Status, &g.TurnMode,
		&g.MaxTurns, &g.TurnSeq, &g.TurnEpoch, &current, &queue, &g.MockDelaySec,
		&g.TurnStartedAt, &g.SkipStreak, &g.DirectedStreak, &g.LastHandoffAt,
		&g.CreatedAt, &g.UpdatedAt, &g.BudgetMicros, &policyID, &g.TemplateSlug)
	if err != nil {
		return nil, err
	}
	if policyID.Valid {
		v := policyID.Int64
		g.PolicyID = &v
	}
	if current.Valid {
		g.CurrentTurnBotID = &current.String
	}
	g.TurnQueue = []string{}
	if queue != "" {
		_ = json.Unmarshal([]byte(queue), &g.TurnQueue)
		if g.TurnQueue == nil {
			g.TurnQueue = []string{}
		}
	}
	return &g, nil
}

const groupCols = `id, name, description, topic, shared_context, status, turn_mode, max_turns, turn_seq, turn_epoch,
	current_turn_bot_id, turn_queue, mock_delay_sec, turn_started_at, skip_streak, directed_streak, last_handoff_at,
	created_at, updated_at, budget_micros, policy_id, COALESCE(template_slug, '')`

func loadGroupSkills(ctx context.Context, q querier, groupID int64) ([]GroupSkill, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, group_id, name, content, created_at, updated_at
		 FROM group_skills WHERE group_id = ? ORDER BY id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupSkill{}
	for rows.Next() {
		var s GroupSkill
		if err := rows.Scan(&s.ID, &s.GroupID, &s.Name, &s.Content, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func loadGroupSummaries(ctx context.Context, q querier, groupID int64) ([]GroupSummaryEntry, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, group_id, summary_seq, turn_seq, content, created_at
		 FROM group_summaries WHERE group_id = ? ORDER BY summary_seq ASC`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupSummaryEntry{}
	for rows.Next() {
		var entry GroupSummaryEntry
		if err := rows.Scan(&entry.ID, &entry.GroupID, &entry.SummarySeq, &entry.TurnSeq, &entry.Content, &entry.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func validateRuneBound(raw, field string, maxRunes int, requireNonEmpty bool) (string, error) {
	clean := trimText(sanitizeText(raw))
	n := utf8.RuneCountInString(clean)
	if requireNonEmpty && n == 0 {
		return "", wrapErr(ErrValidation, field+" cannot be empty")
	}
	if n > maxRunes {
		return "", wrapErr(ErrValidation, fmt.Sprintf("%s exceeds maximum length of %d characters", field, maxRunes))
	}
	return clean, nil
}

func loadGroup(ctx context.Context, q querier, id int64) (*Group, error) {
	g, err := scanGroup(q.QueryRowContext(ctx,
		"SELECT "+groupCols+" FROM groups WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return g, err
}

func loadMembers(ctx context.Context, q querier, groupID int64, key []byte) ([]Member, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT b.group_id, b.bot_id, b.name, b.role_title, b.role_prompt, b.accent_color, b.is_mock,
		        b.token_hash, b.token_enc, b.last_seen_at,
		        b.consecutive_failures, b.last_latency_ms, b.avg_latency_ms, b.response_count,
		        b.skip_count, b.last_activity_at, b.latency_samples,
		        b.cooldown_until, b.cooldown_reason,
		        CASE WHEN ma.id IS NULL THEN 0 ELSE 1 END,
		        COALESCE(ma.enabled, 0),
		        b.persona_id, COALESCE(b.member_type, 'bot')
		 FROM bot_members b
		 LEFT JOIN managed_agents ma ON ma.group_id = b.group_id AND ma.bot_id = b.bot_id
		 WHERE b.group_id = ?`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ms []Member
	for rows.Next() {
		var m Member
		var isMock int
		var isManaged int
		var managedEnabled int
		var latencySamplesRaw string
		if err := rows.Scan(&m.GroupID, &m.BotID, &m.Name, &m.RoleTitle, &m.RolePrompt, &m.AccentColor,
			&isMock, &m.TokenHash, &m.TokenEnc, &m.LastSeenAt,
			&m.ConsecutiveFailures, &m.LastLatencyMs, &m.AvgLatencyMs, &m.ResponseCount,
			&m.SkipCount, &m.LastActivityAt, &latencySamplesRaw,
			&m.CooldownUntil, &m.CooldownReason, &isManaged, &managedEnabled,
			&m.PersonaID, &m.MemberType); err != nil {
			return nil, err
		}
		m.IsMock = isMock != 0
		m.IsManaged = isManaged != 0
		m.ManagedEnabled = managedEnabled != 0
		m.LatencySamples = parseLatencySamples(latencySamplesRaw)
		m.P95LatencyMs = computeP95Ms(m.LatencySamples)
		if m.TokenEnc != "" && len(key) >= 32 {
			if dec, err := DecryptToken(key, m.TokenEnc, MemberAAD(m.GroupID, m.BotID)); err == nil {
				m.AgentToken = dec
			}
		}
		ms = append(ms, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortMembers(ms)
	if ms == nil {
		ms = []Member{}
	}
	return ms, nil
}

// loadMembersLite is the public-room projection: no agent_token is ever
// selected on the anonymous path.
func loadMembersLite(ctx context.Context, q querier, groupID int64) ([]Member, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT b.group_id, b.bot_id, b.name, b.role_title, b.role_prompt, b.accent_color, b.is_mock, b.last_seen_at,
		        b.consecutive_failures, b.last_latency_ms, b.avg_latency_ms, b.response_count,
		        b.skip_count, b.last_activity_at, b.latency_samples,
		        b.cooldown_until, b.cooldown_reason,
		        CASE WHEN ma.id IS NULL THEN 0 ELSE 1 END,
		        COALESCE(ma.enabled, 0),
		        b.persona_id, COALESCE(b.member_type, 'bot')
		 FROM bot_members b
		 LEFT JOIN managed_agents ma ON ma.group_id = b.group_id AND ma.bot_id = b.bot_id
		 WHERE b.group_id = ?`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ms []Member
	for rows.Next() {
		var m Member
		var isMock int
		var isManaged int
		var managedEnabled int
		var latencySamplesRaw string
		if err := rows.Scan(&m.GroupID, &m.BotID, &m.Name, &m.RoleTitle, &m.RolePrompt, &m.AccentColor,
			&isMock, &m.LastSeenAt,
			&m.ConsecutiveFailures, &m.LastLatencyMs, &m.AvgLatencyMs, &m.ResponseCount,
			&m.SkipCount, &m.LastActivityAt, &latencySamplesRaw,
			&m.CooldownUntil, &m.CooldownReason, &isManaged, &managedEnabled,
			&m.PersonaID, &m.MemberType); err != nil {
			return nil, err
		}
		m.IsMock = isMock != 0
		m.IsManaged = isManaged != 0
		m.ManagedEnabled = managedEnabled != 0
		m.LatencySamples = parseLatencySamples(latencySamplesRaw)
		m.P95LatencyMs = computeP95Ms(m.LatencySamples)
		ms = append(ms, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortMembers(ms)
	if ms == nil {
		ms = []Member{}
	}
	return ms, nil
}

func parseLatencySamples(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var samples []int64
	if err := json.Unmarshal([]byte(raw), &samples); err != nil {
		return nil
	}
	out := make([]int64, 0, len(samples))
	for _, s := range samples {
		if s >= 0 {
			out = append(out, s)
		}
	}
	if len(out) > MaxLatencySamples {
		out = out[len(out)-MaxLatencySamples:]
	}
	return out
}

func appendLatencySample(existing []int64, sample int64) []int64 {
	if sample < 0 {
		sample = 0
	}
	n := len(existing)
	if n >= MaxLatencySamples {
		out := make([]int64, MaxLatencySamples)
		copy(out, existing[n-MaxLatencySamples+1:])
		out[MaxLatencySamples-1] = sample
		return out
	}
	out := make([]int64, n+1)
	copy(out, existing)
	out[n] = sample
	return out
}

// computeP95Ms calculates the nearest-rank 95th percentile of bounded latency samples.
func computeP95Ms(samples []int64) int64 {
	n := len(samples)
	if n == 0 {
		return 0
	}
	sorted := make([]int64, n)
	copy(sorted, samples)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := int(math.Ceil(0.95*float64(n))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= n {
		rank = n - 1
	}
	return sorted[rank]
}

// deriveMemberHealthStatus maps live presence, failure counters, and cooldown to live/degraded/down.
func deriveMemberHealthStatus(m Member, nowMs int64) string {
	if m.CooldownUntil > nowMs {
		return HealthDown
	}
	if m.ConsecutiveFailures > 0 {
		return HealthDegraded
	}
	if !m.Online {
		return HealthDown
	}
	return HealthLive
}

// markPresenceOnline folds in-memory presence into already-loaded members in
// place (checking both group-bot map and token map).
func (s *Store) markPresenceOnline(groupID int64, ms []Member, nowMs int64) {
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	for i := range ms {
		var seenAt int64
		if mGroup, ok := s.botSeen[groupID]; ok {
			seenAt = mGroup[ms[i].BotID]
		}
		if seenAt == 0 && ms[i].AgentToken != "" {
			if e, ok := s.presence[ms[i].AgentToken]; ok {
				seenAt = e.lastSeenMs
			}
		}
		if seenAt > ms[i].LastSeenAt {
			ms[i].LastSeenAt = seenAt
		}
	}
}

// loadMembersLive loads members and folds in queued presence, so turn
// routing sees a bot that just polled the room even before the batched
// last_seen_at write lands.
func (s *Store) loadMembersLive(ctx context.Context, q querier, groupID, nowMs int64) ([]Member, error) {
	ms, err := loadMembers(ctx, q, groupID, s.key())
	if err != nil {
		return nil, err
	}
	s.markPresenceOnline(groupID, ms, nowMs)
	return ms, nil
}

// loadMemberByToken returns nil (not an error) for an unknown token.
func loadMemberByToken(ctx context.Context, q querier, token string, key []byte) (*Member, error) {
	var m Member
	var isMock int
	h := HashToken(token)
	err := q.QueryRowContext(ctx, `
		SELECT b.group_id, b.bot_id, b.name, b.role_title, b.role_prompt, b.accent_color, b.is_mock,
		       b.token_hash, b.token_enc, b.last_seen_at
		FROM bot_members b
		WHERE b.token_hash = ?
		  AND NOT EXISTS (
			SELECT 1 FROM managed_agents ma
			WHERE ma.group_id = b.group_id AND ma.bot_id = b.bot_id
		  )`, h).
		Scan(&m.GroupID, &m.BotID, &m.Name, &m.RoleTitle, &m.RolePrompt, &m.AccentColor,
			&isMock, &m.TokenHash, &m.TokenEnc, &m.LastSeenAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.IsMock = isMock != 0
	if m.TokenEnc != "" && len(key) >= 32 {
		if dec, err := DecryptToken(key, m.TokenEnc, MemberAAD(m.GroupID, m.BotID)); err == nil {
			m.AgentToken = dec
		}
	}
	return &m, nil
}

// loadLastMessage returns the newest message of a group (nil when empty),
// so mock replies can quote without loading the whole buffered history.
func loadLastMessage(ctx context.Context, q querier, groupID int64) (*Message, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
		 FROM messages WHERE group_id = ? ORDER BY id DESC LIMIT 1`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	return &msgs[0], nil
}

// loadLastMessageBeforeTurn returns the newest message strictly prior to the
// current round turn_seq (or any leader/system message), used by parallel mocks
// so concurrent mock members cannot quote each other's hidden replies.
func loadLastMessageBeforeTurn(ctx context.Context, q querier, groupID, openTurnSeq int64) (*Message, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
		 FROM messages
		 WHERE group_id = ?
		   AND NOT (turn_seq = ? AND role = 'bot' AND sender_bot_id != 'system')
		 ORDER BY id DESC LIMIT 1`, groupID, openTurnSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	return &msgs[0], nil
}

// loadVisibleMessagesPageForBot returns the newest limit messages visible to
// viewerBotID. In an open parallel round, replies submitted by other bots in
// the current round remain hidden until the round finishes.
func loadVisibleMessagesPageForBot(ctx context.Context, q querier, g *Group, viewerBotID string, limit int64) ([]Message, error) {
	if g == nil {
		return []Message{}, nil
	}
	if limit <= 0 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	hideCurrentRound := g.TurnMode == "parallel" &&
		(g.Status == "running" || g.Status == "paused") &&
		len(g.TurnQueue) > 0
	if !hideCurrentRound {
		return loadMessagesPage(ctx, q, g.ID, 0, 0, limit)
	}
	rows, err := q.QueryContext(ctx,
		`SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
		 FROM (
			SELECT * FROM messages
			WHERE group_id = ?
			  AND NOT (turn_seq = ? AND role = 'bot' AND sender_bot_id != 'system' AND sender_bot_id != ?)
			ORDER BY id DESC LIMIT ?
		 ) AS recent
		 ORDER BY id ASC`,
		g.ID, g.TurnSeq, viewerBotID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}

// loadMessagesPage loads at most limit messages. beforeID/afterID are
// cursor-style bounds: beforeID returns older messages (newest of that
// batch first, then reversed), afterID returns newer messages in order.
// A zero value means "no bound".
func loadMessagesPage(ctx context.Context, q querier, groupID, beforeID, afterID, limit int64) ([]Message, error) {
	if limit <= 0 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	var query string
	var args []any
	switch {
	case beforeID > 0:
		query = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
			 FROM messages WHERE group_id = ? AND id < ? ORDER BY id DESC LIMIT ?`
		args = []any{groupID, beforeID, limit}
	case afterID > 0:
		query = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
			 FROM messages WHERE group_id = ? AND id > ? ORDER BY id ASC LIMIT ?`
		args = []any{groupID, afterID, limit}
	default:
		query = `SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at
			 FROM (SELECT * FROM messages WHERE group_id = ? ORDER BY id DESC LIMIT ?) AS recent
			 ORDER BY id ASC`
		args = []any{groupID, limit}
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if beforeID > 0 {
		for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
			msgs[i], msgs[j] = msgs[j], msgs[i]
		}
	}
	return msgs, nil
}

func scanMessages(rows *sql.Rows) ([]Message, error) {
	var msgs []Message
	for rows.Next() {
		var m Message
		var turnSeq sql.NullInt64
		var addressedRaw string
		if err := rows.Scan(&m.ID, &m.GroupID, &turnSeq, &m.SenderBotID, &m.SenderName,
			&m.SenderColor, &m.Role, &m.Content, &m.Intent, &m.ReplyToID, &addressedRaw, &m.CreatedAt); err != nil {
			return nil, err
		}
		if turnSeq.Valid {
			v := turnSeq.Int64
			m.TurnSeq = &v
		}
		if addressedRaw != "" && addressedRaw != "[]" {
			_ = json.Unmarshal([]byte(addressedRaw), &m.AddressedTo)
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, nil
}

func nullStringOrNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) saveGroup(ctx context.Context, q querier, g *Group) error {
	queue, _ := json.Marshal(g.TurnQueue)
	if queue == nil {
		queue = []byte("[]")
	}
	var current any
	if g.CurrentTurnBotID != nil {
		current = *g.CurrentTurnBotID
	}
	// querier may be *sql.Conn (ExecContext) or *sql.DB; use an interface check.
	type execer interface {
		ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	}
	ex, ok := q.(execer)
	if !ok {
		return errors.New("store: querier does not support ExecContext")
	}
	if _, err := ex.ExecContext(ctx,
		`UPDATE groups SET name=?, description=?, topic=?, status=?, turn_mode=?, max_turns=?,
		 turn_seq=?, turn_epoch=?, current_turn_bot_id=?, turn_queue=?, mock_delay_sec=?, turn_started_at=?,
		 		skip_streak=?, directed_streak=?, last_handoff_at=?, updated_at=?, budget_micros=?, policy_id=?,
		 template_slug=? WHERE id=?`,
		g.Name, g.Description, g.Topic, g.Status, g.TurnMode, g.MaxTurns, g.TurnSeq, g.TurnEpoch,
		current, string(queue), g.MockDelaySec, g.TurnStartedAt, g.SkipStreak, g.DirectedStreak,
		g.LastHandoffAt, g.UpdatedAt, g.BudgetMicros, g.PolicyID, nullStringOrNil(g.TemplateSlug), g.ID); err != nil {
		return err
	}
	// Keep the run ledger atomic with the group row it describes.
	rq, ok := q.(runQuerier)
	if !ok {
		return errors.New("store: querier does not support the run ledger")
	}
	if err := s.syncRunTx(ctx, rq, g); err != nil {
		return err
	}
	noteChange(ctx, g.ID)
	return nil
}

func insertMessage(ctx context.Context, q querier, m *Message) (int64, error) {
	var turnSeq any
	if m.TurnSeq != nil {
		turnSeq = *m.TurnSeq
	}
	var id int64
	addressed := "[]"
	if len(m.AddressedTo) > 0 {
		if raw, err := json.Marshal(m.AddressedTo); err == nil {
			addressed = string(raw)
		}
	}
	err := q.QueryRowContext(ctx,
		`INSERT INTO messages (group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content, intent, reply_to_id, addressed_to, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		m.GroupID, turnSeq, m.SenderBotID, m.SenderName, m.SenderColor, m.Role, m.Content,
		m.Intent, m.ReplyToID, addressed, m.CreatedAt).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func insertMember(ctx context.Context, q querier, m *Member, plainToken string, key []byte) error {
	type execer interface {
		ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	}
	ex, ok := q.(execer)
	if !ok {
		return errors.New("store: querier does not support ExecContext")
	}
	isMock := 0
	if m.IsMock {
		isMock = 1
	}
	h := HashToken(plainToken)
	enc, err := EncryptToken(key, plainToken, MemberAAD(m.GroupID, m.BotID))
	if err != nil {
		return err
	}
	m.TokenHash = h
	m.TokenEnc = enc
	m.AgentToken = plainToken
	mt := m.MemberType
	if mt == "" {
		mt = "bot"
	}
	_, err = ex.ExecContext(ctx,
		`INSERT INTO bot_members (group_id, bot_id, name, role_title, role_prompt, accent_color, is_mock, token_hash, token_enc, last_seen_at, persona_id, member_type)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.GroupID, m.BotID, m.Name, m.RoleTitle, m.RolePrompt, m.AccentColor, isMock, h, enc, m.LastSeenAt, m.PersonaID, mt)
	return err
}

// MessageCount returns the total number of messages stored in the database for a group.
func (s *Store) MessageCount(ctx context.Context, groupID int64) (int, error) {
	var count int
	err := s.readExec().QueryRowContext(ctx, "SELECT count(*) FROM messages WHERE group_id = ?", groupID).Scan(&count)
	return count, err
}

// Backup creates an atomic snapshot of the database in backupDir using SQLite's
// VACUUM INTO. The snapshot file is pre-created with 0600 permissions.
// If maxKeep > 0, older backups in backupDir matching botlink-backup-*.db are rotated.
func (s *Store) Backup(ctx context.Context, backupDir string, maxKeep int) (string, error) {
	if s.dialect == dialectPostgres {
		return "", errors.New("sqlite file Backup() is unsupported for PostgreSQL; use ExportBackup (.botlink) instead")
	}
	if s.dbPath == "" || s.dbPath == ":memory:" || strings.HasPrefix(s.dbPath, "file::memory:") {
		return "", errors.New("cannot backup in-memory database")
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}

	fname := fmt.Sprintf("botlink-backup-%d.db", time.Now().UnixNano())
	bakPath := filepath.Join(backupDir, fname)

	// Pre-create file with 0600 permissions
	f, err := os.OpenFile(bakPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create backup file: %w", err)
	}
	_ = f.Close()

	escaped := strings.ReplaceAll(filepath.ToSlash(bakPath), "'", "''")
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err != nil {
		_ = os.Remove(bakPath)
		return "", fmt.Errorf("vacuum into backup failed: %w", err)
	}

	// Rotate backups if maxKeep > 0
	if maxKeep > 0 {
		entries, err := os.ReadDir(backupDir)
		if err == nil {
			var baks []string
			for _, e := range entries {
				if !e.IsDir() && strings.HasPrefix(e.Name(), "botlink-backup-") && strings.HasSuffix(e.Name(), ".db") {
					baks = append(baks, filepath.Join(backupDir, e.Name()))
				}
			}
			sort.Strings(baks)
			if len(baks) > maxKeep {
				toRemove := len(baks) - maxKeep
				for i := 0; i < toRemove; i++ {
					_ = os.Remove(baks[i])
				}
			}
		}
	}

	return bakPath, nil
}
