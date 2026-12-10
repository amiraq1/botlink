package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type dbDialect uint8

const (
	dialectSQLite dbDialect = iota
	dialectPostgres
)

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

type dialectExecutor struct {
	inner   sqlExecutor
	dialect dbDialect
}

func (e dialectExecutor) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return e.inner.ExecContext(ctx, rebindQuery(e.dialect, query), args...)
}

func (e dialectExecutor) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return e.inner.QueryContext(ctx, rebindQuery(e.dialect, query), args...)
}

func (e dialectExecutor) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return e.inner.QueryRowContext(ctx, rebindQuery(e.dialect, query), args...)
}

func (e dialectExecutor) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return e.inner.PrepareContext(ctx, rebindQuery(e.dialect, query))
}

func isPostgresDSN(target string) bool {
	low := strings.ToLower(strings.TrimSpace(target))
	return strings.HasPrefix(low, "postgres://") || strings.HasPrefix(low, "postgresql://")
}

// rebindQuery translates SQLite `?` positional placeholders into PostgreSQL
// `$1..$n` placeholders when dialect == dialectPostgres, skipping any `?` inside
// single-quoted SQL string literals.
func rebindQuery(dialect dbDialect, query string) string {
	if dialect != dialectPostgres || !strings.ContainsRune(query, '?') {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	argIdx := 1
	inQuote := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			b.WriteByte(ch)
			if inQuote && i+1 < len(query) && query[i+1] == '\'' {
				i++
				b.WriteByte(query[i])
				continue
			}
			inQuote = !inQuote
			continue
		}
		if ch == '?' && !inQuote {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(argIdx))
			argIdx++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "23505")
}

func openPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	poolSize := readPoolSize()
	if poolSize < 8 {
		poolSize = 8
	}
	db.SetMaxOpenConns(poolSize)
	db.SetMaxIdleConns(4)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return db, nil
}

const postgresAdvisoryWriteLockID int64 = 7461901

func pgHasColumn(ctx context.Context, exec sqlExecutor, table, col string) (bool, error) {
	var count int
	err := exec.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`,
		table, col).Scan(&count)
	return count > 0, err
}

func pgEnsureColumn(ctx context.Context, exec sqlExecutor, table, col, colDef string) error {
	has, err := pgHasColumn(ctx, exec, table, col)
	if err != nil {
		return err
	}
	if !has {
		_, err = exec.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN IF NOT EXISTS "+col+" "+colDef)
		return err
	}
	return nil
}

func migratePostgres(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  applied_at BIGINT NOT NULL
);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	type pgMigration struct {
		version int
		name    string
		apply   func(ctx context.Context, tx *sql.Tx) error
	}

	execAll := func(ctx context.Context, tx *sql.Tx, stmts ...string) error {
		for _, stmt := range stmts {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}

	migrations := []pgMigration{
		{
			version: 1,
			name:    "001_initial_tables",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS groups (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  topic TEXT NOT NULL DEFAULT '',
  shared_context TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'waiting_for_leader',
  turn_mode TEXT NOT NULL DEFAULT 'auto_round_robin',
  max_turns BIGINT NOT NULL DEFAULT 20,
  turn_seq BIGINT NOT NULL DEFAULT 1,
  turn_epoch BIGINT NOT NULL DEFAULT 0,
  current_turn_bot_id TEXT,
  turn_queue TEXT NOT NULL DEFAULT '[]',
  mock_delay_sec BIGINT NOT NULL DEFAULT 12,
  turn_started_at BIGINT NOT NULL DEFAULT 0,
  skip_streak BIGINT NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE TABLE IF NOT EXISTS bot_members (
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  role_title TEXT NOT NULL DEFAULT '',
  role_prompt TEXT NOT NULL DEFAULT '',
  accent_color TEXT NOT NULL DEFAULT '',
  is_mock INTEGER NOT NULL DEFAULT 0,
  token_hash TEXT NOT NULL DEFAULT '',
  token_enc TEXT NOT NULL DEFAULT '',
  last_seen_at BIGINT NOT NULL DEFAULT 0,
  consecutive_failures BIGINT NOT NULL DEFAULT 0,
  last_latency_ms BIGINT NOT NULL DEFAULT 0,
  avg_latency_ms BIGINT NOT NULL DEFAULT 0,
  response_count BIGINT NOT NULL DEFAULT 0,
  skip_count BIGINT NOT NULL DEFAULT 0,
  last_activity_at BIGINT NOT NULL DEFAULT 0,
  latency_samples TEXT NOT NULL DEFAULT '[]',
  cooldown_until BIGINT NOT NULL DEFAULT 0,
  cooldown_reason TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (group_id, bot_id)
);`, `
CREATE TABLE IF NOT EXISTS messages (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  turn_seq BIGINT,
  sender_bot_id TEXT NOT NULL DEFAULT '',
  sender_name TEXT NOT NULL DEFAULT '',
  sender_color TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT 'bot',
  content TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE TABLE IF NOT EXISTS admin_sessions (
  id TEXT PRIMARY KEY,
  created_at BIGINT NOT NULL,
  expires_at BIGINT NOT NULL,
  last_active_at BIGINT NOT NULL DEFAULT 0,
  revoked_at BIGINT
);`, `
CREATE INDEX IF NOT EXISTS idx_messages_group ON messages(group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_groups_status ON groups(status);
`)
			},
		},
		{
			version: 2,
			name:    "002_harden_tokens_and_turn_uniqueness",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `
CREATE INDEX IF NOT EXISTS idx_bot_members_token_hash ON bot_members(token_hash) WHERE token_hash != '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_group_turn ON messages(group_id, turn_seq) WHERE turn_seq IS NOT NULL;
`)
			},
		},
		{
			version: 3,
			name:    "003_drop_plaintext_agent_token",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return nil
			},
		},
		{
			version: 4,
			name:    "004_tools",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS tools (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  input_schema TEXT NOT NULL DEFAULT '{}',
  timeout_ms BIGINT NOT NULL DEFAULT 5000,
  enabled INTEGER NOT NULL DEFAULT 1,
  kind TEXT NOT NULL DEFAULT 'builtin',
  webhook_url TEXT NOT NULL DEFAULT '',
  webhook_headers_enc TEXT NOT NULL DEFAULT '',
  webhook_secret_enc TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE UNIQUE INDEX IF NOT EXISTS idx_tools_name ON tools(name);
`, `
CREATE TABLE IF NOT EXISTS member_tools (
  group_id BIGINT NOT NULL,
  bot_id TEXT NOT NULL,
  tool_id BIGINT NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
  enabled INTEGER NOT NULL DEFAULT 1,
  max_calls_per_turn BIGINT NOT NULL DEFAULT 3,
  PRIMARY KEY (group_id, bot_id, tool_id),
  FOREIGN KEY (group_id, bot_id) REFERENCES bot_members(group_id, bot_id) ON DELETE CASCADE
);`, `
CREATE INDEX IF NOT EXISTS idx_member_tools_tool ON member_tools(tool_id);
`, `
CREATE TABLE IF NOT EXISTS tool_calls (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  tool_id BIGINT NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
  call_id TEXT NOT NULL,
  turn_seq BIGINT NOT NULL,
  turn_epoch BIGINT NOT NULL DEFAULT 0,
  execution_started_at BIGINT,
  status TEXT NOT NULL DEFAULT 'pending',
  arguments TEXT NOT NULL DEFAULT '{}',
  result TEXT NOT NULL DEFAULT '',
  error_msg TEXT NOT NULL DEFAULT '',
  duration_ms BIGINT NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL DEFAULT 0,
  completed_at BIGINT NOT NULL DEFAULT 0,
  UNIQUE (group_id, bot_id, call_id)
);`, `
CREATE INDEX IF NOT EXISTS idx_tool_calls_group ON tool_calls(group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_tool_calls_pending ON tool_calls(status) WHERE status = 'pending';
`)
			},
		},
		{
			version: 5,
			name:    "005_managed_agents",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS llm_connections (
  id BIGSERIAL PRIMARY KEY,
  provider TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  api_key_enc TEXT NOT NULL DEFAULT '',
  api_key_last4 TEXT NOT NULL DEFAULT '',
  model_hint TEXT NOT NULL DEFAULT '',
  last_checked_at BIGINT NOT NULL DEFAULT 0,
  last_check_status TEXT NOT NULL DEFAULT '',
  last_check_error TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE UNIQUE INDEX IF NOT EXISTS idx_llm_connections_provider ON llm_connections(provider);
`, `
CREATE TABLE IF NOT EXISTS llm_model_prices (
  connection_id BIGINT NOT NULL REFERENCES llm_connections(id) ON DELETE CASCADE,
  model TEXT NOT NULL,
  input_micros_per_1m BIGINT NOT NULL DEFAULT 0,
  output_micros_per_1m BIGINT NOT NULL DEFAULT 0,
  currency TEXT NOT NULL DEFAULT 'USD',
  updated_at BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (connection_id, model)
);`, `
CREATE TABLE IF NOT EXISTS managed_agents (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  connection_id BIGINT NOT NULL REFERENCES llm_connections(id) ON DELETE RESTRICT,
  model TEXT NOT NULL DEFAULT '',
  persona TEXT NOT NULL DEFAULT '',
  max_output_tokens BIGINT NOT NULL DEFAULT 512,
  context_max_messages BIGINT NOT NULL DEFAULT 20,
  context_max_chars BIGINT NOT NULL DEFAULT 12000,
  daily_run_limit BIGINT NOT NULL DEFAULT 50,
  daily_budget_micros BIGINT,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0,
  UNIQUE (group_id, bot_id),
  FOREIGN KEY (group_id, bot_id) REFERENCES bot_members(group_id, bot_id) ON DELETE CASCADE
);`, `
CREATE INDEX IF NOT EXISTS idx_managed_agents_connection ON managed_agents(connection_id);
`, `
CREATE TABLE IF NOT EXISTS agent_runs (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  agent_id BIGINT REFERENCES managed_agents(id) ON DELETE SET NULL,
  turn_seq BIGINT NOT NULL,
  turn_epoch BIGINT NOT NULL DEFAULT 0,
  turn_started_at BIGINT NOT NULL DEFAULT 0,
  attempt INTEGER NOT NULL DEFAULT 1 CHECK (attempt >= 1),
  retry_of BIGINT REFERENCES agent_runs(id) ON DELETE SET NULL,
  status TEXT NOT NULL DEFAULT 'queued'
    CHECK (status IN ('queued','running','completed','failed','interrupted','cancelled','discarded')),
  provider TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  request_msg_count BIGINT NOT NULL DEFAULT 0,
  request_chars BIGINT NOT NULL DEFAULT 0,
  prompt_tokens BIGINT,
  completion_tokens BIGINT,
  total_tokens BIGINT,
  est_cost_micros BIGINT,
  cost_micros BIGINT,
  cost_basis TEXT NOT NULL DEFAULT 'none' CHECK (cost_basis IN ('none','estimate','usage')),
  cost_confirmed INTEGER NOT NULL DEFAULT 0,
  response_chars BIGINT NOT NULL DEFAULT 0,
  message_id BIGINT REFERENCES messages(id) ON DELETE SET NULL,
  error_code TEXT NOT NULL DEFAULT '',
  error_msg TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0,
  started_at BIGINT NOT NULL DEFAULT 0,
  finished_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_attempt ON agent_runs(group_id, bot_id, turn_epoch, attempt);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_runs_open ON agent_runs(group_id, bot_id, turn_epoch) WHERE status IN ('queued','running');
CREATE INDEX IF NOT EXISTS idx_agent_runs_group ON agent_runs(group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_agent_runs_agent_day ON agent_runs(agent_id, created_at);
CREATE INDEX IF NOT EXISTS idx_agent_runs_status ON agent_runs(status);
`)
			},
		},
		{version: 6, name: "006_agent_run_turn_identity", apply: func(ctx context.Context, tx *sql.Tx) error { return nil }},
		{version: 7, name: "007_turn_epoch_and_cost_confirmation", apply: func(ctx context.Context, tx *sql.Tx) error { return nil }},
		{
			version: 8,
			name:    "008_tool_calls_turn_epoch",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `CREATE INDEX IF NOT EXISTS idx_tool_calls_turn_epoch ON tool_calls(group_id, bot_id, tool_id, turn_epoch, status);`)
			},
		},
		{
			version: 9,
			name:    "009_tool_calls_execution_started",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx, `CREATE INDEX IF NOT EXISTS idx_tool_calls_quota_epoch ON tool_calls(group_id, bot_id, tool_id, turn_epoch, status, execution_started_at);`)
			},
		},
		{version: 10, name: "010_revoke_managed_agent_tokens", apply: func(ctx context.Context, tx *sql.Tx) error { return nil }},
		{
			version: 11,
			name:    "011_member_role_prompt",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return pgEnsureColumn(ctx, tx, "bot_members", "role_prompt", "TEXT NOT NULL DEFAULT ''")
			},
		},
		{
			version: 12,
			name:    "012_parallel_round_message_index",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				return execAll(ctx, tx,
					`DROP INDEX IF EXISTS idx_messages_group_turn;`,
					`CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_group_turn ON messages(group_id, turn_seq, sender_bot_id) WHERE turn_seq IS NOT NULL;`,
				)
			},
		},
		{
			version: 13,
			name:    "013_member_health_and_cooldown",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				cols := [][2]string{
					{"consecutive_failures", "BIGINT NOT NULL DEFAULT 0"},
					{"last_latency_ms", "BIGINT NOT NULL DEFAULT 0"},
					{"avg_latency_ms", "BIGINT NOT NULL DEFAULT 0"},
					{"response_count", "BIGINT NOT NULL DEFAULT 0"},
					{"cooldown_until", "BIGINT NOT NULL DEFAULT 0"},
					{"cooldown_reason", "TEXT NOT NULL DEFAULT ''"},
				}
				for _, c := range cols {
					if err := pgEnsureColumn(ctx, tx, "bot_members", c[0], c[1]); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			version: 14,
			name:    "014_shared_context_skills_and_summaries",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := pgEnsureColumn(ctx, tx, "groups", "shared_context", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS group_skills (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  content TEXT NOT NULL,
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0,
  UNIQUE (group_id, name)
);`, `
CREATE INDEX IF NOT EXISTS idx_group_skills_group ON group_skills(group_id, id);
`, `
CREATE TABLE IF NOT EXISTS group_summaries (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  summary_seq BIGINT NOT NULL,
  turn_seq BIGINT NOT NULL,
  content TEXT NOT NULL,
  created_at BIGINT NOT NULL DEFAULT 0,
  UNIQUE (group_id, summary_seq)
);`, `
CREATE INDEX IF NOT EXISTS idx_group_summaries_group ON group_summaries(group_id, summary_seq);
`)
			},
		},
		{
			version: 15,
			name:    "015_health_samples_and_usage_metrics",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				cols := [][2]string{
					{"skip_count", "BIGINT NOT NULL DEFAULT 0"},
					{"last_activity_at", "BIGINT NOT NULL DEFAULT 0"},
					{"latency_samples", "TEXT NOT NULL DEFAULT '[]'"},
				}
				for _, c := range cols {
					if err := pgEnsureColumn(ctx, tx, "bot_members", c[0], c[1]); err != nil {
						return err
					}
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS room_usage_records (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL,
  turn_seq BIGINT NOT NULL,
  prompt_tokens BIGINT,
  completion_tokens BIGINT,
  total_tokens BIGINT,
  cost_micros BIGINT,
  est_cost_micros BIGINT,
  currency TEXT NOT NULL DEFAULT '',
  cost_basis TEXT NOT NULL DEFAULT '',
  cost_confirmed INTEGER NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE INDEX IF NOT EXISTS idx_room_usage_group_bot ON room_usage_records(group_id, bot_id);
`)
			},
		},
		{
			version: 16,
			name:    "016_message_envelope_and_group_notes",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				msgCols := [][2]string{
					{"intent", "TEXT NOT NULL DEFAULT ''"},
					{"reply_to_id", "BIGINT NOT NULL DEFAULT 0"},
					{"addressed_to", "TEXT NOT NULL DEFAULT ''"},
				}
				for _, c := range msgCols {
					if err := pgEnsureColumn(ctx, tx, "messages", c[0], c[1]); err != nil {
						return err
					}
				}
				grpCols := [][2]string{
					{"directed_streak", "BIGINT NOT NULL DEFAULT 0"},
					{"last_handoff_at", "BIGINT NOT NULL DEFAULT 0"},
				}
				for _, c := range grpCols {
					if err := pgEnsureColumn(ctx, tx, "groups", c[0], c[1]); err != nil {
						return err
					}
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS group_notes (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  bot_id TEXT NOT NULL DEFAULT '',
  bot_name TEXT NOT NULL DEFAULT '',
  turn_seq BIGINT NOT NULL DEFAULT 0,
  content TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE INDEX IF NOT EXISTS idx_group_notes_group ON group_notes(group_id, id DESC);
`)
			},
		},
		{
			version: 17,
			name:    "017_runs_turns_and_budget",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := pgEnsureColumn(ctx, tx, "groups", "budget_micros", "BIGINT NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS runs (
  id BIGSERIAL PRIMARY KEY,
  group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
  status TEXT NOT NULL DEFAULT 'active',
  end_reason TEXT NOT NULL DEFAULT '',
  end_note TEXT NOT NULL DEFAULT '',
  tokens_total BIGINT NOT NULL DEFAULT 0,
  cost_micros BIGINT NOT NULL DEFAULT 0,
  budget_micros BIGINT NOT NULL DEFAULT 0,
  started_at BIGINT NOT NULL DEFAULT 0,
  ended_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE INDEX IF NOT EXISTS idx_runs_group_started ON runs(group_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_group_status ON runs(group_id, status);
`, `
CREATE TABLE IF NOT EXISTS turns (
  id BIGSERIAL PRIMARY KEY,
  run_id BIGINT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  group_id BIGINT NOT NULL DEFAULT 0,
  member_id TEXT NOT NULL DEFAULT '',
  seq BIGINT NOT NULL DEFAULT 0,
  model TEXT NOT NULL DEFAULT '',
  prompt_snapshot TEXT NOT NULL DEFAULT '',
  output TEXT NOT NULL DEFAULT '',
  tokens_in BIGINT NOT NULL DEFAULT 0,
  tokens_out BIGINT NOT NULL DEFAULT 0,
  latency_ms BIGINT NOT NULL DEFAULT 0,
  cost_micros BIGINT NOT NULL DEFAULT 0,
  timeout INTEGER NOT NULL DEFAULT 0,
  retries BIGINT NOT NULL DEFAULT 0,
  repetition_score DOUBLE PRECISION NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL DEFAULT 0
);`, `
CREATE UNIQUE INDEX IF NOT EXISTS idx_turns_run_seq ON turns(run_id, seq);
`)
			},
		},
		{
			version: 18,
			name:    "018_policies_and_verdict",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := pgEnsureColumn(ctx, tx, "groups", "policy_id", "BIGINT"); err != nil {
					return err
				}
				if err := pgEnsureColumn(ctx, tx, "runs", "policy_id", "BIGINT"); err != nil {
					return err
				}
				if err := pgEnsureColumn(ctx, tx, "runs", "verdict_json", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS policies (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT 'rules',
  speaker_strategy TEXT NOT NULL DEFAULT 'rules',
  max_rounds BIGINT NOT NULL DEFAULT 20,
  budget_micros BIGINT NOT NULL DEFAULT 0,
  end_rules_json TEXT NOT NULL DEFAULT '',
  judge_rubric_json TEXT NOT NULL DEFAULT '',
  created_at BIGINT NOT NULL DEFAULT 0
);
`)
			},
		},
		{
			version: 19,
			name:    "019_personas_and_human_member",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				if err := pgEnsureColumn(ctx, tx, "bot_members", "persona_id", "BIGINT"); err != nil {
					return err
				}
				if err := pgEnsureColumn(ctx, tx, "bot_members", "member_type", "TEXT NOT NULL DEFAULT 'bot'"); err != nil {
					return err
				}
				return execAll(ctx, tx, `
CREATE TABLE IF NOT EXISTS personas (
  id BIGSERIAL PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL DEFAULT '',
  stance TEXT NOT NULL DEFAULT '',
  style TEXT NOT NULL DEFAULT '',
  constraints TEXT NOT NULL DEFAULT '',
  examples_json TEXT NOT NULL DEFAULT '[]',
  is_builtin BIGINT NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL DEFAULT 0,
  updated_at BIGINT NOT NULL DEFAULT 0
);
`)
			},
		},
		{
			version: 20,
			name:    "020_group_templates",
			apply: func(ctx context.Context, tx *sql.Tx) error {
				// Nullable on purpose: existing groups stay template-less.
				return pgEnsureColumn(ctx, tx, "groups", "template_slug", "TEXT")
			},
		},
	}

	for _, m := range migrations {
		var applied int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations WHERE version = $1", m.version).Scan(&applied); err != nil {
			return fmt.Errorf("check pg migration %d: %w", m.version, err)
		}
		if applied > 0 {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", postgresAdvisoryWriteLockID); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations WHERE version = $1", m.version).Scan(&applied); err != nil {
			_ = tx.Rollback()
			return err
		}
		if applied > 0 {
			_ = tx.Rollback()
			continue
		}
		if err := m.apply(ctx, tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply pg migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO schema_migrations (version, name, applied_at) VALUES ($1, $2, $3)",
			m.version, m.name, time.Now().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record pg migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit pg migration %d: %w", m.version, err)
		}
	}
	return nil
}

func resetPostgresSequencesTx(ctx context.Context, conn sqlExecutor) error {
	tables := []string{
		"groups",
		"messages",
		"tools",
		"tool_calls",
		"llm_connections",
		"managed_agents",
		"agent_runs",
		"group_skills",
		"group_summaries",
		"room_usage_records",
		"group_notes",
		"runs",
		"turns",
		"personas",
	}
	for _, tbl := range tables {
		if _, err := conn.ExecContext(ctx,
			"SELECT setval(pg_get_serial_sequence('"+tbl+"', 'id'), COALESCE((SELECT MAX(id) FROM "+tbl+"), 1), (SELECT MAX(id) IS NOT NULL FROM "+tbl+"))"); err != nil {
			return err
		}
	}
	return nil
}
