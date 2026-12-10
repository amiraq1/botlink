package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestDialectMigrationV20GroupTemplates checks the v20 migration on SQLite and,
// when TEST_POSTGRES_DSN is set, on PostgreSQL.
func TestDialectMigrationV20GroupTemplates(t *testing.T) {
	openDualStores(t, func(t *testing.T, st *Store, engine string) {
		ctx := context.Background()
		var version int
		if err := st.readExec().QueryRowContext(ctx,
			"SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
			t.Fatalf("[%s] read schema version: %v", engine, err)
		}
		if version != CurrentSchemaVersion {
			t.Fatalf("[%s] schema version = %d; want %d", engine, version, CurrentSchemaVersion)
		}
		if CurrentSchemaVersion != 20 {
			t.Fatalf("CurrentSchemaVersion = %d; want 20", CurrentSchemaVersion)
		}

		// The column exists and is nullable, so an existing custom group keeps
		// an empty template slug.
		gid, err := st.CreateGroup(ctx, CreateGroupInput{
			Name: "Legacy Custom", TurnMode: "auto_round_robin", MaxTurns: 4,
			Members: []MemberInput{{Name: "A"}, {Name: "B"}},
		}, 1_000)
		if err != nil {
			t.Fatalf("[%s] CreateGroup: %v", engine, err)
		}
		g, err := st.GetGroup(ctx, gid)
		if err != nil {
			t.Fatalf("[%s] GetGroup: %v", engine, err)
		}
		if g.TemplateSlug != "" {
			t.Fatalf("[%s] custom group template slug = %q; want empty", engine, g.TemplateSlug)
		}

		var nullable string
		if err := st.readExec().QueryRowContext(ctx,
			"SELECT COALESCE(template_slug, 'NULL') FROM groups WHERE id = ?", gid).Scan(&nullable); err != nil {
			t.Fatalf("[%s] read template_slug: %v", engine, err)
		}
		if nullable != "NULL" {
			t.Fatalf("[%s] custom group template_slug = %q; want SQL NULL", engine, nullable)
		}
	})
}

// TestDualEngineCreateGroupFromTemplate runs every template on both engines and
// proves the create path is atomic on each one.
func TestDualEngineCreateGroupFromTemplate(t *testing.T) {
	openDualStores(t, func(t *testing.T, st *Store, engine string) {
		ctx := context.Background()
		now := int64(2_000_000)

		count := func(table string) int {
			t.Helper()
			var n int
			if err := st.readExec().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
				t.Fatalf("[%s] count %s: %v", engine, table, err)
			}
			return n
		}
		groupsBefore, policiesBefore, personasBefore := count("groups"), count("policies"), count("personas")

		for _, tpl := range BuiltinTemplates() {
			created, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
				TemplateSlug: tpl.Slug,
			}, now)
			if err != nil {
				t.Fatalf("[%s] %s: CreateGroupFromTemplate: %v", engine, tpl.Slug, err)
			}
			if created.TemplateSlug != tpl.Slug {
				t.Fatalf("[%s] %s: template slug = %q", engine, tpl.Slug, created.TemplateSlug)
			}
			g, err := st.GetGroup(ctx, created.GroupID)
			if err != nil {
				t.Fatalf("[%s] %s: GetGroup: %v", engine, tpl.Slug, err)
			}
			if g.TemplateSlug != tpl.Slug {
				t.Fatalf("[%s] %s: stored template slug = %q", engine, tpl.Slug, g.TemplateSlug)
			}
			if g.PolicyID == nil || *g.PolicyID != created.PolicyID {
				t.Fatalf("[%s] %s: policy id mismatch", engine, tpl.Slug)
			}
		}

		groupCount, policyCount, personaCount := count("groups"), count("policies"), count("personas")
		if groupCount-groupsBefore != 6 || policyCount-policiesBefore != 6 {
			t.Fatalf("[%s] deltas groups=%d policies=%d; want 6/6",
				engine, groupCount-groupsBefore, policyCount-policiesBefore)
		}
		// The 18 built-in personas are either all created now or already present
		// from an earlier test that shares the PostgreSQL database.
		personaDelta := personaCount - personasBefore
		if personaDelta != 0 && personaDelta != 18 {
			t.Fatalf("[%s] persona delta = %d; want 0 or 18", engine, personaDelta)
		}
		again, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
			TemplateSlug: "structured-debate",
		}, now+5)
		if err != nil {
			t.Fatalf("[%s] second create: %v", engine, err)
		}
		if got := count("personas"); got != personaCount {
			t.Fatalf("[%s] personas grew on re-create: %d -> %d", engine, personaCount, got)
		}
		if got := count("groups"); got != groupCount+1 {
			t.Fatalf("[%s] groups = %d; want %d", engine, got, groupCount+1)
		}
		g, err := st.GetGroup(ctx, again.GroupID)
		if err != nil || g.TemplateSlug != "structured-debate" {
			t.Fatalf("[%s] second group template slug = %q, %v", engine, g.TemplateSlug, err)
		}

		// Atomic rollback on PostgreSQL too.
		bad := int64(0)
		if _, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
			TemplateSlug: "arabic-majlis-decision",
			Override:     &TemplatePolicyOverride{MaxRounds: &bad},
		}, now+10); err == nil || !strings.Contains(err.Error(), "maxRounds") {
			t.Fatalf("[%s] bad override err = %v", engine, err)
		}
		if after := count("groups"); after != groupCount+1 {
			t.Fatalf("[%s] groups after rollback = %d; want %d", engine, after, groupCount+1)
		}
		if after := count("policies"); after != policyCount+1 {
			t.Fatalf("[%s] policies after rollback = %d; want %d", engine, after, policyCount+1)
		}
	})
}

// TestRestorePreV20BackupArchive restores an archive written by the schema-19
// code (no templateSlug key, schemaVersion 19) on both engines.
func TestRestorePreV20BackupArchive(t *testing.T) {
	openDualStores(t, func(t *testing.T, st *Store, engine string) {
		ctx := context.Background()
		const pass = "pre-v20 restore passphrase"
		now := time.Now().UnixMilli()

		created, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
			TemplateSlug: "code-review-panel",
			Name:         "Review Panel",
			Topic:        "Review the diff",
		}, now)
		if err != nil {
			t.Fatalf("[%s] seed template group: %v", engine, err)
		}

		archive, err := st.ExportBackup(ctx, pass, now)
		if err != nil {
			t.Fatalf("[%s] ExportBackup: %v", engine, err)
		}
		plain, err := OpenBackupEnvelope(archive, pass)
		if err != nil {
			t.Fatalf("[%s] OpenBackupEnvelope: %v", engine, err)
		}

		// Rewrite the snapshot the way a pre-v20 binary wrote it.
		var snap map[string]any
		if err := json.Unmarshal(plain, &snap); err != nil {
			t.Fatalf("[%s] unmarshal snapshot: %v", engine, err)
		}
		snap["schemaVersion"] = 19
		groups, _ := snap["groups"].([]any)
		if len(groups) != 1 {
			t.Fatalf("[%s] snapshot groups = %d", engine, len(groups))
		}
		row, _ := groups[0].(map[string]any)
		if _, ok := row["templateSlug"]; !ok {
			t.Fatalf("[%s] new archive is missing templateSlug; the test needs a current archive", engine)
		}
		delete(row, "templateSlug")

		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("[%s] marshal snapshot: %v", engine, err)
		}
		oldArchive, err := SealBackupEnvelope(raw, pass)
		if err != nil {
			t.Fatalf("[%s] SealBackupEnvelope: %v", engine, err)
		}

		if _, err := st.RestoreBackup(ctx, oldArchive, pass, now); err != nil {
			t.Fatalf("[%s] restore pre-v20 archive: %v", engine, err)
		}

		g, err := st.GetGroup(ctx, created.GroupID)
		if err != nil {
			t.Fatalf("[%s] GetGroup after restore: %v", engine, err)
		}
		if g.Name != "Review Panel" {
			t.Fatalf("[%s] restored group name = %q", engine, g.Name)
		}
		if g.TemplateSlug != "" {
			t.Fatalf("[%s] pre-v20 group template slug = %q; want empty", engine, g.TemplateSlug)
		}

		// A new template group can still be created on the restored database.
		if _, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
			TemplateSlug: "brainstorm-converge",
		}, now+1); err != nil {
			t.Fatalf("[%s] create after restore: %v", engine, err)
		}
	})
}
