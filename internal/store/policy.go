package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// CreatePolicy inserts a new conversation policy and returns its id.
func (s *Store) CreatePolicy(ctx context.Context, p Policy, nowMs int64) (int64, error) {
	if nowMs <= 0 {
		nowMs = nowMsFallback()
	}
	if p.Name == "" {
		p.Name = "policy"
	}
	if p.Mode == "" {
		p.Mode = "rules"
	}
	if p.SpeakerStrategy == "" {
		p.SpeakerStrategy = "rules"
	}
	if p.MaxRounds <= 0 {
		p.MaxRounds = 20
	}
	var id int64
	err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		err := conn.QueryRowContext(ctx,
			`INSERT INTO policies (name, mode, speaker_strategy, max_rounds, budget_micros, end_rules_json, judge_rubric_json, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			p.Name, p.Mode, p.SpeakerStrategy, p.MaxRounds, p.BudgetMicros, p.EndRulesJSON, p.JudgeRubricJSON, nowMs).Scan(&id)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func nowMsFallback() int64 {
	return 0
}

// GetPolicy reads one policy by id.
func (s *Store) GetPolicy(ctx context.Context, id int64) (*Policy, error) {
	row := s.readExec().QueryRowContext(ctx,
		`SELECT id, name, mode, speaker_strategy, max_rounds, budget_micros, end_rules_json, judge_rubric_json, created_at
		 FROM policies WHERE id = ?`, id)
	var p Policy
	if err := row.Scan(&p.ID, &p.Name, &p.Mode, &p.SpeakerStrategy, &p.MaxRounds, &p.BudgetMicros, &p.EndRulesJSON, &p.JudgeRubricJSON, &p.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

// ListPolicies returns all policies.
func (s *Store) ListPolicies(ctx context.Context) ([]Policy, error) {
	rows, err := s.readExec().QueryContext(ctx,
		`SELECT id, name, mode, speaker_strategy, max_rounds, budget_micros, end_rules_json, judge_rubric_json, created_at
		 FROM policies ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		var p Policy
		if err := rows.Scan(&p.ID, &p.Name, &p.Mode, &p.SpeakerStrategy, &p.MaxRounds, &p.BudgetMicros, &p.EndRulesJSON, &p.JudgeRubricJSON, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetGroupPolicy attaches a policy to a group.
func (s *Store) SetGroupPolicy(ctx context.Context, groupID, policyID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		pid := policyID
		if policyID == 0 {
			g.PolicyID = nil
		} else {
			g.PolicyID = &pid
		}
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

// ModeratorDecide ends the active run as moderator_decision.
func (s *Store) ModeratorDecide(ctx context.Context, groupID int64, nowMs int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		g, err := loadGroup(ctx, conn, groupID)
		if err != nil {
			return err
		}
		g.endReason = EndReasonModeratorDecision
		g.endNote = "moderator decided to end"
		g.Status = "paused"
		g.CurrentTurnBotID = nil
		g.UpdatedAt = nowMs
		return s.saveGroup(ctx, conn, g)
	})
}

// activePolicy returns the policy attached to a group, if any.
func (s *Store) activePolicy(ctx context.Context, conn runQuerier, g *Group) *Policy {
	if g.PolicyID == nil {
		return nil
	}
	p, err := s.GetPolicy(ctx, *g.PolicyID)
	if err != nil {
		return nil
	}
	return p
}

// Marshal helper for verdict.
type Verdict struct {
	Summary     string   `json:"summary"`
	Decision    string   `json:"decision"`
	ActionItems []string `json:"actionItems"`
	Confidence  float64  `json:"confidence"`
}

func marshalVerdict(v Verdict) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var _ = fmt.Sprintf
