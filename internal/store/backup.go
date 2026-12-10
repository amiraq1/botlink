package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	backupMagic        = "BOTLINK1"
	backupFormatVer    = 1
	MinBackupPassRunes = 12
	MaxBackupPassRunes = 512

	argonTime      uint32 = 3
	argonMemoryKiB uint32 = 64 * 1024 // 64 MiB
	argonThreads   uint8  = 4
	argonKeyLen    uint32 = 32
	backupSaltLen         = 16
	backupNonceLen        = 12

	minArgonMemoryKiB uint32 = 8 * 1024
	maxArgonMemoryKiB uint32 = 256 * 1024
	maxArgonTime      uint32 = 20
	maxArgonThreads   uint8  = 16
)

var (
	ErrBackupPassphraseTooShort = wrapErr(ErrValidation, fmt.Sprintf("backup passphrase must be at least %d characters", MinBackupPassRunes))
	ErrBackupInvalidOrTampered  = wrapErr(ErrValidation, "invalid passphrase or corrupted backup file")
)

// BackupRestoreSummary reports counts committed atomically by RestoreBackup.
type BackupRestoreSummary struct {
	GroupsRestored   int `json:"groupsRestored"`
	MembersRestored  int `json:"membersRestored"`
	MessagesRestored int `json:"messagesRestored"`
}

type backupEnvelopeHeader struct {
	FormatVersion int    `json:"v"`
	Cipher        string `json:"cipher"`
	KDF           string `json:"kdf"`
	Time          uint32 `json:"time"`
	MemoryKiB     uint32 `json:"memory"`
	Threads       uint8  `json:"threads"`
	Salt          string `json:"salt"`
	Nonce         string `json:"nonce"`
}

type backupSnapshot struct {
	Version        int                   `json:"version"`
	ExportedAt     int64                 `json:"exportedAt"`
	SchemaVersion  int                   `json:"schemaVersion"`
	Groups         []backupGroupRow      `json:"groups"`
	Members        []backupMemberRow     `json:"members"`
	Messages       []backupMessageRow    `json:"messages"`
	Skills         []backupSkillRow      `json:"skills"`
	Summaries      []backupSummaryRow    `json:"summaries"`
	UsageRecords   []backupUsageRow      `json:"usageRecords"`
	Runs           []backupRunRow        `json:"runs"`
	Turns          []backupTurnRow       `json:"turns"`
	Personas       []backupPersonaRow    `json:"personas"`
	Tools          []backupToolRow       `json:"tools"`
	MemberTools    []backupMemberToolRow `json:"memberTools"`
	LLMConnections []backupConnectionRow `json:"llmConnections"`
	ModelPrices    []backupModelPriceRow `json:"modelPrices"`
	ManagedAgents  []backupManagedRow    `json:"managedAgents"`
}

type backupGroupRow struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	Topic            string  `json:"topic"`
	SharedContext    string  `json:"sharedContext"`
	Status           string  `json:"status"`
	TurnMode         string  `json:"turnMode"`
	MaxTurns         int64   `json:"maxTurns"`
	TurnSeq          int64   `json:"turnSeq"`
	TurnEpoch        int64   `json:"turnEpoch"`
	CurrentTurnBotID *string `json:"currentTurnBotId,omitempty"`
	TurnQueueJSON    string  `json:"turnQueueJson"`
	MockDelaySec     int64   `json:"mockDelaySec"`
	TurnStartedAt    int64   `json:"turnStartedAt"`
	SkipStreak       int64   `json:"skipStreak"`
	DirectedStreak   int64   `json:"directedStreak,omitempty"`
	LastHandoffAt    int64   `json:"lastHandoffAt,omitempty"`
	BudgetMicros     int64   `json:"budgetMicros,omitempty"`
	// TemplateSlug is additive: archives written before v20 simply omit it and
	// restore as a template-less group.
	TemplateSlug string `json:"templateSlug,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type backupMemberRow struct {
	GroupID             int64  `json:"groupId"`
	BotID               string `json:"botId"`
	Name                string `json:"name"`
	RoleTitle           string `json:"roleTitle"`
	RolePrompt          string `json:"rolePrompt"`
	AccentColor         string `json:"accentColor"`
	IsMock              int    `json:"isMock"`
	TokenHash           string `json:"tokenHash"`
	AgentToken          string `json:"agentToken,omitempty"`
	LastSeenAt          int64  `json:"lastSeenAt"`
	ConsecutiveFailures int64  `json:"consecutiveFailures"`
	LastLatencyMs       int64  `json:"lastLatencyMs"`
	AvgLatencyMs        int64  `json:"avgLatencyMs"`
	ResponseCount       int64  `json:"responseCount"`
	SkipCount           int64  `json:"skipCount"`
	LastActivityAt      int64  `json:"lastActivityAt"`
	LatencySamples      string `json:"latencySamples"`
	CooldownUntil       int64  `json:"cooldownUntil"`
	CooldownReason      string `json:"cooldownReason"`
	PersonaID           *int64 `json:"personaId,omitempty"`
	MemberType          string `json:"memberType,omitempty"`
}

type backupMessageRow struct {
	ID          int64  `json:"id"`
	GroupID     int64  `json:"groupId"`
	TurnSeq     *int64 `json:"turnSeq,omitempty"`
	SenderBotID string `json:"senderBotId"`
	SenderName  string `json:"senderName"`
	SenderColor string `json:"senderColor"`
	Role        string `json:"role"`
	Content     string `json:"content"`
	Intent      string `json:"intent,omitempty"`
	ReplyToID   int64  `json:"replyToId,omitempty"`
	AddressedTo string `json:"addressedTo,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
}

type backupSkillRow struct {
	ID        int64  `json:"id"`
	GroupID   int64  `json:"groupId"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type backupSummaryRow struct {
	ID         int64  `json:"id"`
	GroupID    int64  `json:"groupId"`
	SummarySeq int64  `json:"summarySeq"`
	TurnSeq    int64  `json:"turnSeq"`
	Content    string `json:"content"`
	CreatedAt  int64  `json:"createdAt"`
}

type backupRunRow struct {
	ID           int64  `json:"id"`
	GroupID      int64  `json:"groupId"`
	Status       string `json:"status"`
	EndReason    string `json:"endReason,omitempty"`
	EndNote      string `json:"endNote,omitempty"`
	TokensTotal  int64  `json:"tokensTotal"`
	CostMicros   int64  `json:"costMicros"`
	BudgetMicros int64  `json:"budgetMicros"`
	PolicyID     *int64 `json:"policyId,omitempty"`
	VerdictJSON  string `json:"verdictJson,omitempty"`
	StartedAt    int64  `json:"startedAt"`
	EndedAt      int64  `json:"endedAt"`
}

type backupPersonaRow struct {
	ID           int64  `json:"id"`
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	Stance       string `json:"stance"`
	Style        string `json:"style"`
	Constraints  string `json:"constraints"`
	ExamplesJSON string `json:"examplesJson"`
	IsBuiltin    int    `json:"isBuiltin"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type backupTurnRow struct {
	ID              int64   `json:"id"`
	RunID           int64   `json:"runId"`
	GroupID         int64   `json:"groupId"`
	MemberID        string  `json:"memberId"`
	Seq             int64   `json:"seq"`
	Model           string  `json:"model,omitempty"`
	PromptSnapshot  string  `json:"promptSnapshot,omitempty"`
	Output          string  `json:"output,omitempty"`
	TokensIn        int64   `json:"tokensIn"`
	TokensOut       int64   `json:"tokensOut"`
	LatencyMs       int64   `json:"latencyMs"`
	CostMicros      int64   `json:"costMicros"`
	Timeout         int     `json:"timeout"`
	Retries         int64   `json:"retries"`
	RepetitionScore float64 `json:"repetitionScore"`
	CreatedAt       int64   `json:"createdAt"`
}

type backupUsageRow struct {
	GroupID          int64  `json:"groupId"`
	BotID            string `json:"botId"`
	TurnSeq          int64  `json:"turnSeq"`
	PromptTokens     *int64 `json:"promptTokens,omitempty"`
	CompletionTokens *int64 `json:"completionTokens,omitempty"`
	TotalTokens      *int64 `json:"totalTokens,omitempty"`
	CostMicros       *int64 `json:"costMicros,omitempty"`
	EstCostMicros    *int64 `json:"estCostMicros,omitempty"`
	Currency         string `json:"currency"`
	CostBasis        string `json:"costBasis"`
	CostConfirmed    int    `json:"costConfirmed"`
	CreatedAt        int64  `json:"createdAt"`
}

type backupToolRow struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	InputSchema    string `json:"inputSchema"`
	TimeoutMs      int64  `json:"timeoutMs"`
	Enabled        int    `json:"enabled"`
	Kind           string `json:"kind"`
	WebhookURL     string `json:"webhookUrl"`
	WebhookHeaders string `json:"webhookHeaders,omitempty"`
	WebhookSecret  string `json:"webhookSecret,omitempty"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

type backupMemberToolRow struct {
	GroupID         int64  `json:"groupId"`
	BotID           string `json:"botId"`
	ToolID          int64  `json:"toolId"`
	Enabled         int    `json:"enabled"`
	MaxCallsPerTurn int64  `json:"maxCallsPerTurn"`
}

type backupConnectionRow struct {
	ID              int64  `json:"id"`
	Provider        string `json:"provider"`
	Label           string `json:"label"`
	APIKey          string `json:"apiKey,omitempty"`
	KeyLast4        string `json:"keyLast4"`
	ModelHint       string `json:"modelHint"`
	LastCheckedAt   int64  `json:"lastCheckedAt"`
	LastCheckStatus string `json:"lastCheckStatus"`
	LastCheckError  string `json:"lastCheckError"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

type backupModelPriceRow struct {
	ConnectionID      int64  `json:"connectionId"`
	Model             string `json:"model"`
	InputMicrosPer1M  int64  `json:"inputMicrosPer1M"`
	OutputMicrosPer1M int64  `json:"outputMicrosPer1M"`
	Currency          string `json:"currency"`
	UpdatedAt         int64  `json:"updatedAt"`
}

type backupManagedRow struct {
	ID                 int64  `json:"id"`
	GroupID            int64  `json:"groupId"`
	BotID              string `json:"botId"`
	ConnectionID       int64  `json:"connectionId"`
	Model              string `json:"model"`
	Persona            string `json:"persona"`
	MaxOutputTokens    int64  `json:"maxOutputTokens"`
	ContextMaxMessages int64  `json:"contextMaxMessages"`
	ContextMaxChars    int64  `json:"contextMaxChars"`
	DailyRunLimit      int64  `json:"dailyRunLimit"`
	DailyBudgetMicros  *int64 `json:"dailyBudgetMicros,omitempty"`
	Enabled            int    `json:"enabled"`
	CreatedAt          int64  `json:"createdAt"`
	UpdatedAt          int64  `json:"updatedAt"`
}

func validateBackupPassphrase(passphrase string) error {
	trimmed := strings.TrimSpace(passphrase)
	n := utf8.RuneCountInString(passphrase)
	if trimmed == "" || n < MinBackupPassRunes {
		return ErrBackupPassphraseTooShort
	}
	if n > MaxBackupPassRunes {
		return wrapErr(ErrValidation, fmt.Sprintf("backup passphrase must not exceed %d characters", MaxBackupPassRunes))
	}
	return nil
}

func SealBackupEnvelope(plaintext []byte, passphrase string) ([]byte, error) {
	if err := validateBackupPassphrase(passphrase); err != nil {
		return nil, err
	}
	salt := make([]byte, backupSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("backup rand salt: %w", err)
	}
	nonce := make([]byte, backupNonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("backup rand nonce: %w", err)
	}

	hdr := backupEnvelopeHeader{
		FormatVersion: backupFormatVer,
		Cipher:        "aes-256-gcm",
		KDF:           "argon2id",
		Time:          argonTime,
		MemoryKiB:     argonMemoryKiB,
		Threads:       argonThreads,
		Salt:          base64.StdEncoding.EncodeToString(salt),
		Nonce:         base64.StdEncoding.EncodeToString(nonce),
	}
	hdrJSON, err := json.Marshal(hdr)
	if err != nil {
		return nil, err
	}
	if len(hdrJSON) > 4096 {
		return nil, errors.New("backup header exceeds maximum size")
	}

	// Authenticate both magic+length prefix and KDF/cipher parameters via AAD.
	prefix := make([]byte, len(backupMagic)+2+len(hdrJSON))
	copy(prefix, backupMagic)
	binary.BigEndian.PutUint16(prefix[len(backupMagic):len(backupMagic)+2], uint16(len(hdrJSON)))
	copy(prefix[len(backupMagic)+2:], hdrJSON)

	key := argon2.IDKey([]byte(passphrase), salt, hdr.Time, hdr.MemoryKiB, hdr.Threads, argonKeyLen)
	defer clearBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, prefix)

	out := make([]byte, len(prefix)+len(ciphertext))
	copy(out, prefix)
	copy(out[len(prefix):], ciphertext)
	return out, nil
}

func OpenBackupEnvelope(envelope []byte, passphrase string) ([]byte, error) {
	if err := validateBackupPassphrase(passphrase); err != nil {
		return nil, err
	}
	minPrefix := len(backupMagic) + 2
	if len(envelope) < minPrefix {
		return nil, ErrBackupInvalidOrTampered
	}
	if !bytes.Equal(envelope[:len(backupMagic)], []byte(backupMagic)) {
		return nil, ErrBackupInvalidOrTampered
	}
	hdrLen := int(binary.BigEndian.Uint16(envelope[len(backupMagic) : len(backupMagic)+2]))
	if hdrLen < 2 || hdrLen > 4096 || minPrefix+hdrLen >= len(envelope) {
		return nil, ErrBackupInvalidOrTampered
	}
	aad := envelope[:minPrefix+hdrLen]
	hdrBytes := envelope[minPrefix : minPrefix+hdrLen]
	ciphertext := envelope[minPrefix+hdrLen:]

	var hdr backupEnvelopeHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, ErrBackupInvalidOrTampered
	}
	if hdr.FormatVersion != backupFormatVer || hdr.Cipher != "aes-256-gcm" || hdr.KDF != "argon2id" {
		return nil, ErrBackupInvalidOrTampered
	}
	if hdr.Time < 1 || hdr.Time > maxArgonTime ||
		hdr.MemoryKiB < minArgonMemoryKiB || hdr.MemoryKiB > maxArgonMemoryKiB ||
		hdr.Threads < 1 || hdr.Threads > maxArgonThreads {
		return nil, ErrBackupInvalidOrTampered
	}
	salt, err := base64.StdEncoding.DecodeString(hdr.Salt)
	if err != nil || len(salt) != backupSaltLen {
		return nil, ErrBackupInvalidOrTampered
	}
	nonce, err := base64.StdEncoding.DecodeString(hdr.Nonce)
	if err != nil || len(nonce) != backupNonceLen {
		return nil, ErrBackupInvalidOrTampered
	}

	key := argon2.IDKey([]byte(passphrase), salt, hdr.Time, hdr.MemoryKiB, hdr.Threads, argonKeyLen)
	defer clearBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrBackupInvalidOrTampered
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrBackupInvalidOrTampered
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrBackupInvalidOrTampered
	}
	return plaintext, nil
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// ExportBackup builds a full in-memory snapshot (decrypting stored secrets with
// this instance's TOKEN_ENCRYPTION_KEY in RAM only) and seals it as a .botlink
// file encrypted with Argon2id + AES-256-GCM under the admin passphrase.
func (s *Store) ExportBackup(ctx context.Context, passphrase string, nowMs int64) ([]byte, error) {
	if err := validateBackupPassphrase(passphrase); err != nil {
		return nil, err
	}
	key := s.key()
	if len(key) < 32 {
		return nil, ErrKeyTooShort
	}

	// Read every table inside one transaction so concurrent writes cannot leave
	// the archive with rows that reference data the snapshot does not contain.
	// SQLite (WAL): a read transaction keeps the snapshot taken at its first read.
	// PostgreSQL: REPEATABLE READ gives one snapshot for the whole transaction.
	tx, err := s.beginSnapshotTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin backup snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := dialectExecutor{inner: tx, dialect: s.dialect}

	snap := backupSnapshot{
		Version:       backupFormatVer,
		ExportedAt:    nowMs,
		SchemaVersion: CurrentSchemaVersion,
	}

	// 1. Groups
	gRows, err := q.QueryContext(ctx, `
		SELECT id, name, description, topic, shared_context, status, turn_mode,
		       max_turns, turn_seq, turn_epoch, current_turn_bot_id, turn_queue,
		       mock_delay_sec, turn_started_at, skip_streak,
		       COALESCE(directed_streak, 0), COALESCE(last_handoff_at, 0),
		       created_at, updated_at, COALESCE(budget_micros, 0), COALESCE(template_slug, '')
		FROM groups ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for gRows.Next() {
		var r backupGroupRow
		var cur sql.NullString
		if err := gRows.Scan(&r.ID, &r.Name, &r.Description, &r.Topic, &r.SharedContext,
			&r.Status, &r.TurnMode, &r.MaxTurns, &r.TurnSeq, &r.TurnEpoch,
			&cur, &r.TurnQueueJSON, &r.MockDelaySec, &r.TurnStartedAt, &r.SkipStreak,
			&r.DirectedStreak, &r.LastHandoffAt, &r.CreatedAt, &r.UpdatedAt, &r.BudgetMicros,
			&r.TemplateSlug); err != nil {
			gRows.Close()
			return nil, err
		}
		if cur.Valid {
			v := cur.String
			r.CurrentTurnBotID = &v
		}
		snap.Groups = append(snap.Groups, r)
	}
	if err := gRows.Close(); err != nil {
		return nil, err
	}
	if err := gRows.Err(); err != nil {
		return nil, err
	}

	// 2. Members + in-memory token decryption
	mRows, err := q.QueryContext(ctx, `
		SELECT group_id, bot_id, name, role_title, role_prompt, accent_color, is_mock,
		       token_hash, token_enc, last_seen_at, consecutive_failures,
		       last_latency_ms, avg_latency_ms, response_count, skip_count,
		       last_activity_at, latency_samples, cooldown_until, cooldown_reason,
		       persona_id, COALESCE(member_type, 'bot')
		FROM bot_members ORDER BY group_id ASC, bot_id ASC`)
	if err != nil {
		return nil, err
	}
	for mRows.Next() {
		var r backupMemberRow
		var tokenEnc string
		var pid sql.NullInt64
		var mt string
		if err := mRows.Scan(&r.GroupID, &r.BotID, &r.Name, &r.RoleTitle, &r.RolePrompt,
			&r.AccentColor, &r.IsMock, &r.TokenHash, &tokenEnc, &r.LastSeenAt,
			&r.ConsecutiveFailures, &r.LastLatencyMs, &r.AvgLatencyMs, &r.ResponseCount,
			&r.SkipCount, &r.LastActivityAt, &r.LatencySamples,
			&r.CooldownUntil, &r.CooldownReason, &pid, &mt); err != nil {
			mRows.Close()
			return nil, err
		}
		if tokenEnc != "" {
			plain, decErr := DecryptToken(key, tokenEnc, MemberAAD(r.GroupID, r.BotID))
			if decErr != nil {
				mRows.Close()
				return nil, fmt.Errorf("decrypt member %d/%s token: %w", r.GroupID, r.BotID, decErr)
			}
			r.AgentToken = plain
		}
		if pid.Valid {
			v := pid.Int64
			r.PersonaID = &v
		}
		if mt == "" {
			mt = "bot"
		}
		r.MemberType = mt
		snap.Members = append(snap.Members, r)
	}
	if err := mRows.Close(); err != nil {
		return nil, err
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	// 3. Messages
	msgRows, err := q.QueryContext(ctx, `
		SELECT id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content,
		       COALESCE(intent, ''), COALESCE(reply_to_id, 0), COALESCE(addressed_to, ''), created_at
		FROM messages ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for msgRows.Next() {
		var r backupMessageRow
		var ts sql.NullInt64
		if err := msgRows.Scan(&r.ID, &r.GroupID, &ts, &r.SenderBotID, &r.SenderName,
			&r.SenderColor, &r.Role, &r.Content, &r.Intent, &r.ReplyToID, &r.AddressedTo,
			&r.CreatedAt); err != nil {
			msgRows.Close()
			return nil, err
		}
		if ts.Valid {
			v := ts.Int64
			r.TurnSeq = &v
		}
		snap.Messages = append(snap.Messages, r)
	}
	if err := msgRows.Close(); err != nil {
		return nil, err
	}
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	// 4. Skills
	skRows, err := q.QueryContext(ctx, `
		SELECT id, group_id, name, content, created_at, updated_at
		FROM group_skills ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for skRows.Next() {
		var r backupSkillRow
		if err := skRows.Scan(&r.ID, &r.GroupID, &r.Name, &r.Content, &r.CreatedAt, &r.UpdatedAt); err != nil {
			skRows.Close()
			return nil, err
		}
		snap.Skills = append(snap.Skills, r)
	}
	if err := skRows.Close(); err != nil {
		return nil, err
	}
	if err := skRows.Err(); err != nil {
		return nil, err
	}

	// 5. Summaries
	sumRows, err := q.QueryContext(ctx, `
		SELECT id, group_id, summary_seq, turn_seq, content, created_at
		FROM group_summaries ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for sumRows.Next() {
		var r backupSummaryRow
		if err := sumRows.Scan(&r.ID, &r.GroupID, &r.SummarySeq, &r.TurnSeq, &r.Content, &r.CreatedAt); err != nil {
			sumRows.Close()
			return nil, err
		}
		snap.Summaries = append(snap.Summaries, r)
	}
	if err := sumRows.Close(); err != nil {
		return nil, err
	}
	if err := sumRows.Err(); err != nil {
		return nil, err
	}

	// 6. Usage records
	uRows, err := q.QueryContext(ctx, `
		SELECT group_id, bot_id, turn_seq, prompt_tokens, completion_tokens, total_tokens,
		       cost_micros, est_cost_micros, currency, cost_basis, cost_confirmed, created_at
		FROM room_usage_records ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for uRows.Next() {
		var r backupUsageRow
		var p, comp, tot, cm, em sql.NullInt64
		if err := uRows.Scan(&r.GroupID, &r.BotID, &r.TurnSeq, &p, &comp, &tot, &cm, &em,
			&r.Currency, &r.CostBasis, &r.CostConfirmed, &r.CreatedAt); err != nil {
			uRows.Close()
			return nil, err
		}
		r.PromptTokens = nullInt64Ptr(p)
		r.CompletionTokens = nullInt64Ptr(comp)
		r.TotalTokens = nullInt64Ptr(tot)
		r.CostMicros = nullInt64Ptr(cm)
		r.EstCostMicros = nullInt64Ptr(em)
		snap.UsageRecords = append(snap.UsageRecords, r)
	}
	if err := uRows.Close(); err != nil {
		return nil, err
	}
	if err := uRows.Err(); err != nil {
		return nil, err
	}

	// 6b. Runs
	runRows, err := q.QueryContext(ctx, `
		SELECT id, group_id, status, COALESCE(end_reason, ''), COALESCE(end_note, ''),
		       tokens_total, cost_micros, budget_micros, policy_id, COALESCE(verdict_json, ''),
		       started_at, ended_at
		FROM runs ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for runRows.Next() {
		var r backupRunRow
		var pid sql.NullInt64
		if err := runRows.Scan(&r.ID, &r.GroupID, &r.Status, &r.EndReason, &r.EndNote,
			&r.TokensTotal, &r.CostMicros, &r.BudgetMicros, &pid, &r.VerdictJSON,
			&r.StartedAt, &r.EndedAt); err != nil {
			runRows.Close()
			return nil, err
		}
		if pid.Valid {
			v := pid.Int64
			r.PolicyID = &v
		}
		snap.Runs = append(snap.Runs, r)
	}
	if err := runRows.Close(); err != nil {
		return nil, err
	}
	if err := runRows.Err(); err != nil {
		return nil, err
	}

	// 6d. Personas
	personaRows, err := q.QueryContext(ctx, `
		SELECT id, slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at
		FROM personas ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for personaRows.Next() {
		var r backupPersonaRow
		if err := personaRows.Scan(&r.ID, &r.Slug, &r.Name, &r.Stance, &r.Style, &r.Constraints, &r.ExamplesJSON, &r.IsBuiltin, &r.CreatedAt, &r.UpdatedAt); err != nil {
			personaRows.Close()
			return nil, err
		}
		snap.Personas = append(snap.Personas, r)
	}
	if err := personaRows.Close(); err != nil {
		return nil, err
	}

	// 6c. Turns
	turnRows, err := q.QueryContext(ctx, `
		SELECT id, run_id, group_id, member_id, seq, model, prompt_snapshot, output,
		       tokens_in, tokens_out, latency_ms, cost_micros, timeout, retries,
		       repetition_score, created_at
		FROM turns ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for turnRows.Next() {
		var r backupTurnRow
		var timeout int
		if err := turnRows.Scan(&r.ID, &r.RunID, &r.GroupID, &r.MemberID, &r.Seq, &r.Model,
			&r.PromptSnapshot, &r.Output, &r.TokensIn, &r.TokensOut, &r.LatencyMs, &r.CostMicros,
			&timeout, &r.Retries, &r.RepetitionScore, &r.CreatedAt); err != nil {
			turnRows.Close()
			return nil, err
		}
		r.Timeout = timeout
		snap.Turns = append(snap.Turns, r)
	}
	if err := turnRows.Close(); err != nil {
		return nil, err
	}
	if err := turnRows.Err(); err != nil {
		return nil, err
	}

	// 7. Tools + decrypted webhook secrets
	tRows, err := q.QueryContext(ctx, `
		SELECT id, name, description, input_schema, timeout_ms, enabled, kind,
		       webhook_url, webhook_headers_enc, webhook_secret_enc, created_at, updated_at
		FROM tools ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for tRows.Next() {
		var r backupToolRow
		var headersEnc, secretEnc string
		if err := tRows.Scan(&r.ID, &r.Name, &r.Description, &r.InputSchema, &r.TimeoutMs,
			&r.Enabled, &r.Kind, &r.WebhookURL, &headersEnc, &secretEnc,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			tRows.Close()
			return nil, err
		}
		if headersEnc != "" {
			plain, decErr := DecryptToolSecret(key, headersEnc, r.ID)
			if decErr != nil {
				tRows.Close()
				return nil, fmt.Errorf("decrypt tool %d headers: %w", r.ID, decErr)
			}
			r.WebhookHeaders = plain
		}
		if secretEnc != "" {
			plain, decErr := DecryptToolSecret(key, secretEnc, r.ID)
			if decErr != nil {
				tRows.Close()
				return nil, fmt.Errorf("decrypt tool %d secret: %w", r.ID, decErr)
			}
			r.WebhookSecret = plain
		}
		snap.Tools = append(snap.Tools, r)
	}
	if err := tRows.Close(); err != nil {
		return nil, err
	}
	if err := tRows.Err(); err != nil {
		return nil, err
	}

	// 8. Member tool assignments
	mtRows, err := q.QueryContext(ctx, `
		SELECT group_id, bot_id, tool_id, enabled, max_calls_per_turn
		FROM member_tools ORDER BY group_id ASC, bot_id ASC, tool_id ASC`)
	if err != nil {
		return nil, err
	}
	for mtRows.Next() {
		var r backupMemberToolRow
		if err := mtRows.Scan(&r.GroupID, &r.BotID, &r.ToolID, &r.Enabled, &r.MaxCallsPerTurn); err != nil {
			mtRows.Close()
			return nil, err
		}
		snap.MemberTools = append(snap.MemberTools, r)
	}
	if err := mtRows.Close(); err != nil {
		return nil, err
	}
	if err := mtRows.Err(); err != nil {
		return nil, err
	}

	// 9. LLM connections + decrypted keys + model prices + managed agents
	cRows, err := q.QueryContext(ctx, `
		SELECT id, provider, label, api_key_enc, api_key_last4, model_hint,
		       last_checked_at, last_check_status, last_check_error, created_at, updated_at
		FROM llm_connections ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var r backupConnectionRow
		var apiEnc string
		if err := cRows.Scan(&r.ID, &r.Provider, &r.Label, &apiEnc, &r.KeyLast4,
			&r.ModelHint, &r.LastCheckedAt, &r.LastCheckStatus, &r.LastCheckError,
			&r.CreatedAt, &r.UpdatedAt); err != nil {
			cRows.Close()
			return nil, err
		}
		if apiEnc != "" {
			plain, decErr := DecryptToken(key, apiEnc, ConnectionAAD(r.ID))
			if decErr != nil {
				cRows.Close()
				return nil, fmt.Errorf("decrypt connection %d api key: %w", r.ID, decErr)
			}
			r.APIKey = plain
		}
		snap.LLMConnections = append(snap.LLMConnections, r)
	}
	if err := cRows.Close(); err != nil {
		return nil, err
	}
	if err := cRows.Err(); err != nil {
		return nil, err
	}

	mpRows, err := q.QueryContext(ctx, `
		SELECT connection_id, model, input_micros_per_1m, output_micros_per_1m, currency, updated_at
		FROM llm_model_prices ORDER BY connection_id ASC, model ASC`)
	if err != nil {
		return nil, err
	}
	for mpRows.Next() {
		var r backupModelPriceRow
		if err := mpRows.Scan(&r.ConnectionID, &r.Model, &r.InputMicrosPer1M,
			&r.OutputMicrosPer1M, &r.Currency, &r.UpdatedAt); err != nil {
			mpRows.Close()
			return nil, err
		}
		snap.ModelPrices = append(snap.ModelPrices, r)
	}
	if err := mpRows.Close(); err != nil {
		return nil, err
	}
	if err := mpRows.Err(); err != nil {
		return nil, err
	}

	maRows, err := q.QueryContext(ctx, `
		SELECT id, group_id, bot_id, connection_id, model, persona,
		       max_output_tokens, context_max_messages, context_max_chars,
		       daily_run_limit, daily_budget_micros, enabled, created_at, updated_at
		FROM managed_agents ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for maRows.Next() {
		var r backupManagedRow
		var budget sql.NullInt64
		if err := maRows.Scan(&r.ID, &r.GroupID, &r.BotID, &r.ConnectionID, &r.Model,
			&r.Persona, &r.MaxOutputTokens, &r.ContextMaxMessages, &r.ContextMaxChars,
			&r.DailyRunLimit, &budget, &r.Enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			maRows.Close()
			return nil, err
		}
		r.DailyBudgetMicros = nullInt64Ptr(budget)
		snap.ManagedAgents = append(snap.ManagedAgents, r)
	}
	if err := maRows.Close(); err != nil {
		return nil, err
	}
	if err := maRows.Err(); err != nil {
		return nil, err
	}

	// All reads are done: release the snapshot before the Argon2id key derivation.
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("end backup snapshot: %w", err)
	}

	rawJSON, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	defer clearBytes(rawJSON)

	return SealBackupEnvelope(rawJSON, passphrase)
}

// beginSnapshotTx opens a read-only transaction that sees one consistent view
// of the database for its whole lifetime.
func (s *Store) beginSnapshotTx(ctx context.Context) (*sql.Tx, error) {
	if s.dialect == dialectPostgres {
		return s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	}
	return s.ro.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}
func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

// RestoreBackup decrypts a .botlink archive using passphrase, validates integrity
// and target key availability BEFORE opening any DB write lock, re-encrypts every
// token/secret under THIS instance's active TOKEN_ENCRYPTION_KEY, and imports all
// state atomically inside a single SQLite write transaction.
func (s *Store) RestoreBackup(ctx context.Context, envelope []byte, passphrase string, _ int64) (BackupRestoreSummary, error) {
	targetKey := s.key()
	if len(targetKey) < 32 {
		return BackupRestoreSummary{}, ErrKeyTooShort
	}
	plainJSON, err := OpenBackupEnvelope(envelope, passphrase)
	if err != nil {
		return BackupRestoreSummary{}, err
	}
	defer clearBytes(plainJSON)

	var snap backupSnapshot
	if err := json.Unmarshal(plainJSON, &snap); err != nil {
		return BackupRestoreSummary{}, ErrBackupInvalidOrTampered
	}
	if snap.Version != backupFormatVer {
		return BackupRestoreSummary{}, ErrBackupInvalidOrTampered
	}

	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		clearStmts := []string{
			"DELETE FROM turns",
			"DELETE FROM runs",
			"DELETE FROM personas",
			"DELETE FROM tool_calls",
			"DELETE FROM agent_runs",
			"DELETE FROM member_tools",
			"DELETE FROM managed_agents",
			"DELETE FROM room_usage_records",
			"DELETE FROM group_summaries",
			"DELETE FROM group_skills",
			"DELETE FROM messages",
			"DELETE FROM bot_members",
			"DELETE FROM groups",
			"DELETE FROM llm_model_prices",
			"DELETE FROM llm_connections",
			"DELETE FROM tools",
		}
		for _, stmt := range clearStmts {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}

		for _, c := range snap.LLMConnections {
			var encKey string
			if c.APIKey != "" {
				encKey, err = EncryptToken(targetKey, c.APIKey, ConnectionAAD(c.ID))
				if err != nil {
					return err
				}
			}
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO llm_connections
				  (id, provider, label, api_key_enc, api_key_last4, model_hint,
				   last_checked_at, last_check_status, last_check_error, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				c.ID, c.Provider, c.Label, encKey, c.KeyLast4, c.ModelHint,
				c.LastCheckedAt, c.LastCheckStatus, c.LastCheckError, c.CreatedAt, c.UpdatedAt); err != nil {
				return err
			}
		}

		for _, p := range snap.ModelPrices {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO llm_model_prices
				  (connection_id, model, input_micros_per_1m, output_micros_per_1m, currency, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				p.ConnectionID, p.Model, p.InputMicrosPer1M, p.OutputMicrosPer1M, p.Currency, p.UpdatedAt); err != nil {
				return err
			}
		}

		for _, t := range snap.Tools {
			headersEnc, err := EncryptToolSecret(targetKey, t.WebhookHeaders, t.ID)
			if err != nil {
				return err
			}
			secretEnc, err := EncryptToolSecret(targetKey, t.WebhookSecret, t.ID)
			if err != nil {
				return err
			}
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO tools
				  (id, name, description, input_schema, timeout_ms, enabled, kind,
				   webhook_url, webhook_headers_enc, webhook_secret_enc, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.ID, t.Name, t.Description, t.InputSchema, t.TimeoutMs, t.Enabled, t.Kind,
				t.WebhookURL, headersEnc, secretEnc, t.CreatedAt, t.UpdatedAt); err != nil {
				return err
			}
		}

		for _, g := range snap.Groups {
			tq := g.TurnQueueJSON
			if strings.TrimSpace(tq) == "" {
				tq = "[]"
			}
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO groups
				  (id, name, description, topic, shared_context, status, turn_mode,
				   max_turns, turn_seq, turn_epoch, current_turn_bot_id, turn_queue,
				   mock_delay_sec, turn_started_at, skip_streak, directed_streak, last_handoff_at,
				   created_at, updated_at, budget_micros, template_slug)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				g.ID, g.Name, g.Description, g.Topic, g.SharedContext, g.Status, g.TurnMode,
				g.MaxTurns, g.TurnSeq, g.TurnEpoch, g.CurrentTurnBotID, tq,
				g.MockDelaySec, g.TurnStartedAt, g.SkipStreak, g.DirectedStreak, g.LastHandoffAt,
				g.CreatedAt, g.UpdatedAt, g.BudgetMicros, nullStringOrNil(g.TemplateSlug)); err != nil {
				return err
			}
			noteChange(ctx, g.ID)
		}

		for _, m := range snap.Members {
			hash := m.TokenHash
			var tokenEnc string
			if m.AgentToken != "" {
				hash = HashToken(m.AgentToken)
				tokenEnc, err = EncryptToken(targetKey, m.AgentToken, MemberAAD(m.GroupID, m.BotID))
				if err != nil {
					return err
				}
			}
			ls := m.LatencySamples
			if strings.TrimSpace(ls) == "" {
				ls = "[]"
			}
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO bot_members
				  (group_id, bot_id, name, role_title, role_prompt, accent_color, is_mock,
				   token_hash, token_enc, last_seen_at, consecutive_failures,
				   last_latency_ms, avg_latency_ms, response_count, skip_count,
				   last_activity_at, latency_samples, cooldown_until, cooldown_reason,
				   persona_id, member_type)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.GroupID, m.BotID, m.Name, m.RoleTitle, m.RolePrompt, m.AccentColor, m.IsMock,
				hash, tokenEnc, m.LastSeenAt, m.ConsecutiveFailures,
				m.LastLatencyMs, m.AvgLatencyMs, m.ResponseCount, m.SkipCount,
				m.LastActivityAt, ls, m.CooldownUntil, m.CooldownReason,
				m.PersonaID, memberTypeOrBot(m.MemberType)); err != nil {
				return err
			}
		}

		for _, r := range snap.Runs {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO runs
				  (id, group_id, status, end_reason, end_note, tokens_total, cost_micros,
				   budget_micros, policy_id, verdict_json, started_at, ended_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				r.ID, r.GroupID, r.Status, r.EndReason, r.EndNote, r.TokensTotal, r.CostMicros,
				r.BudgetMicros, r.PolicyID, r.VerdictJSON, r.StartedAt, r.EndedAt); err != nil {
				return err
			}
		}

		for _, p := range snap.Personas {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO personas
				  (id, slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				p.ID, p.Slug, p.Name, p.Stance, p.Style, p.Constraints, p.ExamplesJSON, p.IsBuiltin, p.CreatedAt, p.UpdatedAt); err != nil {
				return err
			}
		}

		for _, t := range snap.Turns {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO turns
				  (id, run_id, group_id, member_id, seq, model, prompt_snapshot, output,
				   tokens_in, tokens_out, latency_ms, cost_micros, timeout, retries,
				   repetition_score, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.ID, t.RunID, t.GroupID, t.MemberID, t.Seq, t.Model, t.PromptSnapshot, t.Output,
				t.TokensIn, t.TokensOut, t.LatencyMs, t.CostMicros, t.Timeout, t.Retries,
				t.RepetitionScore, t.CreatedAt); err != nil {
				return err
			}
		}

		for _, msg := range snap.Messages {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO messages
				  (id, group_id, turn_seq, sender_bot_id, sender_name, sender_color, role, content,
				   intent, reply_to_id, addressed_to, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				msg.ID, msg.GroupID, msg.TurnSeq, msg.SenderBotID, msg.SenderName,
				msg.SenderColor, msg.Role, msg.Content, msg.Intent, msg.ReplyToID,
				msg.AddressedTo, msg.CreatedAt); err != nil {
				return err
			}
		}

		for _, sk := range snap.Skills {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO group_skills
				  (id, group_id, name, content, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				sk.ID, sk.GroupID, sk.Name, sk.Content, sk.CreatedAt, sk.UpdatedAt); err != nil {
				return err
			}
		}

		for _, sm := range snap.Summaries {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO group_summaries
				  (id, group_id, summary_seq, turn_seq, content, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				sm.ID, sm.GroupID, sm.SummarySeq, sm.TurnSeq, sm.Content, sm.CreatedAt); err != nil {
				return err
			}
		}

		for _, u := range snap.UsageRecords {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO room_usage_records
				  (group_id, bot_id, turn_seq, prompt_tokens, completion_tokens, total_tokens,
				   cost_micros, est_cost_micros, currency, cost_basis, cost_confirmed, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				u.GroupID, u.BotID, u.TurnSeq, u.PromptTokens, u.CompletionTokens, u.TotalTokens,
				u.CostMicros, u.EstCostMicros, u.Currency, u.CostBasis, u.CostConfirmed, u.CreatedAt); err != nil {
				return err
			}
		}

		for _, mt := range snap.MemberTools {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO member_tools
				  (group_id, bot_id, tool_id, enabled, max_calls_per_turn)
				VALUES (?, ?, ?, ?, ?)`,
				mt.GroupID, mt.BotID, mt.ToolID, mt.Enabled, mt.MaxCallsPerTurn); err != nil {
				return err
			}
		}

		for _, ma := range snap.ManagedAgents {
			if _, err := conn.ExecContext(ctx, `
				INSERT INTO managed_agents
				  (id, group_id, bot_id, connection_id, model, persona,
				   max_output_tokens, context_max_messages, context_max_chars,
				   daily_run_limit, daily_budget_micros, enabled, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				ma.ID, ma.GroupID, ma.BotID, ma.ConnectionID, ma.Model, ma.Persona,
				ma.MaxOutputTokens, ma.ContextMaxMessages, ma.ContextMaxChars,
				ma.DailyRunLimit, ma.DailyBudgetMicros, ma.Enabled, ma.CreatedAt, ma.UpdatedAt); err != nil {
				return err
			}
		}

		if s.dialect == dialectPostgres {
			if err := resetPostgresSequencesTx(ctx, conn); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return BackupRestoreSummary{}, err
	}

	s.presenceMu.Lock()
	s.presence = map[string]presenceEntry{}
	s.botSeen = map[int64]map[string]int64{}
	s.presenceMu.Unlock()

	return BackupRestoreSummary{
		GroupsRestored:   len(snap.Groups),
		MembersRestored:  len(snap.Members),
		MessagesRestored: len(snap.Messages),
	}, nil
}
