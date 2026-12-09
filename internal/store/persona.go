package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func memberTypeOrBot(s string) string {
	if s == "" {
		return "bot"
	}
	return s
}

type Persona struct {
	ID           int64    `json:"id"`
	Slug         string   `json:"slug"`
	Name         string   `json:"name"`
	Stance       string   `json:"stance"`
	Style        string   `json:"style"`
	Constraints  string   `json:"constraints"`
	Examples     []string `json:"examples"`
	ExamplesJSON string   `json:"-"`
	IsBuiltin    bool     `json:"isBuiltin"`
	CreatedAt    int64    `json:"createdAt"`
	UpdatedAt    int64    `json:"updatedAt"`
}

func (p *Persona) loadExamples() {
	if p.ExamplesJSON == "" {
		p.Examples = []string{}
		return
	}
	_ = json.Unmarshal([]byte(p.ExamplesJSON), &p.Examples)
	if p.Examples == nil {
		p.Examples = []string{}
	}
}

// CreatePersona inserts a new persona.
func (s *Store) CreatePersona(ctx context.Context, p Persona, nowMs int64) (int64, error) {
	if strings.TrimSpace(p.Slug) == "" {
		return 0, ErrValidation
	}
	if strings.TrimSpace(p.Name) == "" {
		return 0, ErrValidation
	}
	if len(p.Examples) > 3 {
		p.Examples = p.Examples[:3]
	}
	b, _ := json.Marshal(p.Examples)
	if nowMs <= 0 {
		nowMs = 0
	}
	var id int64
	err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		return conn.QueryRowContext(ctx,
			`INSERT INTO personas (slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			p.Slug, p.Name, p.Stance, p.Style, p.Constraints, string(b), boolToInt(p.IsBuiltin), nowMs, nowMs).Scan(&id)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetPersona reads one persona.
func (s *Store) GetPersona(ctx context.Context, id int64) (*Persona, error) {
	row := s.readExec().QueryRowContext(ctx,
		`SELECT id, slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at
		 FROM personas WHERE id = ?`, id)
	var p Persona
	var isBuiltin int
	var examples string
	if err := row.Scan(&p.ID, &p.Slug, &p.Name, &p.Stance, &p.Style, &p.Constraints, &examples, &isBuiltin, &p.CreatedAt, &p.UpdatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.ExamplesJSON = examples
	p.IsBuiltin = isBuiltin != 0
	p.loadExamples()
	return &p, nil
}

// ListPersonas returns all personas.
func (s *Store) ListPersonas(ctx context.Context) ([]Persona, error) {
	rows, err := s.readExec().QueryContext(ctx,
		`SELECT id, slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at
		 FROM personas ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Persona{}
	for rows.Next() {
		var p Persona
		var isBuiltin int
		var examples string
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Stance, &p.Style, &p.Constraints, &examples, &isBuiltin, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.ExamplesJSON = examples
		p.IsBuiltin = isBuiltin != 0
		p.loadExamples()
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdatePersona updates a persona.
func (s *Store) UpdatePersona(ctx context.Context, p Persona, nowMs int64) error {
	if len(p.Examples) > 3 {
		p.Examples = p.Examples[:3]
	}
	b, _ := json.Marshal(p.Examples)
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		_, err := conn.ExecContext(ctx,
			`UPDATE personas SET slug=?, name=?, stance=?, style=?, constraints=?, examples_json=?, updated_at=? WHERE id=?`,
			p.Slug, p.Name, p.Stance, p.Style, p.Constraints, string(b), nowMs, p.ID)
		return err
	})
}

// DeletePersona removes a persona.
func (s *Store) DeletePersona(ctx context.Context, id int64) error {
	return s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		_, err := conn.ExecContext(ctx, `DELETE FROM personas WHERE id = ?`, id)
		return err
	})
}
