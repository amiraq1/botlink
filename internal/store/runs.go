package store

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

// runQuerier is the narrow writer shape the ledger needs. sqlExecutor, *sql.DB
// and *sql.Conn all satisfy it.
type runQuerier interface {
	querier
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// This file adds the run/turn ledger on top of the existing group engine.
// A run is one continuous execution of a group; a turn is one member reply
// inside that run. Nothing here is on the SSE hot path: turn rows travel
// through a bounded in-memory buffer and a single background writer.

// Explicit end reasons for a closed run.
const (
	EndReasonMaxRounds         = "max_rounds"
	EndReasonConsensus         = "consensus"
	EndReasonJudgeConfidence   = "judge_confidence"
	EndReasonModeratorDecision = "moderator_decision"
	EndReasonAllTimeouts       = "all_timeouts"
	EndReasonHumanStopped      = "human_stopped"
	EndReasonNoProgress        = "no_progress"
	EndReasonBudgetExceeded    = "budget_exceeded"
)

// Run status values.
const (
	RunStatusActive = "active"
	RunStatusEnded  = "ended"
)

const (
	turnBufferSize       = 256
	turnFlushBatch       = 32
	turnFlushInterval    = 250 * time.Millisecond
	turnHistoryPerRun    = 32
	turnRepetitionN      = 3
	DefaultRunListLimit  = 50
	maxRunListLimit      = 200
	DefaultTurnListLimit = 200
)

// IsValidEndReason reports whether reason is one of the explicit end reasons.
func IsValidEndReason(reason string) bool {
	switch reason {
	case EndReasonMaxRounds, EndReasonConsensus, EndReasonJudgeConfidence,
		EndReasonModeratorDecision, EndReasonAllTimeouts, EndReasonHumanStopped,
		EndReasonNoProgress, EndReasonBudgetExceeded:
		return true
	}
	return false
}

// Run is one execution segment of a group.
type Run struct {
	ID           int64  `json:"id"`
	GroupID      int64  `json:"groupId"`
	Status       string `json:"status"`
	EndReason    string `json:"endReason,omitempty"`
	EndNote      string `json:"endNote,omitempty"`
	TokensTotal  int64  `json:"tokensTotal,omitempty"`
	CostMicros   int64  `json:"costMicros,omitempty"`
	BudgetMicros int64  `json:"budgetMicros,omitempty"`
	PolicyID     *int64 `json:"policyId,omitempty"`
	VerdictJSON  string `json:"verdictJson,omitempty"`
	StartedAt    int64  `json:"startedAt"`
	EndedAt      int64  `json:"endedAt,omitempty"`
}

// Policy is a conversation policy that drives speaker strategy, end rules and
// an optional judge rubric.
type Policy struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	SpeakerStrategy string `json:"speakerStrategy"`
	MaxRounds       int64  `json:"maxRounds"`
	BudgetMicros    int64  `json:"budgetMicros,omitempty"`
	EndRulesJSON    string `json:"endRulesJson,omitempty"`
	JudgeRubricJSON string `json:"judgeRubricJson,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
}

// Turn is one recorded member turn inside a run.
type Turn struct {
	ID              int64   `json:"id"`
	RunID           int64   `json:"runId"`
	GroupID         int64   `json:"groupId"`
	MemberID        string  `json:"memberId"`
	Seq             int64   `json:"seq"`
	Model           string  `json:"model,omitempty"`
	PromptSnapshot  string  `json:"promptSnapshot,omitempty"`
	Output          string  `json:"output,omitempty"`
	TokensIn        int64   `json:"tokensIn,omitempty"`
	TokensOut       int64   `json:"tokensOut,omitempty"`
	LatencyMs       int64   `json:"latencyMs,omitempty"`
	CostMicros      int64   `json:"costMicros,omitempty"`
	Timeout         bool    `json:"timeout,omitempty"`
	Retries         int64   `json:"retries,omitempty"`
	RepetitionScore float64 `json:"repetitionScore,omitempty"`
	CreatedAt       int64   `json:"createdAt"`
}

// RunSummary is the small per-run aggregate used by the admin dashboard.
type RunSummary struct {
	Runs          int     `json:"runs"`
	EndedRuns     int     `json:"endedRuns"`
	MissingReason int     `json:"missingReason"`
	CostMicros    int64   `json:"costMicros"`
	AvgCostMicros int64   `json:"avgCostMicros"`
	P95CostMicros int64   `json:"p95CostMicros"`
	TimeoutRate   float64 `json:"timeoutRate"`
	AvgRepetition float64 `json:"avgRepetition"`
	BudgetStops   int     `json:"budgetStops"`
}

// startTurnWriter starts the single background writer for turn rows.
func (s *Store) startTurnWriter() {
	s.turnsCh = make(chan Turn, turnBufferSize)
	s.turnsFlushCh = make(chan chan struct{})
	s.turnHist = map[int64][]string{}
	s.turnsWG.Add(1)
	go s.turnWriterLoop()
}

// stopTurnWriter flushes every buffered turn row and stops the writer.
//
// Close can run while a managed reply is still in flight, so the close takes
// turnsMu for writing: every sender that already holds the read lock finishes
// its send first, and senders that arrive later see turnsClosed.
func (s *Store) stopTurnWriter() {
	if s.turnsCh == nil {
		return
	}
	s.FlushTurns(context.Background())
	s.turnsMu.Lock()
	s.turnsClosed = true
	close(s.turnsCh)
	s.turnsMu.Unlock()
	s.turnsWG.Wait()
}

// enqueueTurn hands one turn to the writer without ever blocking the caller.
func (s *Store) enqueueTurn(t Turn) {
	if s.turnsCh == nil {
		return
	}
	s.turnsMu.RLock()
	defer s.turnsMu.RUnlock()
	if s.turnsClosed {
		// The store closed while this reply was in flight; there is no writer
		// left to record the row.
		return
	}
	select {
	case s.turnsCh <- t:
	default:
		// A full buffer drops the audit row instead of slowing a reply.
	}
}

// FlushTurns waits until every buffered turn row is written.
func (s *Store) FlushTurns(ctx context.Context) {
	if s.turnsCh == nil {
		return
	}
	done := make(chan struct{})
	select {
	case s.turnsFlushCh <- done:
	case <-ctx.Done():
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Store) turnWriterLoop() {
	defer s.turnsWG.Done()
	buf := make([]Turn, 0, turnFlushBatch)
	ticker := time.NewTicker(turnFlushInterval)
	defer ticker.Stop()

	flush := func() {
		if len(buf) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.writeTurns(ctx, buf)
		cancel()
		buf = buf[:0]
	}
	drain := func() {
		for {
			select {
			case t := <-s.turnsCh:
				buf = append(buf, t)
				if len(buf) >= turnFlushBatch {
					flush()
				}
				continue
			default:
			}
			return
		}
	}

	for {
		select {
		case t, ok := <-s.turnsCh:
			if !ok {
				flush()
				return
			}
			buf = append(buf, t)
			if len(buf) >= turnFlushBatch {
				flush()
			}
		case done := <-s.turnsFlushCh:
			drain()
			flush()
			close(done)
		case <-ticker.C:
			flush()
		}
	}
}

func (s *Store) writeTurns(ctx context.Context, rows []Turn) error {
	if len(rows) == 0 {
		return nil
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		for _, t := range rows {
			timeout := 0
			if t.Timeout {
				timeout = 1
			}
			if _, err := conn.ExecContext(ctx,
				`INSERT INTO turns (run_id, group_id, member_id, seq, model, prompt_snapshot, output,
				   tokens_in, tokens_out, latency_ms, cost_micros, timeout, retries, repetition_score, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.RunID, t.GroupID, t.MemberID, t.Seq, t.Model, t.PromptSnapshot, t.Output,
				t.TokensIn, t.TokensOut, t.LatencyMs, t.CostMicros, timeout, t.Retries,
				t.RepetitionScore, t.CreatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// Repetition score
// ---------------------------------------------------------------------------

func trigrams(text string) map[string]struct{} {
	fields := strings.Fields(strings.ToLower(Sanitize(text)))
	out := map[string]struct{}{}
	for i := 0; i+turnRepetitionN <= len(fields); i++ {
		out[strings.Join(fields[i:i+turnRepetitionN], " ")] = struct{}{}
	}
	return out
}

// RepetitionScore returns the share of this output's 3-grams that already
// appeared in an earlier turn of the same run (0 = fully new, 1 = repeat).
func (s *Store) RepetitionScore(runID int64, output string) float64 {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	return repetitionLocked(s.turnHist[runID], output)
}

func repetitionLocked(history []string, output string) float64 {
	current := trigrams(output)
	if len(current) == 0 {
		return 0
	}
	seen := map[string]struct{}{}
	for _, prev := range history {
		for g := range trigrams(prev) {
			seen[g] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return 0
	}
	dup := 0
	for g := range current {
		if _, ok := seen[g]; ok {
			dup++
		}
	}
	return float64(dup) / float64(len(current))
}

func (s *Store) rememberTurn(runID int64, output string) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	if s.turnHist == nil {
		s.turnHist = map[int64][]string{}
	}
	hist := append(s.turnHist[runID], output)
	if len(hist) > turnHistoryPerRun {
		hist = hist[len(hist)-turnHistoryPerRun:]
	}
	s.turnHist[runID] = hist
}

func (s *Store) forgetRun(runID int64) {
	s.turnMu.Lock()
	defer s.turnMu.Unlock()
	delete(s.turnHist, runID)
	s.runSeqMu.Lock()
	delete(s.runSeq, runID)
	s.runSeqMu.Unlock()
}

// ---------------------------------------------------------------------------
// Run lifecycle (always inside the caller's write transaction)
// ---------------------------------------------------------------------------

func activeRunIDTx(ctx context.Context, conn runQuerier, groupID int64) (int64, error) {
	var id int64
	err := conn.QueryRowContext(ctx,
		`SELECT id FROM runs WHERE group_id = ? AND status = ? ORDER BY id DESC LIMIT 1`,
		groupID, RunStatusActive).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return 0, nil
		}
		return 0, err
	}
	return id, nil
}

// ensureRunTx returns the open run of a group, creating one when missing.
func (s *Store) ensureRunTx(ctx context.Context, conn runQuerier, g *Group, nowMs int64) (int64, error) {
	if id, err := activeRunIDTx(ctx, conn, g.ID); err != nil {
		return 0, err
	} else if id > 0 {
		return id, nil
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	budget := g.BudgetMicros
	var id int64
	err := conn.QueryRowContext(ctx,
		`INSERT INTO runs (group_id, status, end_reason, end_note, tokens_total, cost_micros, budget_micros, policy_id, started_at, ended_at)
		 VALUES (?, ?, '', '', 0, 0, ?, ?, ?, 0) RETURNING id`,
		g.ID, RunStatusActive, budget, g.PolicyID, nowMs).Scan(&id)
	return id, err
}

// closeRunTx ends the open run of a group with an explicit reason.
func (s *Store) closeRunTx(ctx context.Context, conn runQuerier, groupID int64, reason, note string, nowMs int64) error {
	if !IsValidEndReason(reason) {
		reason = EndReasonNoProgress
	}
	id, err := activeRunIDTx(ctx, conn, groupID)
	if err != nil {
		return err
	}
	if id == 0 {
		return nil
	}
	if note != "" {
		note = RedactSecrets(note, nil)
		if len(note) > 280 {
			note = note[:280]
		}
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	// Generate a deterministic verdict so every run ends with a clear summary.
	verdict := Verdict{Decision: reason, Confidence: 0.5}
	verdict.Summary = "Run ended: " + reason
	verdict.ActionItems = []string{}
	verdictJSON := marshalVerdict(verdict)
	if _, err := conn.ExecContext(ctx,
		`UPDATE runs SET status = ?, end_reason = ?, end_note = ?, verdict_json = ?, ended_at = ? WHERE id = ?`,
		RunStatusEnded, reason, note, verdictJSON, nowMs, id); err != nil {
		return err
	}
	s.forgetRun(id)
	return nil
}

// syncRunTx keeps the run ledger in step with a group row that is being saved.
// It runs in the same transaction as the group write, so a run can never be
// closed twice or stay open after its group completed.
func (s *Store) syncRunTx(ctx context.Context, conn runQuerier, g *Group) error {
	if g == nil || g.ID == 0 {
		return nil
	}
	now := g.UpdatedAt
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	if g.endReason != "" {
		return s.closeRunTx(ctx, conn, g.ID, g.endReason, g.endNote, now)
	}
	switch g.Status {
	case "completed":
		reason := EndReasonMaxRounds
		if g.TurnMode == "review" {
			reason = EndReasonConsensus
		}
		return s.closeRunTx(ctx, conn, g.ID, reason, "", now)
	case "stopped":
		return s.closeRunTx(ctx, conn, g.ID, EndReasonHumanStopped, "", now)
	case "running", "waiting_for_leader":
		_, err := s.ensureRunTx(ctx, conn, g, now)
		return err
	}
	return nil
}

// applyRunUsageTx adds one accepted reply to the open run and returns the
// turn row to enqueue after commit. It never blocks on the turn writer.
func (s *Store) applyRunUsageTx(ctx context.Context, conn runQuerier, g *Group, memberID, model, prompt, output string, latencyMs, retries int64, timeout bool, tokens *UsageTokens, cost *UsageCost, nowMs int64) (*Turn, int64, error) {
	runID, err := s.ensureRunTx(ctx, conn, g, nowMs)
	if err != nil || runID == 0 {
		return nil, 0, err
	}
	var tokensIn, tokensOut int64
	if tokens != nil {
		if tokens.PromptTokens != nil {
			tokensIn = *tokens.PromptTokens
		}
		if tokens.CompletionTokens != nil {
			tokensOut = *tokens.CompletionTokens
		}
		if tokens.TotalTokens != nil && tokensIn == 0 && tokensOut == 0 {
			tokensOut = *tokens.TotalTokens
		}
	}
	var costMicros int64
	if cost != nil {
		if cost.CostMicros != nil {
			costMicros = *cost.CostMicros
		} else if cost.EstCostMicros != nil {
			costMicros = *cost.EstCostMicros
		}
	}
	score := s.RepetitionScore(runID, output)

	// Allocate the next seq from an in-memory per-run counter (seeded from the
	// DB on first use). The turns table is written asynchronously, so MAX(seq)
	// there would race and reuse a seq.
	s.runSeqMu.Lock()
	if s.runSeq == nil {
		s.runSeq = map[int64]int64{}
	}
	seq, ok := s.runSeq[runID]
	if !ok {
		var max int64
		_ = conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM turns WHERE run_id = ?`, runID).Scan(&max)
		seq = max
	}
	seq++
	s.runSeq[runID] = seq
	s.runSeqMu.Unlock()
	if _, err := conn.ExecContext(ctx,
		`UPDATE runs SET tokens_total = tokens_total + ?, cost_micros = cost_micros + ? WHERE id = ?`,
		tokensIn+tokensOut, costMicros, runID); err != nil {
		return nil, 0, err
	}
	turn := &Turn{
		RunID:           runID,
		GroupID:         g.ID,
		MemberID:        memberID,
		Seq:             seq,
		Model:           model,
		PromptSnapshot:  prompt,
		Output:          output,
		TokensIn:        tokensIn,
		TokensOut:       tokensOut,
		LatencyMs:       latencyMs,
		CostMicros:      costMicros,
		Timeout:         timeout,
		Retries:         retries,
		RepetitionScore: score,
		CreatedAt:       nowMs,
	}
	var totalCost int64
	if err := conn.QueryRowContext(ctx,
		`SELECT cost_micros FROM runs WHERE id = ?`, runID).Scan(&totalCost); err != nil {
		totalCost = costMicros
	}
	return turn, totalCost, nil
}

// ---------------------------------------------------------------------------
// Reads
// ---------------------------------------------------------------------------

// ListRuns returns the newest runs of one group.
func (s *Store) ListRuns(ctx context.Context, groupID, limit int64) ([]Run, error) {
	if limit <= 0 {
		limit = DefaultRunListLimit
	}
	if limit > maxRunListLimit {
		limit = maxRunListLimit
	}
	rows, err := s.readExec().QueryContext(ctx,
		`SELECT id, group_id, status, COALESCE(end_reason, ''), COALESCE(end_note, ''),
		        tokens_total, cost_micros, budget_micros, policy_id, COALESCE(verdict_json, ''),
		        started_at, ended_at
		 FROM runs WHERE group_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`,
		groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.GroupID, &r.Status, &r.EndReason, &r.EndNote,
			&r.TokensTotal, &r.CostMicros, &r.BudgetMicros, &r.PolicyID, &r.VerdictJSON,
			&r.StartedAt, &r.EndedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListTurns returns the turns of one run in sequence order.
func (s *Store) ListTurns(ctx context.Context, runID, limit int64) ([]Turn, error) {
	if limit <= 0 {
		limit = DefaultTurnListLimit
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := s.readExec().QueryContext(ctx,
		`SELECT id, run_id, group_id, member_id, seq, model, prompt_snapshot, output,
		        tokens_in, tokens_out, latency_ms, cost_micros, timeout, retries, repetition_score, created_at
		 FROM turns WHERE run_id = ? ORDER BY seq ASC, id ASC LIMIT ?`, runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Turn{}
	for rows.Next() {
		var t Turn
		var timeout int
		if err := rows.Scan(&t.ID, &t.RunID, &t.GroupID, &t.MemberID, &t.Seq, &t.Model,
			&t.PromptSnapshot, &t.Output, &t.TokensIn, &t.TokensOut, &t.LatencyMs,
			&t.CostMicros, &timeout, &t.Retries, &t.RepetitionScore, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.Timeout = timeout != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

// RunSummaryForGroup aggregates the run ledger of one group for the dashboard.
func (s *Store) RunSummaryForGroup(ctx context.Context, groupID int64) (RunSummary, error) {
	runs, err := s.ListRuns(ctx, groupID, maxRunListLimit)
	if err != nil {
		return RunSummary{}, err
	}
	sum := RunSummary{}
	var costs []int64
	var totalTurns, timeoutTurns int64
	var repSum float64
	var repCount int64
	for _, r := range runs {
		sum.Runs++
		sum.CostMicros += r.CostMicros
		switch r.Status {
		case RunStatusEnded:
			sum.EndedRuns++
			if r.EndReason == "" {
				sum.MissingReason++
			}
			if r.EndReason == EndReasonBudgetExceeded {
				sum.BudgetStops++
			}
		}
		costs = append(costs, r.CostMicros)
		turns, err := s.ListTurns(ctx, r.ID, 1000)
		if err != nil {
			return RunSummary{}, err
		}
		for _, t := range turns {
			totalTurns++
			if t.Timeout {
				timeoutTurns++
			}
			if t.RepetitionScore > 0 {
				repSum += t.RepetitionScore
				repCount++
			}
		}
	}
	if sum.Runs > 0 {
		sum.AvgCostMicros = sum.CostMicros / int64(sum.Runs)
	}
	if len(costs) > 0 {
		sorted := append([]int64(nil), costs...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		idx := (95*len(sorted) + 99) / 100
		if idx < 1 {
			idx = 1
		}
		if idx > len(sorted) {
			idx = len(sorted)
		}
		sum.P95CostMicros = sorted[idx-1]
	}
	if totalTurns > 0 {
		sum.TimeoutRate = float64(timeoutTurns) / float64(totalTurns)
	}
	if repCount > 0 {
		sum.AvgRepetition = repSum / float64(repCount)
	}
	return sum, nil
}

// SetGroupBudget sets the optional cost ceiling of a group. Zero means the
// group is not limited, so existing groups and tests stay unchanged.
func (s *Store) SetGroupBudget(ctx context.Context, groupID, budgetMicros, nowMs int64) error {
	if budgetMicros < 0 {
		return wrapErr(ErrValidation, "budgetMicros cannot be negative")
	}
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE groups SET budget_micros = ?, updated_at = ? WHERE id = ?`,
			budgetMicros, nowMs, groupID); err != nil {
			return err
		}
		g.BudgetMicros = budgetMicros
		g.UpdatedAt = nowMs
		// A closed or paused group only records the new ceiling.
		if g.Status == "running" || g.Status == "waiting_for_leader" {
			runID, err := s.ensureRunTx(ctx, conn, g, nowMs)
			if err != nil {
				return err
			}
			if runID > 0 {
				if _, err := conn.ExecContext(ctx,
					`UPDATE runs SET budget_micros = ? WHERE id = ?`, budgetMicros, runID); err != nil {
					return err
				}
			}
		}
		noteChange(ctx, groupID)
		return nil
	})
}
