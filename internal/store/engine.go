package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// This file ports the turn engine of lib/groups.mo and lib/rooms.mo.

// isMentionBoundary treats whitespace and most punctuation as separators so
// "@Ali" never matches "@Ali2". Hyphen and underscore stay inside a name:
// "@Ali-2" and "@Ali_X" must not match a member named "Ali".
func isMentionBoundary(r rune) bool {
	if r == '-' || r == '_' {
		return false
	}
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// mentionMatcher lowercases the message once and reuses it for every member,
// so a leader message with N members costs one conversion instead of N.
type mentionMatcher struct {
	text []rune
}

func newMentionMatcher(text string) mentionMatcher {
	return mentionMatcher{text: []rune(strings.ToLower(text))}
}

func (m mentionMatcher) matches(name string) bool {
	if name == "" {
		return false
	}
	target := []rune(strings.ToLower("@" + name))
	rs := m.text
	for i := 0; i+len(target) <= len(rs); i++ {
		matched := true
		for j := range target {
			if rs[i+j] != target[j] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		beforeOK := i == 0 || isMentionBoundary(rs[i-1])
		after := i + len(target)
		afterOK := after == len(rs) || isMentionBoundary(rs[after])
		if beforeOK && afterOK {
			return true
		}
	}
	return false
}

func mentionsMember(text, name string) bool {
	return newMentionMatcher(text).matches(name)
}

const latencyBucketMs = int64(10_000)

func inCooldown(m Member, nowMs int64) bool {
	return m.CooldownUntil > nowMs
}

func effectiveFailures(m Member, nowMs int64) int64 {
	if m.CooldownUntil > 0 && nowMs >= m.CooldownUntil {
		return 0
	}
	return m.ConsecutiveFailures
}

func latencyBucket(m Member) int64 {
	if m.ResponseCount <= 0 || m.AvgLatencyMs <= 0 {
		return 0
	}
	return m.AvgLatencyMs / latencyBucketMs
}

// smartCandidateBetter orders candidate speakers by availability and health:
// non-cooldown -> online -> optional failure preference -> faster latency tier
// (with exact average latency tie-breaking for @channel queues).
func smartCandidateBetter(a, b Member, nowMs int64, preferZeroFailures bool) bool {
	aCool := inCooldown(a, nowMs)
	bCool := inCooldown(b, nowMs)
	if aCool != bCool {
		return !aCool
	}
	aOn := isOnline(a, nowMs)
	bOn := isOnline(b, nowMs)
	if aOn != bOn {
		return aOn
	}
	if preferZeroFailures {
		aFail := effectiveFailures(a, nowMs)
		bFail := effectiveFailures(b, nowMs)
		if aFail != bFail {
			return aFail < bFail
		}
	}
	aBucket := latencyBucket(a)
	bBucket := latencyBucket(b)
	if aBucket != bBucket {
		return aBucket < bBucket
	}
	if preferZeroFailures {
		aHas := a.ResponseCount > 0
		bHas := b.ResponseCount > 0
		if aHas && bHas && a.AvgLatencyMs != b.AvgLatencyMs {
			return a.AvgLatencyMs < b.AvgLatencyMs
		}
		if aHas != bHas {
			return aHas
		}
	}
	return false
}

// nextAutoSpeaker returns the smartest healthy next speaker in circular order
// after `after`: avoiding members in cooldown and preferring online, zero-error,
// faster members while preserving circular rotation among equally healthy peers.
// Falls back to `after` itself if all peers are in cooldown and `after` is
// healthy & online, or strict circular fallback when everyone is unavailable.
func nextAutoSpeaker(ms []Member, after *string, nowMs int64) *string {
	n := len(ms)
	if n == 0 {
		return nil
	}
	afterID := ""
	if after != nil {
		afterID = *after
	}
	start := 0
	if afterID != "" {
		afterNum := botNum(afterID)
		for _, m := range ms {
			if botNum(m.BotID) <= afterNum {
				start++
			}
		}
	}
	candidates := make([]Member, 0, n)
	var afterMember *Member
	var anyHealthyCandidate bool
	for k := 0; k < n; k++ {
		candidate := ms[(start+k)%n]
		if candidate.BotID == afterID {
			c := candidate
			afterMember = &c
			continue
		}
		if !inCooldown(candidate, nowMs) {
			anyHealthyCandidate = true
		}
		candidates = append(candidates, candidate)
	}
	if len(candidates) == 0 {
		id := ms[start%n].BotID
		return &id
	}
	if !anyHealthyCandidate && afterMember != nil && !inCooldown(*afterMember, nowMs) && isOnline(*afterMember, nowMs) {
		id := afterMember.BotID
		return &id
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if anyHealthyCandidate {
			if smartCandidateBetter(c, best, nowMs, false) {
				best = c
			}
		} else {
			if isOnline(c, nowMs) != isOnline(best, nowMs) {
				if isOnline(c, nowMs) {
					best = c
				}
			} else if c.CooldownUntil < best.CooldownUntil {
				best = c
			}
		}
	}
	id := best.BotID
	return &id
}

func recordMemberSuccessTx(ctx context.Context, conn sqlExecutor, groupID int64, botID string, turnStartedAt, nowMs int64) error {
	var name, samplesRaw string
	var avgMs, count, cooldownUntil int64
	err := conn.QueryRowContext(ctx,
		`SELECT name, avg_latency_ms, response_count, latency_samples, cooldown_until
		 FROM bot_members WHERE group_id = ? AND bot_id = ?`,
		groupID, botID).Scan(&name, &avgMs, &count, &samplesRaw, &cooldownUntil)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	latency := nowMs - turnStartedAt
	if latency < 0 {
		latency = 0
	}
	newCount := count + 1
	newAvg := ((avgMs * count) + latency) / newCount
	samples := appendLatencySample(parseLatencySamples(samplesRaw), latency)
	samplesJSON, _ := json.Marshal(samples)
	if _, err := conn.ExecContext(ctx,
		`UPDATE bot_members
		 SET consecutive_failures = 0,
		     last_latency_ms = ?,
		     avg_latency_ms = ?,
		     response_count = ?,
		     latency_samples = ?,
		     last_activity_at = ?,
		     cooldown_until = 0,
		     cooldown_reason = ''
		 WHERE group_id = ? AND bot_id = ?`,
		latency, newAvg, newCount, string(samplesJSON), nowMs, groupID, botID); err != nil {
		return err
	}
	if cooldownUntil > nowMs {
		if _, err := insertMessage(ctx, conn, &Message{
			GroupID: groupID, TurnSeq: nil, SenderBotID: "system",
			SenderName: "النظام", SenderColor: "#6B7280", Role: "bot",
			Content: "تمت إعادة تفعيل العضو " + name + " تلقائيًا بعد استجابته.", CreatedAt: nowMs,
		}); err != nil {
			return err
		}
	}
	noteChange(ctx, groupID)
	return nil
}

func recordMemberFailureTx(ctx context.Context, conn sqlExecutor, threshold, durationMs, groupID int64, botID, reason string, nowMs int64) (bool, error) {
	if threshold <= 0 {
		threshold = DefaultCooldownThreshold
	}
	if durationMs <= 0 {
		durationMs = DefaultCooldownDurationSec * 1000
	}
	var name string
	var failures, prevCooldownUntil int64
	var prevReason string
	err := conn.QueryRowContext(ctx,
		`SELECT name, consecutive_failures, cooldown_until, cooldown_reason
		 FROM bot_members WHERE group_id = ? AND bot_id = ?`,
		groupID, botID).Scan(&name, &failures, &prevCooldownUntil, &prevReason)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if prevCooldownUntil > 0 && nowMs >= prevCooldownUntil {
		failures = 0
	}
	failures++
	nextCooldownUntil := prevCooldownUntil
	nextReason := prevReason
	enteredCooldown := false
	cleanReason := capText(trimText(Sanitize(reason)), 160)
	if cleanReason == "" {
		cleanReason = "تعذر الاستجابة في الوقت المحدد"
	}
	if failures >= threshold {
		nextCooldownUntil = nowMs + durationMs
		nextReason = cleanReason
		if prevCooldownUntil <= nowMs {
			enteredCooldown = true
		}
	} else if prevCooldownUntil <= nowMs {
		nextCooldownUntil = 0
		nextReason = ""
	}
	if _, err := conn.ExecContext(ctx,
		`UPDATE bot_members
		 SET consecutive_failures = ?, skip_count = skip_count + 1, last_activity_at = ?, cooldown_until = ?, cooldown_reason = ?
		 WHERE group_id = ? AND bot_id = ?`,
		failures, nowMs, nextCooldownUntil, nextReason, groupID, botID); err != nil {
		return false, err
	}
	if enteredCooldown {
		durSec := (durationMs + 999) / 1000
		msg := "تم إدخال العضو " + name + " في فترة تهدئة تلقائية (" +
			strconv.FormatInt(durSec, 10) + " ث) بعد " +
			strconv.FormatInt(failures, 10) + " إخفاقات متتالية (" + cleanReason + ")."
		if _, err := insertMessage(ctx, conn, &Message{
			GroupID: groupID, TurnSeq: nil, SenderBotID: "system",
			SenderName: "النظام", SenderColor: "#6B7280", Role: "bot",
			Content: msg, CreatedAt: nowMs,
		}); err != nil {
			return false, err
		}
		var gName, gStatus string
		var gTurnSeq, gMaxTurns int64
		if gErr := conn.QueryRowContext(ctx,
			"SELECT name, status, turn_seq, max_turns FROM groups WHERE id = ?",
			groupID).Scan(&gName, &gStatus, &gTurnSeq, &gMaxTurns); gErr == nil {
			noteAlert(ctx, AlertEvent{
				EventType:   AlertBotCooldown,
				GroupID:     groupID,
				GroupName:   gName,
				GroupStatus: gStatus,
				BotID:       botID,
				BotName:     name,
				Reason:      cleanReason,
				TurnSeq:     gTurnSeq,
				MaxTurns:    gMaxTurns,
				OccurredAt:  nowMs,
			})
		}
	}
	noteChange(ctx, groupID)
	return enteredCooldown, nil
}

// popQueue pops the first still-existing botId off the queue.
func popQueue(queue []string, ms []Member) (*string, []string) {
	exists := func(id string) bool {
		for _, m := range ms {
			if m.BotID == id {
				return true
			}
		}
		return false
	}
	for i, id := range queue {
		if exists(id) {
			rest := append([]string{}, queue[i+1:]...)
			v := id
			return &v, rest
		}
	}
	return nil, []string{}
}

func hasMember(ms []Member, botID *string) bool {
	if botID == nil {
		return false
	}
	for _, m := range ms {
		if m.BotID == *botID {
			return true
		}
	}
	return false
}

// botHoldsTurn reports whether botID is currently allowed to act in g's turn.
// In parallel mode every member still listed in TurnQueue holds the active
// round concurrently; in sequential modes only CurrentTurnBotID holds it.
func botHoldsTurn(g *Group, botID string) bool {
	if g == nil || g.Status != "running" {
		return false
	}
	if g.TurnMode == "parallel" {
		for _, id := range g.TurnQueue {
			if id == botID {
				return true
			}
		}
		return false
	}
	return g.CurrentTurnBotID != nil && *g.CurrentTurnBotID == botID
}

// TurnState returns the minimal turn snapshot for SSE change frames from the
// read pool: one group-row read, no messages, no presence write, and no lazy
// mock application, so streaming a frame never mutates state. botID is the
// room member the stream belongs to, or "" for admin streams (IsYourTurn is
// then omitted). The IsYourTurn rule is botHoldsTurn, exactly as GetRoomState.
func (s *Store) TurnState(ctx context.Context, groupID int64, botID string) (*GroupTurnState, error) {
	g, err := loadGroup(ctx, s.readExec(), groupID)
	if err != nil {
		return nil, err
	}
	state := &GroupTurnState{
		Status:           g.Status,
		TurnSeq:          g.TurnSeq,
		MaxTurns:         g.MaxTurns,
		CurrentTurnBotID: g.CurrentTurnBotID,
	}
	if botID != "" {
		yourTurn := botHoldsTurn(g, botID)
		state.IsYourTurn = &yourTurn
	}
	return state, nil
}

// parallelParticipants returns all members eligible to reply in a parallel
// round in sorted bot_id order (external/mock members plus enabled managed bots).
func parallelParticipants(ms []Member) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		if m.IsManaged && !m.ManagedEnabled {
			continue
		}
		out = append(out, m.BotID)
	}
	return out
}

func filterQueueByAllowed(queue []string, allowed []string) []string {
	set := make(map[string]struct{}, len(allowed))
	for _, id := range allowed {
		set[id] = struct{}{}
	}
	out := make([]string, 0, len(queue))
	for _, id := range queue {
		if _, ok := set[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

func removeFromQueue(queue []string, botID string) []string {
	out := make([]string, 0, len(queue))
	for _, id := range queue {
		if id != botID {
			out = append(out, id)
		}
	}
	return out
}

func syncParallelCurrentTurn(g *Group) {
	if len(g.TurnQueue) > 0 {
		v := g.TurnQueue[0]
		g.CurrentTurnBotID = &v
		return
	}
	g.CurrentTurnBotID = nil
}

func advanceParallelRound(g *Group, ms []Member, newSeq, nowMs int64) {
	g.TurnEpoch++
	if newSeq > g.MaxTurns {
		g.Status = "completed"
		g.TurnSeq = newSeq
		g.CurrentTurnBotID = nil
		g.TurnQueue = []string{}
		g.TurnStartedAt = nowMs
		g.UpdatedAt = nowMs
		g.endReason = EndReasonMaxRounds
		return
	}
	participants := parallelParticipants(ms)
	if len(participants) == 0 {
		g.Status = "paused"
		g.TurnSeq = newSeq
		g.CurrentTurnBotID = nil
		g.TurnQueue = []string{}
		g.TurnStartedAt = nowMs
		g.UpdatedAt = nowMs
		return
	}
	g.Status = "running"
	g.TurnSeq = newSeq
	g.TurnQueue = participants
	syncParallelCurrentTurn(g)
	g.TurnStartedAt = nowMs
	g.UpdatedAt = nowMs
}

func hasRoundRepliesTx(ctx context.Context, q querier, groupID, turnSeq int64) (bool, error) {
	var count int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages
		 WHERE group_id = ? AND turn_seq = ? AND role = 'bot' AND sender_bot_id != 'system'`,
		groupID, turnSeq).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func maybeNoteMaxTurnsAlert(ctx context.Context, prevStatus string, g *Group, nowMs int64) {
	if prevStatus != "completed" && g.Status == "completed" && g.TurnSeq > g.MaxTurns {
		noteAlert(ctx, AlertEvent{
			EventType:   AlertGroupMaxTurnsReached,
			GroupID:     g.ID,
			GroupName:   g.Name,
			GroupStatus: g.Status,
			TurnSeq:     clampCompletedTurn(g.TurnSeq, g.MaxTurns),
			MaxTurns:    g.MaxTurns,
			OccurredAt:  nowMs,
		})
	}
}

func clampCompletedTurn(turnSeq, maxTurns int64) int64 {
	if maxTurns > 0 && turnSeq > maxTurns {
		return maxTurns
	}
	return turnSeq
}

// replyEnvelope is the additive metadata submitted with a bot reply.
// AddressedTo is always derived on the server from @mentions.
type replyEnvelope struct {
	Intent      string
	ReplyToID   int64
	AddressedTo []string
}

// advanceGroupAfterBotReplyTx updates turn/round state and cancels superseded
// pending tool calls after botID submits a reply (real, managed, or mock).
func advanceGroupAfterBotReplyTx(ctx context.Context, conn sqlExecutor, g *Group, ms []Member, botID, content string, env replyEnvelope, nowMs int64) error {
	prevStatus := g.Status
	g.SkipStreak = 0
	if g.TurnMode == "parallel" {
		g.TurnQueue = removeFromQueue(g.TurnQueue, botID)
		if len(g.TurnQueue) > 0 {
			syncParallelCurrentTurn(g)
			g.UpdatedAt = nowMs
			return cancelPendingToolCallsForBotTx(ctx, conn, g.ID, botID, nowMs)
		}
		advanceParallelRound(g, ms, g.TurnSeq+1, nowMs)
		maybeNoteMaxTurnsAlert(ctx, prevStatus, g, nowMs)
		return cancelPendingToolCallsTx(ctx, conn, g.ID, nowMs)
	}
	directedTo := ""
	if g.TurnMode == "auto_round_robin" {
		if target := pickDirectedTarget(env.AddressedTo, ms, botID, nowMs); target != "" {
			if g.DirectedStreak >= directedStreakLimit {
				// Loop guard: one system event, then silent fallback to rotation.
				if _, err := insertMessage(ctx, conn, &Message{
					GroupID: g.ID, TurnSeq: nil, SenderBotID: "system",
					SenderName: "النظام", SenderColor: "#6B7280", Role: "bot",
					Content:   "توقّف توجيه الدور المتتالي بعد 3 توجيهات؛ عاد الدور التلقائي.",
					CreatedAt: nowMs,
				}); err != nil {
					return err
				}
				g.DirectedStreak = 0
			} else {
				directedTo = target
			}
		}
	}
	advanceAfterReplyWithContent(g, ms, content, directedTo, nowMs)
	maybeNoteMaxTurnsAlert(ctx, prevStatus, g, nowMs)
	return cancelPendingToolCallsTx(ctx, conn, g.ID, nowMs)
}

// nextReviewSpeaker advances sequentially in sorted member order (Writer -> Reviewer -> Approver -> Writer...).
func nextReviewSpeaker(ms []Member, after *string) *string {
	n := len(ms)
	if n == 0 {
		return nil
	}
	afterID := ""
	if after != nil {
		afterID = *after
	}
	if afterID == "" {
		id := ms[0].BotID
		return &id
	}
	for i, m := range ms {
		if m.BotID == afterID {
			id := ms[(i+1)%n].BotID
			return &id
		}
	}
	id := ms[0].BotID
	return &id
}

var (
	reviewRejectRe  = regexp.MustCompile(`(?i)(?:\b(?:changes[_\s-]?requested|not\s+approved|rejected|needs[_\s-]?(?:revision|changes))\b|غير\s+معتمد|مرفوض|يحتاج\s+تعديل|طلب\s+تعديلات)`)
	reviewApproveRe = regexp.MustCompile(`(?i)(?:(?:^|[\s\[\(])(?:approved|lgtm|verdict:\s*approved?)(?:$|[\s\]\.,!\)])|تم\s+الاعتماد|معتمد)`)
)

func isReviewApproval(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	if reviewRejectRe.MatchString(content) {
		return false
	}
	return reviewApproveRe.MatchString(content)
}

func advanceAfterReplyWithContent(g *Group, ms []Member, content, directedTo string, nowMs int64) {
	newSeq := g.TurnSeq + 1
	g.TurnEpoch++ // a new turn assignment
	if newSeq > g.MaxTurns {
		g.Status = "completed"
		g.TurnSeq = newSeq
		g.CurrentTurnBotID = nil
		g.TurnQueue = []string{}
		g.TurnStartedAt = nowMs
		g.UpdatedAt = nowMs
		g.endReason = EndReasonMaxRounds
		return
	}
	switch g.TurnMode {
	case "auto_round_robin":
		g.Status = "running"
		g.TurnSeq = newSeq
		if directedTo != "" {
			// A mention-directed turn: the named member speaks next, the rest
			// keep their circular order in the queue, then rotation resumes.
			g.DirectedStreak++
			g.LastHandoffAt = nowMs
			id := directedTo
			g.CurrentTurnBotID = &id
			g.TurnQueue = rotationAfter(ms, id)
		} else if next, rest := popQueue(g.TurnQueue, ms); next != nil {
			g.DirectedStreak = 0
			g.CurrentTurnBotID = next
			g.TurnQueue = rest
		} else {
			g.DirectedStreak = 0
			g.CurrentTurnBotID = nextAutoSpeaker(ms, g.CurrentTurnBotID, nowMs)
			g.TurnQueue = []string{}
		}
		g.TurnStartedAt = nowMs
		g.UpdatedAt = nowMs
	case "review":
		idx := -1
		if g.CurrentTurnBotID != nil {
			for i, m := range ms {
				if m.BotID == *g.CurrentTurnBotID {
					idx = i
					break
				}
			}
		}
		isFinalReviewer := len(ms) >= 2 && idx == len(ms)-1
		if isFinalReviewer && isReviewApproval(content) {
			g.Status = "completed"
			g.TurnSeq = newSeq
			g.CurrentTurnBotID = nil
			g.TurnQueue = []string{}
			g.TurnStartedAt = nowMs
			g.UpdatedAt = nowMs
			g.endReason = EndReasonConsensus
			g.endNote = "the approver accepted the work"
			return
		}
		g.Status = "running"
		g.TurnSeq = newSeq
		g.CurrentTurnBotID = nextReviewSpeaker(ms, g.CurrentTurnBotID)
		g.TurnQueue = []string{}
		g.TurnStartedAt = nowMs
		g.UpdatedAt = nowMs
	case "leader_round":
		next, rest := popQueue(g.TurnQueue, ms)
		if next != nil {
			g.Status = "running"
			g.TurnSeq = newSeq
			g.CurrentTurnBotID = next
			g.TurnQueue = rest
			g.TurnStartedAt = nowMs
			g.UpdatedAt = nowMs
		} else {
			g.Status = "waiting_for_leader"
			g.TurnSeq = newSeq
			g.CurrentTurnBotID = nil
			g.TurnQueue = []string{}
			g.TurnStartedAt = nowMs
			g.UpdatedAt = nowMs
		}
	}
}

// advanceAfterSkip rotates the turn without consuming a turnSeq, so silent
// bots never exhaust maxTurns or complete a group without any messages.
func advanceAfterSkip(g *Group, ms []Member, nowMs int64) {
	switch g.TurnMode {
	case "auto_round_robin":
		g.CurrentTurnBotID = nextAutoSpeaker(ms, g.CurrentTurnBotID, nowMs)
		g.TurnQueue = []string{}
	case "review":
		g.CurrentTurnBotID = nextReviewSpeaker(ms, g.CurrentTurnBotID)
		g.TurnQueue = []string{}
	case "leader_round":
		next, rest := popQueue(g.TurnQueue, ms)
		if next != nil {
			g.Status = "running"
		} else {
			g.Status = "waiting_for_leader"
		}
		g.CurrentTurnBotID = next
		g.TurnQueue = rest
	}
	if g.CurrentTurnBotID != nil {
		g.TurnEpoch++ // skip rotation assigns the turn to another speaker
	}
	g.TurnStartedAt = nowMs
	g.UpdatedAt = nowMs
}

// ---------------------------------------------------------------------------
// Groups
// ---------------------------------------------------------------------------

func (s *Store) CreateGroup(ctx context.Context, in CreateGroupInput, nowMs int64) (int64, error) {
	if len(in.Members) < 2 || len(in.Members) > 10 {
		return 0, wrapErr(ErrValidation, "A group needs between 2 and 10 members")
	}
	if !validTemplateTurnMode(in.TurnMode) {
		return 0, wrapErr(ErrValidation, "unknown turn mode")
	}
	tokens := make([]string, len(in.Members))
	for i := range tokens {
		t, err := NewAgentToken()
		if err != nil {
			return 0, err
		}
		tokens[i] = t
	}
	var groupID int64
	err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		id, err := s.createGroupTx(ctx, conn, in, tokens, nowMs)
		if err != nil {
			return err
		}
		groupID = id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return groupID, nil
}

// createGroupTx writes one group and its members on an existing transaction.
// CreateGroup and CreateGroupFromTemplate share it, so a template creation
// leaves no orphan policy or persona when it fails.
func (s *Store) createGroupTx(ctx context.Context, conn sqlExecutor, in CreateGroupInput, tokens []string, nowMs int64) (int64, error) {
	var groupID int64
	{
		name := capText(trimText(Sanitize(in.Name)), 80)
		if name == "" {
			name = DefaultGroupName
		}
		desc := capText(trimText(Sanitize(in.Description)), 300)
		if desc == "" {
			desc = DefaultGroupDescription
		}
		maxTurns := in.MaxTurns
		if maxTurns == 0 {
			maxTurns = DefaultMaxTurns
		}
		validatedTurns, err := validateMaxTurns(maxTurns)
		if err != nil {
			return 0, err
		}
		maxTurns = validatedTurns
		mockDelay := DefaultMockDelaySec
		if in.MockDelaySec != nil {
			mockDelay = *in.MockDelaySec
		}
		status := "running"
		var current *string
		initialQueue := "[]"
		switch in.TurnMode {
		case "auto_round_robin", "review":
			v := "bot_1"
			current = &v
		case "parallel":
			v := "bot_1"
			current = &v
			ids := make([]string, len(in.Members))
			for i := range in.Members {
				ids[i] = "bot_" + strconv.Itoa(i+1)
			}
			if raw, err := json.Marshal(ids); err == nil {
				initialQueue = string(raw)
			}
		default:
			status = "waiting_for_leader"
		}
		epoch := int64(0)
		if current != nil {
			epoch = 1
		}
		var id int64
		budget := int64(0)
		if in.BudgetMicros != nil {
			budget = *in.BudgetMicros
		}
		if budget < 0 {
			return 0, wrapErr(ErrValidation, "budgetMicros cannot be negative")
		}
		err = conn.QueryRowContext(ctx,
			`INSERT INTO groups (name, description, topic, status, turn_mode, max_turns, turn_seq, turn_epoch,
			 current_turn_bot_id, turn_queue, mock_delay_sec, turn_started_at, created_at, updated_at, budget_micros, policy_id, template_slug)
			 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			name, desc, capText(trimText(Sanitize(in.Topic)), 500), status, in.TurnMode, maxTurns,
			epoch, current, initialQueue, mockDelay, nowMs, nowMs, nowMs, budget, in.PolicyID,
			nullStringOrNil(in.TemplateSlug)).Scan(&id)
		if err != nil {
			return 0, err
		}
		groupID = id
		for i, mi := range in.Members {
			m := buildMember(id, i+1, mi, tokens[i])
			if err := insertMember(ctx, conn, &m, tokens[i], s.key()); err != nil {
				return 0, err
			}
		}
		noteChange(ctx, groupID)
	}
	return groupID, nil
}

func (s *Store) ListGroups(ctx context.Context, nowMs int64) ([]GroupSummary, error) {
	rows, err := s.readExec().QueryContext(ctx,
		`SELECT g.id, g.name, g.description, g.topic, g.status, g.turn_mode,
		        g.turn_seq, g.max_turns, g.created_at, g.updated_at,
		        COUNT(m.bot_id) AS member_count,
		        COALESCE(SUM(CASE WHEN m.is_mock = 1 OR ? - m.last_seen_at <= ? THEN 1 ELSE 0 END), 0) AS online_count,
		        (SELECT COUNT(*) FROM messages AS msg WHERE msg.group_id = g.id) AS message_count,
		        COALESCE((SELECT r.end_reason FROM runs AS r WHERE r.group_id = g.id
		          ORDER BY r.id DESC LIMIT 1), '') AS last_end_reason,
		        g.budget_micros, g.policy_id
		 FROM groups g
		 LEFT JOIN bot_members m ON m.group_id = g.id
		 GROUP BY g.id
		 ORDER BY g.updated_at DESC, g.id DESC`, nowMs, OnlineWindowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GroupSummary
	for rows.Next() {
		var g GroupSummary
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.Topic, &g.Status, &g.TurnMode,
			&g.TurnSeq, &g.MaxTurns, &g.CreatedAt, &g.UpdatedAt,
			&g.MemberCount, &g.OnlineCount, &g.MessageCount, &g.LastEndReason, &g.BudgetMicros, &g.PolicyID); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []GroupSummary{}
	}
	return out, nil
}

// mockDue reports whether any active mock speaker's delay elapsed,
// using already-loaded rows so pollers need no extra queries for the check.
func mockDue(g *Group, ms []Member, nowMs int64) bool {
	if g.Status != "running" {
		return false
	}
	if nowMs-g.TurnStartedAt < g.MockDelaySec*1000 {
		return false
	}
	if g.TurnMode == "parallel" {
		for _, id := range g.TurnQueue {
			for _, m := range ms {
				if m.BotID == id && m.IsMock {
					return true
				}
			}
		}
		return false
	}
	if g.CurrentTurnBotID == nil {
		return false
	}
	for _, m := range ms {
		if m.BotID == *g.CurrentTurnBotID {
			return m.IsMock
		}
	}
	return false
}

// GetGroupDetailPaged returns group state plus a bounded slice of messages.
// beforeID loads older history, afterID returns only newer messages for
// delta polling; both are capped at 200.
func (s *Store) GetGroupDetailPaged(ctx context.Context, id, nowMs, beforeID, afterID, limit int64) (*GroupDetail, error) {
	g, err := loadGroup(ctx, s.readExec(), id)
	if err != nil {
		return nil, err
	}
	ms, err := loadMembers(ctx, s.readExec(), id, s.key())
	if err != nil {
		return nil, err
	}
	// Load once; only reload when a mock reply actually had to be applied.
	if mockDue(g, ms, nowMs) {
		if err := s.ProcessDueMock(ctx, id, nowMs); err != nil {
			return nil, err
		}
		if g, err = loadGroup(ctx, s.readExec(), id); err != nil {
			return nil, err
		}
		if ms, err = loadMembers(ctx, s.readExec(), id, s.key()); err != nil {
			return nil, err
		}
	}
	// Normalize once so the page size used for HasMore is exactly the one
	// passed to SQL (loadMessagesPage would otherwise clamp >200 internally).
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	msgs, err := loadMessagesPage(ctx, s.readExec(), id, beforeID, afterID, limit)
	if err != nil {
		return nil, err
	}
	var messageCount int64
	if err := s.readExec().QueryRowContext(ctx,
		"SELECT COUNT(*) FROM messages WHERE group_id = ?", id).Scan(&messageCount); err != nil {
		return nil, err
	}
	skills, err := loadGroupSkills(ctx, s.readExec(), id)
	if err != nil {
		return nil, err
	}
	summaries, err := loadGroupSummaries(ctx, s.readExec(), id)
	if err != nil {
		return nil, err
	}
	groupUsage, _, err := loadGroupUsageSummaries(ctx, s.readExec(), id)
	if err != nil {
		return nil, err
	}
	s.markPresenceOnline(id, ms, nowMs)
	members := make([]Member, len(ms))
	for i, m := range ms {
		members[i] = m.withOnline(nowMs)
	}
	return &GroupDetail{
		Group: *g, Members: members, Messages: msgs,
		MessageCount: messageCount,
		HasMore:      len(msgs) >= int(limit),
		Skills:       skills, Summaries: summaries,
		Usage: groupUsage,
	}, nil
}

func (s *Store) GetGroupDetail(ctx context.Context, id int64, nowMs int64) (*GroupDetail, error) {
	return s.GetGroupDetailPaged(ctx, id, nowMs, 0, 0, 100)
}

func (s *Store) SendLeaderMessage(ctx context.Context, groupID int64, rawText string, nowMs int64) error {
	text := Sanitize(rawText)
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		switch g.Status {
		case "paused":
			return wrapErr(ErrValidation, "Group is paused: resume it before sending messages")
		case "completed":
			return wrapErr(ErrValidation, "Group has completed")
		case "stopped":
			return wrapErr(ErrValidation, "Group is stopped")
		}
		if text == "" {
			return wrapErr(ErrValidation, "Message is empty")
		}
		if _, err := insertMessage(ctx, conn, &Message{
			GroupID: groupID, TurnSeq: nil, SenderBotID: "leader",
			SenderName: "القائد", SenderColor: "#1D6BFF", Role: "leader",
			Content: text, CreatedAt: nowMs,
		}); err != nil {
			return err
		}
		if g.TurnMode == "leader_round" {
			if g.Status == "running" && g.CurrentTurnBotID != nil {
				if err := cancelPendingToolCallsForTurnTx(ctx, conn, groupID, *g.CurrentTurnBotID, g.TurnSeq, g.TurnEpoch, nowMs); err != nil {
					return err
				}
			}
			ms, err := s.loadMembersLive(ctx, conn, groupID, nowMs)
			if err != nil {
				return err
			}
			matcher := newMentionMatcher(text)
			channelCalled := matcher.matches("channel")
			var mentioned []Member
			for _, m := range ms {
				if matcher.matches(m.Name) {
					mentioned = append(mentioned, m)
				}
			}
			var chosen []Member
			switch {
			case len(mentioned) > 0 && !channelCalled:
				// Explicit direct @mention overrides cooldown so the admin can intentionally probe a bot.
				chosen = mentioned
			default:
				var healthy []Member
				for _, m := range ms {
					if !inCooldown(m, nowMs) {
						healthy = append(healthy, m)
					}
				}
				var pool []Member
				if len(healthy) > 0 {
					var onlineHealthy []Member
					for _, m := range healthy {
						if isOnline(m, nowMs) {
							onlineHealthy = append(onlineHealthy, m)
						}
					}
					if len(onlineHealthy) > 0 {
						pool = onlineHealthy
					} else {
						pool = healthy
					}
				} else {
					var online []Member
					for _, m := range ms {
						if isOnline(m, nowMs) {
							online = append(online, m)
						}
					}
					if len(online) > 0 {
						pool = online
					} else {
						pool = append([]Member(nil), ms...)
					}
				}
				sort.SliceStable(pool, func(i, j int) bool {
					return smartCandidateBetter(pool[i], pool[j], nowMs, true)
				})
				chosen = pool
				if len(mentioned) > 0 {
					seen := make(map[string]struct{}, len(chosen))
					for _, m := range chosen {
						seen[m.BotID] = struct{}{}
					}
					for _, m := range mentioned {
						if _, ok := seen[m.BotID]; !ok {
							chosen = append(chosen, m)
						}
					}
				}
			}
			ids := make([]string, len(chosen))
			for i, m := range chosen {
				ids[i] = m.BotID
			}
			first, rest := popQueue(ids, ms)
			if first != nil {
				g.Status = "running"
			} else {
				g.Status = "waiting_for_leader"
			}
			g.CurrentTurnBotID = first
			g.TurnQueue = rest
			if first != nil {
				g.TurnEpoch++
			}
			g.TurnStartedAt = nowMs
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) SkipCurrentTurn(ctx context.Context, groupID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if g.Status != "running" {
			return wrapErr(ErrValidation, "Group is not running")
		}
		if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
			"cancelled because the turn was skipped", nowMs); err != nil {
			return err
		}
		if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
			return err
		}
		ms, err := s.loadMembersLive(ctx, conn, groupID, nowMs)
		if err != nil {
			return err
		}
		if g.TurnMode == "parallel" {
			hasReplies, err := hasRoundRepliesTx(ctx, conn, groupID, g.TurnSeq)
			if err != nil {
				return err
			}
			nextSeq := g.TurnSeq
			if hasReplies {
				nextSeq++
			}
			advanceParallelRound(g, ms, nextSeq, nowMs)
			return s.saveGroup(ctx, conn, g)
		}
		advanceAfterSkip(g, ms, nowMs)
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) PauseGroup(ctx context.Context, groupID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		switch g.Status {
		case "running", "waiting_for_leader":
			if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
				"cancelled because the group was paused", nowMs); err != nil {
				return err
			}
			if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
				return err
			}
			g.Status = "paused"
			g.UpdatedAt = nowMs
			// An operator pause (Kill Switch) ends the current run.
			g.endReason = EndReasonHumanStopped
			g.endNote = "paused by the operator"
			return s.saveGroup(ctx, conn, g)
		case "paused":
			return nil
		default:
			return wrapErr(ErrValidation, "Group has "+g.Status)
		}
	})
}

func (s *Store) ResumeGroup(ctx context.Context, groupID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if g.Status != "paused" {
			if g.Status == "completed" || g.Status == "stopped" {
				return wrapErr(ErrValidation, "Group has "+g.Status)
			}
			return nil
		}
		ms, err := s.loadMembersLive(ctx, conn, groupID, nowMs)
		if err != nil {
			return err
		}
		switch g.TurnMode {
		case "auto_round_robin":
			current := g.CurrentTurnBotID
			if !hasMember(ms, current) {
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				current = nextAutoSpeaker(ms, g.CurrentTurnBotID, nowMs)
				g.TurnEpoch++ // resuming into a different speaker is a new assignment
			}
			g.Status = "running"
			g.CurrentTurnBotID = current
			g.TurnQueue = []string{}
			g.TurnStartedAt = nowMs
		case "review":
			current := g.CurrentTurnBotID
			if !hasMember(ms, current) {
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				current = nextReviewSpeaker(ms, g.CurrentTurnBotID)
				g.TurnEpoch++
			}
			g.Status = "running"
			g.CurrentTurnBotID = current
			g.TurnQueue = []string{}
			g.TurnStartedAt = nowMs
		case "parallel":
			active := parallelParticipants(ms)
			filtered := filterQueueByAllowed(g.TurnQueue, active)
			if len(filtered) == 0 {
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				advanceParallelRound(g, ms, g.TurnSeq, nowMs)
				return s.saveGroup(ctx, conn, g)
			}
			g.Status = "running"
			g.TurnQueue = filtered
			syncParallelCurrentTurn(g)
			g.TurnStartedAt = nowMs
		case "leader_round":
			if hasMember(ms, g.CurrentTurnBotID) {
				g.Status = "running"
				g.TurnStartedAt = nowMs
			} else {
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				next, rest := popQueue(g.TurnQueue, ms)
				if next != nil {
					g.Status = "running"
					g.TurnEpoch++
				} else {
					g.Status = "waiting_for_leader"
				}
				g.CurrentTurnBotID = next
				g.TurnQueue = rest
				g.TurnStartedAt = nowMs
			}
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) StopGroup(ctx context.Context, groupID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if g.Status == "completed" || g.Status == "stopped" {
			return nil
		}
		if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
			"cancelled because the group was stopped", nowMs); err != nil {
			return err
		}
		if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
			return err
		}
		g.Status = "stopped"
		g.CurrentTurnBotID = nil
		g.TurnQueue = []string{}
		g.UpdatedAt = nowMs
		g.endReason = EndReasonHumanStopped
		return s.saveGroup(ctx, conn, g)
	})
}

// DeleteGroup permanently deletes a group and all of its dependent records.
// Open managed-agent runs and pending tool calls are cancelled in the same
// transaction before any rows are removed so in-flight work cannot linger.
func (s *Store) DeleteGroup(ctx context.Context, groupID int64) error {
	nowMs := time.Now().UnixMilli()
	if err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		if _, err := loadGroup(ctx, conn, groupID); err != nil {
			return err
		}
		if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
			"cancelled because the group was deleted", nowMs); err != nil {
			return err
		}
		if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
			return err
		}
		// Delete child tables explicitly in dependency order: SQLite schemas for
		// bot_members and messages do not declare ON DELETE CASCADE.
		for _, q := range []string{
			"DELETE FROM turns WHERE group_id = ?",
			"DELETE FROM runs WHERE group_id = ?",
			"DELETE FROM room_usage_records WHERE group_id = ?",
			"DELETE FROM tool_calls WHERE group_id = ?",
			"DELETE FROM agent_runs WHERE group_id = ?",
			"DELETE FROM member_tools WHERE group_id = ?",
			"DELETE FROM managed_agents WHERE group_id = ?",
			"DELETE FROM group_skills WHERE group_id = ?",
			"DELETE FROM group_summaries WHERE group_id = ?",
			"DELETE FROM messages WHERE group_id = ?",
			"DELETE FROM bot_members WHERE group_id = ?",
		} {
			if _, err := conn.ExecContext(ctx, q, groupID); err != nil {
				return err
			}
		}
		res, err := conn.ExecContext(ctx, "DELETE FROM groups WHERE id = ?", groupID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrNotFound
		}
		noteChange(ctx, groupID)
		return nil
	}); err != nil {
		return err
	}
	s.clearGroupPresence(groupID)
	return nil
}

func (s *Store) SetTurnMode(ctx context.Context, groupID int64, mode string, nowMs int64) error {
	if mode != "auto_round_robin" && mode != "leader_round" && mode != "review" && mode != "parallel" {
		return wrapErr(ErrValidation, "unknown turn mode")
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if g.TurnMode == mode {
			return nil
		}
		ms, err := s.loadMembersLive(ctx, conn, groupID, nowMs)
		if err != nil {
			return err
		}
		wasParallel := g.TurnMode == "parallel"
		switch mode {
		case "parallel":
			if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
				"cancelled because turn mode changed to parallel", nowMs); err != nil {
				return err
			}
			if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
				return err
			}
			g.TurnMode = mode
			if g.Status == "running" || g.Status == "waiting_for_leader" {
				advanceParallelRound(g, ms, g.TurnSeq, nowMs)
				return s.saveGroup(ctx, conn, g)
			}
			if g.Status == "paused" {
				g.TurnQueue = parallelParticipants(ms)
				syncParallelCurrentTurn(g)
			} else {
				g.TurnQueue = []string{}
				g.CurrentTurnBotID = nil
			}
		case "leader_round":
			// The current speaker (if any) finishes, then the group waits for the leader.
			if wasParallel {
				if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
					"cancelled because turn mode changed", nowMs); err != nil {
					return err
				}
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				if g.Status == "running" {
					g.Status = "waiting_for_leader"
				}
				g.CurrentTurnBotID = nil
				g.TurnEpoch++
			} else if g.Status == "running" && !hasMember(ms, g.CurrentTurnBotID) {
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				g.Status = "waiting_for_leader"
			}
			g.TurnMode = mode
			g.TurnQueue = []string{}
		case "auto_round_robin", "review":
			switch g.Status {
			case "running":
				current := g.CurrentTurnBotID
				if wasParallel || !hasMember(ms, current) {
					if wasParallel {
						if err := cancelAgentRunsTx(ctx, conn, groupID, "cancelled",
							"cancelled because turn mode changed", nowMs); err != nil {
							return err
						}
					}
					if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
						return err
					}
					if mode == "review" {
						current = nextReviewSpeaker(ms, nil)
					} else {
						current = nextAutoSpeaker(ms, nil, nowMs)
					}
					g.TurnEpoch++
					g.TurnStartedAt = nowMs
				}
				g.TurnMode = mode
				g.CurrentTurnBotID = current
				g.TurnQueue = []string{}
			case "waiting_for_leader":
				if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
					return err
				}
				g.TurnMode = mode
				g.Status = "running"
				if mode == "review" {
					g.CurrentTurnBotID = nextReviewSpeaker(ms, nil)
				} else {
					g.CurrentTurnBotID = nextAutoSpeaker(ms, nil, nowMs)
				}
				g.TurnQueue = []string{}
				g.TurnEpoch++
				g.TurnStartedAt = nowMs
			default:
				g.TurnMode = mode
				g.TurnQueue = []string{}
			}
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) SetMaxTurns(ctx context.Context, groupID int64, maxTurns int64, nowMs int64) error {
	maxTurns, err := validateMaxTurns(maxTurns)
	if err != nil {
		return err
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		prevStatus := g.Status
		g.MaxTurns = maxTurns
		if g.TurnSeq > maxTurns {
			if err := cancelPendingToolCallsTx(ctx, conn, groupID, nowMs); err != nil {
				return err
			}
			g.Status = "completed"
			g.CurrentTurnBotID = nil
			g.TurnQueue = []string{}
			maybeNoteMaxTurnsAlert(ctx, prevStatus, g, nowMs)
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) AddMember(ctx context.Context, groupID int64, in MemberInput, nowMs int64) error {
	token, err := NewAgentToken()
	if err != nil {
		return err
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		ms, err := loadMembers(ctx, conn, groupID, s.key())
		if err != nil {
			return err
		}
		if len(ms) >= 10 {
			return wrapErr(ErrValidation, "A group can have at most 10 members")
		}
		var exists int
		h := HashToken(token)
		if err := conn.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM bot_members WHERE token_hash = ?", h).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			return wrapErr(ErrValidation, "Token collision, please retry")
		}
		highest := 0
		for _, m := range ms {
			if n := botNum(m.BotID); n > highest {
				highest = n
			}
		}
		var highestMsg int64
		if err := conn.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(CAST(substr(sender_bot_id, 5) AS INTEGER)), 0)
			 FROM messages WHERE group_id = ? AND sender_bot_id LIKE 'bot_%'`,
			groupID).Scan(&highestMsg); err != nil {
			return err
		}
		if int(highestMsg) > highest {
			highest = int(highestMsg)
		}
		m := buildMember(groupID, highest+1, in, token)
		if err := insertMember(ctx, conn, &m, token, s.key()); err != nil {
			return err
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

func (s *Store) RemoveMember(ctx context.Context, groupID int64, botID string, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		return s.removeMemberTx(ctx, conn, groupID, botID, nowMs)
	})
}

// removeMemberTx deletes one member and repairs the turn state. It must run
// inside an existing write transaction. A managed agent config cascades away
// through managed_agents' ON DELETE CASCADE foreign key, so a config can never
// outlive its member.
func (s *Store) removeMemberTx(ctx context.Context, conn sqlExecutor, groupID int64, botID string, nowMs int64) error {
	g, err := loadGroup(ctx, conn, groupID)
	if err != nil {
		return err
	}
	ms, err := s.loadMembersLive(ctx, conn, groupID, nowMs)
	if err != nil {
		return err
	}
	if len(ms) <= 2 {
		return wrapErr(ErrValidation, "A group needs at least 2 members")
	}
	var target *Member
	for i := range ms {
		if ms[i].BotID == botID {
			target = &ms[i]
			break
		}
	}
	if target == nil {
		return wrapErr(ErrNotFound, "Member not found")
	}
	if _, err := conn.ExecContext(ctx,
		"DELETE FROM bot_members WHERE group_id = ? AND bot_id = ?", groupID, botID); err != nil {
		return err
	}
	var remaining []Member
	for _, m := range ms {
		if m.BotID != botID {
			remaining = append(remaining, m)
		}
	}
	var queue []string
	for _, b := range g.TurnQueue {
		if b != botID {
			queue = append(queue, b)
		}
	}
	if queue == nil {
		queue = []string{}
	}
	if err := cancelPendingToolCallsForBotTx(ctx, conn, groupID, botID, nowMs); err != nil {
		return err
	}
	if g.TurnMode == "parallel" {
		g.TurnQueue = queue
		if g.Status == "running" {
			if len(queue) == 0 {
				advanceParallelRound(g, remaining, g.TurnSeq+1, nowMs)
				return s.saveGroup(ctx, conn, g)
			}
			syncParallelCurrentTurn(g)
		} else {
			syncParallelCurrentTurn(g)
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	}
	heldTurn := g.CurrentTurnBotID != nil && *g.CurrentTurnBotID == botID
	if !heldTurn {
		g.TurnQueue = queue
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	}
	switch g.TurnMode {
	case "auto_round_robin":
		g.CurrentTurnBotID = nextAutoSpeaker(remaining, &botID, nowMs)
		g.TurnQueue = []string{}
		g.TurnEpoch++
		g.TurnStartedAt = nowMs
	case "review":
		g.CurrentTurnBotID = nextReviewSpeaker(remaining, &botID)
		g.TurnQueue = []string{}
		g.TurnEpoch++
		g.TurnStartedAt = nowMs
	case "leader_round":
		next, rest := popQueue(queue, remaining)
		if next != nil {
			g.TurnEpoch++
		}
		if g.Status == "running" {
			if next != nil {
				g.Status = "running"
			} else {
				g.Status = "waiting_for_leader"
			}
		}
		g.CurrentTurnBotID = next
		g.TurnQueue = rest
		g.TurnStartedAt = nowMs
	}
	g.UpdatedAt = nowMs
	return s.saveGroup(ctx, conn, g)
}

// RotateToken issues a fresh 128-bit agent token for one member and returns it.
func (s *Store) RotateToken(ctx context.Context, groupID int64, botID string, nowMs int64) (string, error) {
	token, err := NewAgentToken()
	if err != nil {
		return "", err
	}
	h := HashToken(token)
	enc, err := EncryptToken(s.key(), token, MemberAAD(groupID, botID))
	if err != nil {
		return "", err
	}
	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if g.Status == "completed" || g.Status == "stopped" {
			return wrapErr(ErrValidation, "Cannot rotate token on a "+g.Status+" group")
		}
		var managedCount int
		if err := conn.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM managed_agents WHERE group_id = ? AND bot_id = ?",
			groupID, botID,
		).Scan(&managedCount); err != nil {
			return err
		}
		if managedCount > 0 {
			return wrapErr(ErrValidation, "Cannot rotate token for a managed agent")
		}
		res, err := conn.ExecContext(ctx,
			"UPDATE bot_members SET token_hash = ?, token_enc = ? WHERE group_id = ? AND bot_id = ?",
			h, enc, groupID, botID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return wrapErr(ErrNotFound, "Member not found")
		}
		if _, err = conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SetMemberRolePrompt updates a member's optional role_prompt so it takes
// effect immediately on the member's next turn without restarting the group.
func (s *Store) SetMemberRolePrompt(ctx context.Context, groupID int64, botID, rawPrompt string, nowMs int64) error {
	clean := sanitizeRolePrompt(rawPrompt)
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		if _, err := loadGroup(ctx, conn, groupID); err != nil {
			return err
		}
		res, err := conn.ExecContext(ctx,
			"UPDATE bot_members SET role_prompt = ? WHERE group_id = ? AND bot_id = ?",
			clean, groupID, botID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return wrapErr(ErrNotFound, "Member not found")
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		return nil
	})
}

// ---------------------------------------------------------------------------
// Public room
// ---------------------------------------------------------------------------

// GetRoomState is a read-only poll in the common case. Presence is queued
// for the background flusher and unknown tokens never touch the writer.
func (s *Store) GetRoomState(ctx context.Context, token string, nowMs int64) (*RoomState, error) {
	m, err := loadMemberByToken(ctx, s.readExec(), token, s.key())
	if err != nil || m == nil {
		return nil, err // unknown token -> nil state, like Motoko
	}
	s.touchPresence(*m, nowMs)
	g, err := loadGroup(ctx, s.readExec(), m.GroupID)
	if err != nil {
		return nil, err
	}
	ms, err := loadMembersLite(ctx, s.readExec(), m.GroupID)
	if err != nil {
		return nil, err
	}
	if mockDue(g, ms, nowMs) {
		if err := s.ProcessDueMock(ctx, m.GroupID, nowMs); err != nil {
			return nil, err
		}
		if g, err = loadGroup(ctx, s.readExec(), m.GroupID); err != nil {
			return nil, err
		}
		if ms, err = loadMembersLite(ctx, s.readExec(), m.GroupID); err != nil {
			return nil, err
		}
	}
	online := s.onlinePresence(m.GroupID, nowMs)
	var onlineNames []string
	for _, x := range ms {
		if isOnline(x, nowMs) || online[x.BotID] {
			onlineNames = append(onlineNames, x.Name)
		}
	}
	if onlineNames == nil {
		onlineNames = []string{}
	}
	// Last 15 visible to this bot, oldest first.
	msgs, err := loadVisibleMessagesPageForBot(ctx, s.readExec(), g, m.BotID, 15)
	if err != nil {
		return nil, err
	}
	notes, err := loadSharedNotes(ctx, s.readExec(), m.GroupID, 50)
	if err != nil {
		return nil, err
	}
	// A bot never sees its own note twice: shared notes are for peers.
	filtered := notes[:0]
	for _, n := range notes {
		if n.BotID != m.BotID {
			filtered = append(filtered, n)
		}
	}
	notes = filtered
	if notes == nil {
		notes = []SharedNote{}
	}
	peerContext := buildPeerContext(msgs, ms, g, m.BotID, nowMs)
	yourTurn := botHoldsTurn(g, m.BotID)
	memberTools, err := s.GetToolsForMember(ctx, m.GroupID, m.BotID)
	if err != nil {
		return nil, err
	}
	rawSkills, err := loadGroupSkills(ctx, s.readExec(), m.GroupID)
	if err != nil {
		return nil, err
	}
	var roomSkills []RoomSkill
	if len(rawSkills) > 0 {
		roomSkills = make([]RoomSkill, len(rawSkills))
		for i, sk := range rawSkills {
			roomSkills[i] = RoomSkill{Name: sk.Name, Content: sk.Content}
		}
	}
	rawSummaries, err := loadGroupSummaries(ctx, s.readExec(), m.GroupID)
	if err != nil {
		return nil, err
	}
	var roomSummaries []GroupSummaryEntry
	if len(rawSummaries) > 0 {
		roomSummaries = make([]GroupSummaryEntry, len(rawSummaries))
		for i, sm := range rawSummaries {
			roomSummaries[i] = GroupSummaryEntry{
				SummarySeq: sm.SummarySeq,
				TurnSeq:    sm.TurnSeq,
				Content:    sm.Content,
				CreatedAt:  sm.CreatedAt,
			}
		}
	}
	return &RoomState{
		Status: g.Status, BotID: m.BotID, BotName: m.Name, RoleTitle: m.RoleTitle,
		RolePrompt: m.RolePrompt, GroupName: g.Name, TurnMode: g.TurnMode,
		OnlineNames: onlineNames, TurnSeq: g.TurnSeq, MaxTurns: g.MaxTurns,
		Topic: g.Topic, SharedContext: g.SharedContext, Skills: roomSkills,
		Summaries: roomSummaries, SharedNotes: notes, PeerContext: peerContext,
		IsYourTurn: yourTurn, Messages: msgs, Tools: memberTools,
	}, nil
}

// SetSharedContext updates the group's shared context after enforcing
// MaxSharedContextRunes (returning ErrValidation on overflow).
func (s *Store) SetSharedContext(ctx context.Context, groupID int64, raw string, nowMs int64) error {
	clean, err := validateRuneBound(raw, "sharedContext", MaxSharedContextRunes, false)
	if err != nil {
		return err
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		if _, err := loadGroup(ctx, conn, groupID); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET shared_context = ?, updated_at = ? WHERE id = ?",
			clean, nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		return nil
	})
}

// UpsertGroupSkill attaches a shared skill (or updates an existing skill with
// the same name) while enforcing name/content length and MaxGroupSkills caps.
func (s *Store) UpsertGroupSkill(ctx context.Context, groupID int64, rawName, rawContent string, nowMs int64) (*GroupSkill, error) {
	name, err := validateRuneBound(rawName, "skill name", MaxSkillNameRunes, true)
	if err != nil {
		return nil, err
	}
	content, err := validateRuneBound(rawContent, "skill content", MaxSkillContentRunes, true)
	if err != nil {
		return nil, err
	}
	var out *GroupSkill
	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		if _, err := loadGroup(ctx, conn, groupID); err != nil {
			return err
		}
		var existingID int64
		var createdAt int64
		err := conn.QueryRowContext(ctx,
			"SELECT id, created_at FROM group_skills WHERE group_id = ? AND name = ?",
			groupID, name).Scan(&existingID, &createdAt)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == sql.ErrNoRows {
			var count int
			if err := conn.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM group_skills WHERE group_id = ?", groupID).Scan(&count); err != nil {
				return err
			}
			if count >= MaxGroupSkills {
				return wrapErr(ErrValidation, "Group can have at most 10 shared skills")
			}
			var id int64
			if err := conn.QueryRowContext(ctx,
				`INSERT INTO group_skills (group_id, name, content, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?) RETURNING id`,
				groupID, name, content, nowMs, nowMs).Scan(&id); err != nil {
				return err
			}
			out = &GroupSkill{
				ID: id, GroupID: groupID, Name: name, Content: content,
				CreatedAt: nowMs, UpdatedAt: nowMs,
			}
		} else {
			if _, err := conn.ExecContext(ctx,
				"UPDATE group_skills SET content = ?, updated_at = ? WHERE id = ?",
				content, nowMs, existingID); err != nil {
				return err
			}
			out = &GroupSkill{
				ID: existingID, GroupID: groupID, Name: name, Content: content,
				CreatedAt: createdAt, UpdatedAt: nowMs,
			}
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteGroupSkill detaches one shared skill by id.
func (s *Store) DeleteGroupSkill(ctx context.Context, groupID, skillID, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		if _, err := loadGroup(ctx, conn, groupID); err != nil {
			return err
		}
		res, err := conn.ExecContext(ctx,
			"DELETE FROM group_skills WHERE group_id = ? AND id = ?", groupID, skillID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return wrapErr(ErrNotFound, "Skill not found")
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		return nil
	})
}

// ApproveRoundSummary appends a numbered approved round summary to the group
// log so subsequent bot turns and managed runs build on approved decisions.
func (s *Store) ApproveRoundSummary(ctx context.Context, groupID int64, rawContent string, turnSeq *int64, nowMs int64) (*GroupSummaryEntry, error) {
	content, err := validateRuneBound(rawContent, "summary", MaxSummaryRunes, true)
	if err != nil {
		return nil, err
	}
	var entry *GroupSummaryEntry
	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		seqTurn := g.TurnSeq
		if turnSeq != nil && *turnSeq >= 1 {
			seqTurn = *turnSeq
		}
		if seqTurn > g.MaxTurns && g.MaxTurns > 0 {
			seqTurn = g.MaxTurns
		}
		var maxSeq int64
		if err := conn.QueryRowContext(ctx,
			"SELECT COALESCE(MAX(summary_seq), 0) FROM group_summaries WHERE group_id = ?",
			groupID).Scan(&maxSeq); err != nil {
			return err
		}
		nextSeq := maxSeq + 1
		var id int64
		if err := conn.QueryRowContext(ctx,
			`INSERT INTO group_summaries (group_id, summary_seq, turn_seq, content, created_at)
			 VALUES (?, ?, ?, ?, ?) RETURNING id`,
			groupID, nextSeq, seqTurn, content, nowMs).Scan(&id); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, groupID); err != nil {
			return err
		}
		noteChange(ctx, groupID)
		entry = &GroupSummaryEntry{
			ID: id, GroupID: groupID, SummarySeq: nextSeq,
			TurnSeq: seqTurn, Content: content, CreatedAt: nowMs,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entry, nil
}

// Upper bounds for the usage a bot may report with one reply. They keep the
// per-group sums far from int64 overflow (a single reply can add at most these
// amounts) while staying well above any real model call.
const (
	MaxReplyUsageTokens     = int64(1_000_000_000)
	MaxReplyUsageCostMicros = int64(1_000_000_000_000) // 1,000,000 currency units
)

// ValidateReplyUsage normalizes and validates optional tokens and cost usage
// submitted by a bot on /api/room/{token}/reply.
func ValidateReplyUsage(in ReplyUsageInput) (*UsageTokens, *UsageCost, error) {
	var tokens *UsageTokens
	if in.Tokens != nil {
		t := *in.Tokens
		for _, v := range []*int64{t.PromptTokens, t.CompletionTokens, t.TotalTokens} {
			if v != nil && *v < 0 {
				return nil, nil, wrapErr(ErrValidation, "token usage values cannot be negative")
			}
			if v != nil && *v > MaxReplyUsageTokens {
				return nil, nil, wrapErr(ErrValidation, "token usage values exceed the allowed maximum per reply")
			}
		}
		if t.TotalTokens == nil && t.PromptTokens != nil && t.CompletionTokens != nil {
			sum := *t.PromptTokens + *t.CompletionTokens
			t.TotalTokens = &sum
		}
		if t.PromptTokens != nil || t.CompletionTokens != nil || t.TotalTokens != nil {
			tokens = &t
		}
	}
	var cost *UsageCost
	if in.Cost != nil {
		c := *in.Cost
		for _, v := range []*int64{c.CostMicros, c.EstCostMicros} {
			if v != nil && *v < 0 {
				return nil, nil, wrapErr(ErrValidation, "cost usage values cannot be negative")
			}
			if v != nil && *v > MaxReplyUsageCostMicros {
				return nil, nil, wrapErr(ErrValidation, "cost usage values exceed the allowed maximum per reply")
			}
		}
		if c.Currency != nil {
			cur := strings.TrimSpace(Sanitize(*c.Currency))
			if cur == "" || len(cur) > 16 {
				return nil, nil, wrapErr(ErrValidation, "cost currency must be 1..16 characters")
			}
			c.Currency = &cur
		}
		if c.CostBasis != nil {
			basis := strings.TrimSpace(*c.CostBasis)
			switch basis {
			case "none", "estimate", "usage":
				c.CostBasis = &basis
			default:
				return nil, nil, wrapErr(ErrValidation, "costBasis must be none, estimate, or usage")
			}
		}
		if c.CostMicros != nil || c.EstCostMicros != nil || c.Currency != nil || c.CostBasis != nil || c.CostConfirmed != nil {
			cost = &c
		}
	}
	return tokens, cost, nil
}

func recordRoomUsageTx(ctx context.Context, conn sqlExecutor, groupID int64, botID string, turnSeq int64, tokens *UsageTokens, cost *UsageCost, nowMs int64) error {
	if tokens == nil && cost == nil {
		return nil
	}
	var promptTokens, completionTokens, totalTokens *int64
	if tokens != nil {
		promptTokens = tokens.PromptTokens
		completionTokens = tokens.CompletionTokens
		totalTokens = tokens.TotalTokens
	}
	var costMicros, estCostMicros *int64
	var currency, costBasis string
	var costConfirmed int
	if cost != nil {
		costMicros = cost.CostMicros
		estCostMicros = cost.EstCostMicros
		if cost.Currency != nil {
			currency = *cost.Currency
		}
		if cost.CostBasis != nil {
			costBasis = *cost.CostBasis
		}
		if cost.CostConfirmed != nil && *cost.CostConfirmed {
			costConfirmed = 1
		}
	}
	_, err := conn.ExecContext(ctx, `
		INSERT INTO room_usage_records
		  (group_id, bot_id, turn_seq, prompt_tokens, completion_tokens, total_tokens,
		   cost_micros, est_cost_micros, currency, cost_basis, cost_confirmed, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		groupID, botID, turnSeq, promptTokens, completionTokens, totalTokens,
		costMicros, estCostMicros, currency, costBasis, costConfirmed, nowMs)
	return err
}

func loadUsageRows(ctx context.Context, q querier, whereClause string, args ...any) (map[int64]*UsageSummary, map[string]*UsageSummary, error) {
	query := `
		SELECT group_id, bot_id, prompt_tokens, completion_tokens, total_tokens,
		       cost_micros, est_cost_micros, currency, cost_confirmed
		FROM room_usage_records ` + whereClause
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byGroup := map[int64]*UsageSummary{}
	byGroupBot := map[string]*UsageSummary{}
	accumulate := func(dst *UsageSummary, prompt, comp, total, costM, estM sql.NullInt64, currency string, confirmed int) {
		dst.ReportedTurns++
		hasTokens := prompt.Valid || comp.Valid || total.Valid
		if hasTokens {
			dst.HasTokenUsage = true
			if prompt.Valid {
				dst.PromptTokens += prompt.Int64
			}
			if comp.Valid {
				dst.CompletionTokens += comp.Int64
			}
			if total.Valid {
				dst.TotalTokens += total.Int64
			} else {
				dst.TotalTokens += prompt.Int64 + comp.Int64
			}
		}
		if costM.Valid || estM.Valid {
			dst.HasCostUsage = true
			if costM.Valid {
				dst.CostMicros += costM.Int64
				if confirmed != 0 {
					dst.ConfirmedCostMicros += costM.Int64
				}
			} else if estM.Valid {
				dst.CostMicros += estM.Int64
			}
			if estM.Valid {
				dst.EstCostMicros += estM.Int64
			} else if costM.Valid && confirmed == 0 {
				dst.EstCostMicros += costM.Int64
			}
			if currency != "" {
				if dst.Currency == "" {
					dst.Currency = currency
				} else if dst.Currency != currency {
					dst.Currency = "MULTI"
				}
			}
		}
	}
	for rows.Next() {
		var groupID int64
		var botID, currency string
		var prompt, comp, total, costM, estM sql.NullInt64
		var confirmed int
		if err := rows.Scan(&groupID, &botID, &prompt, &comp, &total, &costM, &estM, &currency, &confirmed); err != nil {
			return nil, nil, err
		}
		gs := byGroup[groupID]
		if gs == nil {
			gs = &UsageSummary{}
			byGroup[groupID] = gs
		}
		accumulate(gs, prompt, comp, total, costM, estM, currency, confirmed)
		key := strconv.FormatInt(groupID, 10) + ":" + botID
		bs := byGroupBot[key]
		if bs == nil {
			bs = &UsageSummary{}
			byGroupBot[key] = bs
		}
		accumulate(bs, prompt, comp, total, costM, estM, currency, confirmed)
	}
	return byGroup, byGroupBot, rows.Err()
}

func loadGroupUsageSummaries(ctx context.Context, q querier, groupID int64) (*UsageSummary, map[string]*UsageSummary, error) {
	byGroup, byGroupBot, err := loadUsageRows(ctx, q, "WHERE group_id = ?", groupID)
	if err != nil {
		return nil, nil, err
	}
	prefix := strconv.FormatInt(groupID, 10) + ":"
	byBot := make(map[string]*UsageSummary, len(byGroupBot))
	for k, v := range byGroupBot {
		if strings.HasPrefix(k, prefix) {
			byBot[strings.TrimPrefix(k, prefix)] = v
		}
	}
	return byGroup[groupID], byBot, nil
}

// GetGroupHealth returns per-member health telemetry and aggregated token/cost
// usage for a group without exposing any agent tokens or conversation content.
func (s *Store) GetGroupHealth(ctx context.Context, groupID, nowMs int64) (*GroupHealthReport, error) {
	g, err := loadGroup(ctx, s.readExec(), groupID)
	if err != nil {
		return nil, err
	}
	ms, err := loadMembersLite(ctx, s.readExec(), groupID)
	if err != nil {
		return nil, err
	}
	s.markPresenceOnline(groupID, ms, nowMs)
	groupUsage, botUsage, err := loadGroupUsageSummaries(ctx, s.readExec(), groupID)
	if err != nil {
		return nil, err
	}
	views := make([]MemberHealthView, len(ms))
	for i, raw := range ms {
		m := raw.withOnline(nowMs)
		views[i] = MemberHealthView{
			BotID:               m.BotID,
			Name:                m.Name,
			RoleTitle:           m.RoleTitle,
			AccentColor:         m.AccentColor,
			IsMock:              m.IsMock,
			IsManaged:           m.IsManaged,
			Online:              m.Online,
			HealthStatus:        deriveMemberHealthStatus(m, nowMs),
			ResponseCount:       m.ResponseCount,
			SkipCount:           m.SkipCount,
			ConsecutiveFailures: m.ConsecutiveFailures,
			LastLatencyMs:       m.LastLatencyMs,
			AvgLatencyMs:        m.AvgLatencyMs,
			P95LatencyMs:        m.P95LatencyMs,
			LastActivityAt:      m.LastActivityAt,
			CooldownUntil:       m.CooldownUntil,
			CooldownReason:      m.CooldownReason,
			Usage:               botUsage[m.BotID],
		}
	}
	return &GroupHealthReport{
		GroupID:     g.ID,
		GroupName:   g.Name,
		GroupStatus: g.Status,
		GeneratedAt: nowMs,
		Members:     views,
		Usage:       groupUsage,
	}, nil
}

// CollectPrometheusMetrics gathers aggregate group and per-bot health/usage
// gauges and counters using non-sensitive identifiers only.
func (s *Store) CollectPrometheusMetrics(ctx context.Context, nowMs int64) (*PrometheusMetricsSnapshot, error) {
	snap := &PrometheusMetricsSnapshot{
		GroupsByStatus: map[string]int64{
			"running":            0,
			"waiting_for_leader": 0,
			"paused":             0,
			"completed":          0,
			"stopped":            0,
		},
	}
	rows, err := s.readExec().QueryContext(ctx, "SELECT id, status, turn_seq FROM groups ORDER BY id")
	if err != nil {
		return nil, err
	}
	var groupIDs []int64
	for rows.Next() {
		var gid, turnSeq int64
		var status string
		if err := rows.Scan(&gid, &status, &turnSeq); err != nil {
			rows.Close()
			return nil, err
		}
		snap.GroupsByStatus[status]++
		snap.TurnsTotal += turnSeq
		groupIDs = append(groupIDs, gid)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	_, byGroupBot, err := loadUsageRows(ctx, s.readExec(), "")
	if err != nil {
		return nil, err
	}

	for _, gid := range groupIDs {
		ms, err := loadMembersLite(ctx, s.readExec(), gid)
		if err != nil {
			return nil, err
		}
		s.markPresenceOnline(gid, ms, nowMs)
		for _, raw := range ms {
			m := raw.withOnline(nowMs)
			kind := "real"
			if m.IsMock {
				kind = "mock"
			} else if m.IsManaged {
				kind = "managed"
			}
			var usage UsageSummary
			if u := byGroupBot[strconv.FormatInt(gid, 10)+":"+m.BotID]; u != nil {
				usage = *u
			}
			snap.Bots = append(snap.Bots, PrometheusBotSnapshot{
				GroupID:             gid,
				BotID:               m.BotID,
				Kind:                kind,
				HealthStatus:        deriveMemberHealthStatus(m, nowMs),
				Online:              m.Online,
				InCooldown:          m.CooldownUntil > nowMs,
				ResponseCount:       m.ResponseCount,
				SkipCount:           m.SkipCount,
				ConsecutiveFailures: m.ConsecutiveFailures,
				LastLatencyMs:       m.LastLatencyMs,
				AvgLatencyMs:        m.AvgLatencyMs,
				P95LatencyMs:        m.P95LatencyMs,
				LastActivityAt:      m.LastActivityAt,
				Usage:               usage,
			})
		}
	}
	return snap, nil
}

// SubmitBotReply is the atomic turnSeq deduplication entry point: stale,
// duplicate, wrong-turn, non-running or mock submits return accepted=false
// with HTTP 200 semantics (no error), exactly like Motoko.
func (s *Store) SubmitBotReply(ctx context.Context, token string, expectedTurnSeq int64, rawContent string, nowMs int64) (bool, error) {
	accepted, _, _, err := s.SubmitBotReplyWithUsage(ctx, token, expectedTurnSeq, rawContent, ReplyUsageInput{}, nowMs)
	return accepted, err
}

// ReplyInput carries an optional additive envelope with a bot reply.
type ReplyInput struct {
	ExpectedTurnSeq int64
	Content         string
	Intent          string
	ReplyToID       int64
}

// SubmitBotReplyWithUsage atomically validates and records a bot reply along
// with optional token/cost metadata when accepted.
func (s *Store) SubmitBotReplyWithUsage(ctx context.Context, token string, expectedTurnSeq int64, rawContent string, rawUsage ReplyUsageInput, nowMs int64) (bool, *UsageTokens, *UsageCost, error) {
	return s.SubmitBotReplyWithEnvelope(ctx, token,
		ReplyInput{ExpectedTurnSeq: expectedTurnSeq, Content: rawContent}, rawUsage, nowMs)
}

// SubmitBotReplyWithEnvelope accepts the optional envelope fields (intent,
// replyToId) in addition to the plain reply. AddressedTo is always derived on
// the server from @mentions, and a trailing HANDOFF:/QUESTION: line is parsed
// and stripped before storage.
func (s *Store) SubmitBotReplyWithEnvelope(ctx context.Context, token string, in ReplyInput, rawUsage ReplyUsageInput, nowMs int64) (bool, *UsageTokens, *UsageCost, error) {
	tokens, cost, err := ValidateReplyUsage(rawUsage)
	if err != nil {
		return false, nil, nil, err
	}
	accepted := false
	var pendingTurn *Turn
	err = s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		m, err := loadMemberByToken(ctx, conn, token, s.key())
		if err != nil || m == nil {
			return err
		}
		h := HashToken(token)
		_, _ = conn.ExecContext(ctx,
			"UPDATE bot_members SET last_seen_at = ? WHERE token_hash = ?", nowMs, h)
		g, err := loadGroup(ctx, conn, m.GroupID)
		if err != nil {
			return err
		}
		if m.IsMock || g.Status != "running" {
			return nil
		}
		if !botHoldsTurn(g, m.BotID) {
			return nil
		}
		if g.TurnSeq != in.ExpectedTurnSeq {
			return nil
		}
		directiveIntent, directiveTarget, stripped := stripEnvelopeDirective(in.Content)
		content := Sanitize(stripped)
		if content == "" {
			// Never lose a reply whose whole body was the directive line.
			content = Sanitize(in.Content)
		}
		if content == "" {
			return nil
		}
		intent := NormalizeIntent(in.Intent)
		if directiveIntent != "" {
			intent = directiveIntent
		}
		envelopeMembers, err := s.loadMembersLive(ctx, conn, m.GroupID, nowMs)
		if err != nil {
			return err
		}
		addressed := deriveAddressedTo(content, envelopeMembers, m.BotID)
		if directiveTarget != "" {
			if target := resolveMemberTarget(directiveTarget, envelopeMembers, m.BotID); target != nil {
				// Prepend the directed target without duplicating it.
				filtered := make([]string, 0, len(addressed))
				for _, id := range addressed {
					if id != target.BotID {
						filtered = append(filtered, id)
					}
				}
				addressed = append([]string{target.BotID}, filtered...)
			}
		}
		replyTo := lookupReplyTarget(ctx, conn, m.GroupID, in.ReplyToID)
		seq := g.TurnSeq
		if _, err := insertMessage(ctx, conn, &Message{
			GroupID: m.GroupID, TurnSeq: &seq, SenderBotID: m.BotID,
			SenderName: m.Name, SenderColor: m.AccentColor, Role: "bot",
			Content: content, Intent: intent, ReplyToID: replyTo,
			AddressedTo: addressed, CreatedAt: nowMs,
		}); err != nil {
			return err
		}
		if err := recordMemberSuccessTx(ctx, conn, m.GroupID, m.BotID, g.TurnStartedAt, nowMs); err != nil {
			return err
		}
		if err := recordRoomUsageTx(ctx, conn, m.GroupID, m.BotID, seq, tokens, cost, nowMs); err != nil {
			return err
		}
		ms, err := s.loadMembersLive(ctx, conn, m.GroupID, nowMs)
		if err != nil {
			return err
		}
		turn, runCost, err := s.applyRunUsageTx(ctx, conn, g, m.BotID, "", "", content,
			nowMs-g.TurnStartedAt, 0, false, tokens, cost, nowMs)
		if err != nil {
			return err
		}
		stopped, err := s.applyBudgetStopTx(ctx, conn, g, runCost, nowMs)
		if err != nil {
			return err
		}
		isPass := intent == "pass" || strings.EqualFold(strings.TrimSpace(content), "PASS")
		if !stopped && !isPass {
			if runID, _ := activeRunIDTx(ctx, conn, g.ID); runID > 0 {
				var cnt int64
				_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT repetition_score FROM turns WHERE run_id = ? ORDER BY seq DESC LIMIT 3) t WHERE repetition_score >= 0.8`, runID).Scan(&cnt)
				if cnt >= 3 {
					g.endReason = EndReasonNoProgress
					g.endNote = "repeated content"
					stopped = true
				}
			}
		}
		if !stopped {
			if err := advanceGroupAfterBotReplyTx(ctx, conn, g, ms, m.BotID, content,
				replyEnvelope{Intent: intent, ReplyToID: replyTo, AddressedTo: addressed}, nowMs); err != nil {
				return err
			}
		}
		pendingTurn = turn
		if err := s.saveGroup(ctx, conn, g); err != nil {
			return err
		}
		accepted = true
		return nil
	})
	if err != nil || !accepted {
		return false, nil, nil, err
	}
	// Outside the transaction: recording a turn never blocks a reply.
	if pendingTurn != nil {
		s.enqueueTurn(*pendingTurn)
		s.rememberTurn(pendingTurn.RunID, pendingTurn.Output)
	}
	return true, tokens, cost, nil
}

// applyBudgetStopTx ends the run as soon as its cumulative cost reaches the
// group ceiling. A group without a ceiling (0) is never stopped here, and no
// member is ever blocked because of an unpriced reply.
func (s *Store) applyBudgetStopTx(ctx context.Context, conn runQuerier, g *Group, runCostMicros, nowMs int64) (bool, error) {
	if g == nil || g.BudgetMicros <= 0 || runCostMicros < g.BudgetMicros {
		return false, nil
	}
	g.Status = "stopped"
	g.CurrentTurnBotID = nil
	g.TurnQueue = []string{}
	g.UpdatedAt = nowMs
	g.endReason = EndReasonBudgetExceeded
	g.endNote = "the run reached the group cost ceiling"
	if _, err := insertMessage(ctx, conn, &Message{
		GroupID: g.ID, TurnSeq: nil, SenderBotID: "system",
		SenderName: "النظام", SenderColor: "#6B7280", Role: "bot",
		Content: "إيقاف تلقائي: بلغت كلفة التشغيل سقف الميزانية المحدد للمجموعة.", CreatedAt: nowMs,
	}); err != nil {
		return false, err
	}
	return true, nil
}
