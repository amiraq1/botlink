package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// storeSources returns the non-test Go files of this package with their text.
func storeSources(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[f] = string(b)
	}
	if len(out) == 0 {
		t.Fatal("no store sources found")
	}
	return out
}

// rebindQuery turns every `?` into `$<n>` and keeps the characters after it, so
// a numbered placeholder such as `?1` would become `$11` on PostgreSQL. Store SQL
// must therefore use plain `?` only.
func TestStoreSQLHasNoNumberedPlaceholders(t *testing.T) {
	numbered := regexp.MustCompile(`\?[0-9]`)
	for name, src := range storeSources(t) {
		for i, line := range strings.Split(src, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue
			}
			if numbered.MatchString(line) {
				t.Errorf("%s:%d uses a numbered placeholder (breaks PostgreSQL rebind): %s", name, i+1, trimmed)
			}
		}
	}
}

// PostgreSQL before version 16 rejects `FROM (subquery)` without an alias.
func TestStoreSubqueriesInFromHaveAlias(t *testing.T) {
	notAlias := map[string]bool{
		"ORDER": true, "WHERE": true, "GROUP": true, "LIMIT": true, "JOIN": true, "LEFT": true,
		"INNER": true, "ON": true, "UNION": true, "HAVING": true, "OFFSET": true, "RETURNING": true,
	}
	ident := regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)`)
	for name, src := range storeSources(t) {
		for from := 0; ; {
			idx := strings.Index(src[from:], "FROM (")
			if idx < 0 {
				break
			}
			open := from + idx + len("FROM ")
			from = open + 1
			depth, end := 0, -1
			for i := open; i < len(src); i++ {
				switch src[i] {
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						end = i
					}
				}
				if end >= 0 {
					break
				}
			}
			if end < 0 {
				t.Errorf("%s: unbalanced parentheses after FROM (", name)
				continue
			}
			rest := strings.TrimLeft(src[end+1:], " \t\r\n")
			word := ""
			if m := ident.FindString(rest); m != "" {
				word = strings.ToUpper(m)
			}
			if word == "" || notAlias[word] {
				line := 1 + strings.Count(src[:open], "\n")
				t.Errorf("%s:%d: subquery in FROM has no alias (PostgreSQL < 16 rejects it)", name, line)
			}
		}
	}
}

// captureExec records the SQL text that reaches the database driver.
type captureExec struct {
	queries []string
	args    [][]any
}

func (c *captureExec) ExecContext(_ context.Context, q string, a ...any) (sql.Result, error) {
	return nil, errors.New("capture")
}

func (c *captureExec) QueryContext(_ context.Context, q string, a ...any) (*sql.Rows, error) {
	c.queries = append(c.queries, q)
	c.args = append(c.args, a)
	return nil, errors.New("capture")
}

func (c *captureExec) QueryRowContext(_ context.Context, q string, a ...any) *sql.Row { return nil }

func (c *captureExec) PrepareContext(_ context.Context, q string) (*sql.Stmt, error) {
	return nil, errors.New("capture")
}

// ListGroups must translate to `$1`/`$2` on PostgreSQL, not `$11`/`$22`.
func TestListGroupsRebindsToSequentialPostgresParameters(t *testing.T) {
	capt := &captureExec{}
	st := &Store{dialect: dialectPostgres, r: dialectExecutor{inner: capt, dialect: dialectPostgres}}
	_, _ = st.ListGroups(context.Background(), 1_000)
	if len(capt.queries) != 1 {
		t.Fatalf("captured %d queries; want 1", len(capt.queries))
	}
	q := capt.queries[0]
	if !strings.Contains(q, "$1 - m.last_seen_at <= $2") {
		t.Fatalf("ListGroups SQL was not rebound to $1/$2:\n%s", q)
	}
	for _, bad := range []string{"$11", "$22", "?"} {
		if strings.Contains(q, bad) {
			t.Fatalf("ListGroups SQL contains %q after rebind:\n%s", bad, q)
		}
	}
	if len(capt.args[0]) != 2 {
		t.Fatalf("ListGroups passed %d arguments; want 2", len(capt.args[0]))
	}
}

// BL-DATA-002: a bot may not report usage values large enough to wrap group totals.
func TestValidateReplyUsageRejectsOversizedValues(t *testing.T) {
	big := MaxReplyUsageTokens + 1
	if _, _, err := ValidateReplyUsage(ReplyUsageInput{Tokens: &UsageTokens{PromptTokens: &big}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized prompt tokens: err = %v; want ErrValidation", err)
	}
	if _, _, err := ValidateReplyUsage(ReplyUsageInput{Tokens: &UsageTokens{TotalTokens: &big}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized total tokens: err = %v; want ErrValidation", err)
	}
	bigCost := MaxReplyUsageCostMicros + 1
	if _, _, err := ValidateReplyUsage(ReplyUsageInput{Cost: &UsageCost{CostMicros: &bigCost}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized cost: err = %v; want ErrValidation", err)
	}
	if _, _, err := ValidateReplyUsage(ReplyUsageInput{Cost: &UsageCost{EstCostMicros: &bigCost}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized estimated cost: err = %v; want ErrValidation", err)
	}
	ok, okCost := MaxReplyUsageTokens, MaxReplyUsageCostMicros
	if _, _, err := ValidateReplyUsage(ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &ok, CompletionTokens: &ok},
		Cost:   &UsageCost{CostMicros: &okCost},
	}); err != nil {
		t.Fatalf("values at the maximum must be accepted: %v", err)
	}
}

// Two maximal replies must not wrap the group total (the old behavior gave -2).
func TestUsageSumsStayPositiveAtTheBounds(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	gid := createTestGroup(t, st, 1_000, "auto_round_robin", []MemberInput{{Name: "A", RoleTitle: "x"}, {Name: "B", RoleTitle: "y"}})
	max := MaxReplyUsageTokens
	for i := 0; i < 2; i++ {
		d := detail(t, st, gid, 1_000)
		bot := *d.Group.CurrentTurnBotID
		accepted, _, _, err := st.SubmitBotReplyWithUsage(ctx, tokenOf(d, bot), d.Group.TurnSeq, "hello",
			ReplyUsageInput{Tokens: &UsageTokens{PromptTokens: &max, CompletionTokens: &max}}, 1_000)
		if err != nil || !accepted {
			t.Fatalf("reply %d: accepted=%v err=%v", i, accepted, err)
		}
	}
	d := detail(t, st, gid, 1_000)
	if d.Usage == nil || d.Usage.TotalTokens <= 0 {
		t.Fatalf("group total tokens = %+v; want a positive sum", d.Usage)
	}
	// An oversized reply is refused and does not consume the turn.
	d = detail(t, st, gid, 1_000)
	bot := *d.Group.CurrentTurnBotID
	huge := int64(1) << 62
	accepted, _, _, err := st.SubmitBotReplyWithUsage(ctx, tokenOf(d, bot), d.Group.TurnSeq, "hello",
		ReplyUsageInput{Tokens: &UsageTokens{PromptTokens: &huge}}, 1_001)
	if !errors.Is(err, ErrValidation) || accepted {
		t.Fatalf("oversized reply: accepted=%v err=%v; want ErrValidation", accepted, err)
	}
	if after := detail(t, st, gid, 1_001); after.Group.TurnSeq != d.Group.TurnSeq {
		t.Fatalf("a rejected reply advanced the turn: %d -> %d", d.Group.TurnSeq, after.Group.TurnSeq)
	}
}
