package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Registry schema
// ---------------------------------------------------------------------------

func TestBuiltinTemplatesRegistrySchema(t *testing.T) {
	if err := ValidateBuiltinTemplates(); err != nil {
		t.Fatalf("ValidateBuiltinTemplates: %v", err)
	}
	templates := BuiltinTemplates()
	if len(templates) != 6 {
		t.Fatalf("registry has %d templates; want 6", len(templates))
	}

	arabic := 0
	wantSlugs := map[string]bool{
		"structured-debate":       false,
		"code-review-panel":       false,
		"brainstorm-converge":     false,
		"incident-triage":         false,
		"arabic-majlis-decision":  false,
		"arabic-editorial-review": false,
	}
	seenPersona := map[string]bool{}
	for _, tpl := range templates {
		if _, ok := wantSlugs[tpl.Slug]; !ok {
			t.Fatalf("unexpected template slug %q", tpl.Slug)
		}
		wantSlugs[tpl.Slug] = true

		if tpl.Locale == TemplateLocaleAR {
			arabic++
		}
		if tpl.Locale != TemplateLocaleAR && tpl.Locale != TemplateLocaleEN {
			t.Fatalf("%s: locale %q", tpl.Slug, tpl.Locale)
		}
		if tpl.Name == "" || tpl.Category == "" || tpl.Description == "" || tpl.StarterPrompt == "" {
			t.Fatalf("%s: missing required text", tpl.Slug)
		}
		if tpl.MinMembers < 2 || tpl.MaxMembers > 10 || tpl.MinMembers > tpl.MaxMembers {
			t.Fatalf("%s: member range %d..%d", tpl.Slug, tpl.MinMembers, tpl.MaxMembers)
		}
		if len(tpl.SuggestedPersonas) < 2 || len(tpl.SuggestedPersonas) > 10 {
			t.Fatalf("%s: %d suggested personas", tpl.Slug, len(tpl.SuggestedPersonas))
		}
		if !validTemplateTurnMode(tpl.TurnMode) {
			t.Fatalf("%s: turn mode %q", tpl.Slug, tpl.TurnMode)
		}

		preset := tpl.PolicyPreset
		if preset.MaxRounds < 1 || preset.SpeakerStrategy == "" {
			t.Fatalf("%s: incomplete policy preset", tpl.Slug)
		}
		if preset.RepetitionThreshold <= 0 || preset.RepetitionThreshold > 1 {
			t.Fatalf("%s: repetition threshold %v", tpl.Slug, preset.RepetitionThreshold)
		}
		if preset.NoProgressRounds < 1 {
			t.Fatalf("%s: noProgressRounds %d", tpl.Slug, preset.NoProgressRounds)
		}
		if len(preset.StopRules) == 0 {
			t.Fatalf("%s: no stop rules", tpl.Slug)
		}
		hasNoProgress := false
		for _, r := range preset.StopRules {
			if r == EndReasonNoProgress {
				hasNoProgress = true
			}
			if !IsValidEndReason(r) {
				t.Fatalf("%s: stop rule %q", tpl.Slug, r)
			}
		}
		if !hasNoProgress {
			t.Fatalf("%s: stop rules must include no_progress", tpl.Slug)
		}

		// A verdict_json decision needs the judge rubric; the lighter approval
		// decision of review-mode templates ends on the final reviewer instead.
		if preset.DecisionField == "verdict_json" && !preset.JudgeEnabled {
			t.Fatalf("%s: verdict_json decision without a judge", tpl.Slug)
		}
		if preset.JudgeEnabled && len(preset.JudgeCriteria) == 0 {
			t.Fatalf("%s: judge enabled without criteria", tpl.Slug)
		}

		for _, p := range tpl.SuggestedPersonas {
			if p.Slug == "" || p.Name == "" || p.RoleTitle == "" || p.Stance == "" || p.Style == "" || p.Constraints == "" {
				t.Fatalf("%s: incomplete persona %q", tpl.Slug, p.Slug)
			}
			if seenPersona[p.Slug] {
				t.Fatalf("persona %q appears in more than one template", p.Slug)
			}
			seenPersona[p.Slug] = true
		}
	}
	if arabic != 2 {
		t.Fatalf("registry has %d Arabic templates; want 2", arabic)
	}
	for slug, seen := range wantSlugs {
		if !seen {
			t.Fatalf("missing template %q", slug)
		}
	}

	// The registry must be stable across calls.
	again := BuiltinTemplates()
	for i := range templates {
		if templates[i].Slug != again[i].Slug {
			t.Fatalf("registry order changed at %d: %q vs %q", i, templates[i].Slug, again[i].Slug)
		}
	}
}

func TestBuiltinTemplatesFilterAndGet(t *testing.T) {
	all := FilterBuiltinTemplates("", "")
	if len(all) != 6 {
		t.Fatalf("unfiltered = %d; want 6", len(all))
	}
	ar := FilterBuiltinTemplates("ar", "")
	if len(ar) != 2 {
		t.Fatalf("locale=ar = %d; want 2", len(ar))
	}
	for _, tpl := range ar {
		if tpl.Locale != TemplateLocaleAR {
			t.Fatalf("locale=ar returned %q", tpl.Locale)
		}
	}
	en := FilterBuiltinTemplates("EN", "")
	if len(en) != 4 {
		t.Fatalf("locale=en = %d; want 4", len(en))
	}
	decisions := FilterBuiltinTemplates("", "decision")
	if len(decisions) != 2 {
		t.Fatalf("category=decision = %d; want 2", len(decisions))
	}
	if none := FilterBuiltinTemplates("", "no-such-category"); len(none) != 0 {
		t.Fatalf("unknown category = %d; want 0", len(none))
	}
	tpl, ok := GetBuiltinTemplate("Arabic-Majlis-Decision")
	if !ok || tpl.Locale != TemplateLocaleAR {
		t.Fatalf("GetBuiltinTemplate case-insensitive lookup failed: %v %v", tpl.Slug, ok)
	}
	if _, ok := GetBuiltinTemplate("nope"); ok {
		t.Fatal("GetBuiltinTemplate accepted an unknown slug")
	}
}

func TestBuiltinTemplatesPolicyJSON(t *testing.T) {
	tpl, ok := GetBuiltinTemplate("structured-debate")
	if !ok {
		t.Fatal("missing structured-debate")
	}
	policy := templatePolicyRow(tpl, tpl.PolicyPreset)
	var rules map[string]any
	if err := json.Unmarshal([]byte(policy.EndRulesJSON), &rules); err != nil {
		t.Fatalf("end rules JSON: %v", err)
	}
	if rules["decisionField"] != "verdict_json" {
		t.Fatalf("decisionField = %v; want verdict_json", rules["decisionField"])
	}
	if rules["repetitionThreshold"] != tpl.PolicyPreset.RepetitionThreshold {
		t.Fatalf("repetitionThreshold = %v", rules["repetitionThreshold"])
	}
	if rules["noProgress"] != true {
		t.Fatal("end rules must enable the no_progress stop rule")
	}
	var rubric map[string]any
	if err := json.Unmarshal([]byte(policy.JudgeRubricJSON), &rubric); err != nil {
		t.Fatalf("judge rubric JSON: %v", err)
	}
	if rubric["enabled"] != true || rubric["format"] != "verdict_json" {
		t.Fatalf("judge rubric = %v", rubric)
	}

	// A template without a judge writes no rubric.
	review, _ := GetBuiltinTemplate("code-review-panel")
	if got := templatePolicyRow(review, review.PolicyPreset).JudgeRubricJSON; got != "" {
		t.Fatalf("judge-disabled template wrote a rubric: %q", got)
	}
}

// ---------------------------------------------------------------------------
// Creation
// ---------------------------------------------------------------------------

func TestCreateGroupFromEveryTemplate(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()

	for _, tpl := range BuiltinTemplates() {
		created, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
			TemplateSlug: tpl.Slug,
		}, now)
		if err != nil {
			t.Fatalf("%s: CreateGroupFromTemplate: %v", tpl.Slug, err)
		}
		if created.GroupID == 0 || created.PolicyID == 0 || created.TemplateSlug != tpl.Slug {
			t.Fatalf("%s: unexpected result %+v", tpl.Slug, created)
		}

		d := detail(t, st, created.GroupID, now)
		if d.Group.TemplateSlug != tpl.Slug {
			t.Fatalf("%s: group template slug = %q", tpl.Slug, d.Group.TemplateSlug)
		}
		if d.Group.PolicyID == nil || *d.Group.PolicyID != created.PolicyID {
			t.Fatalf("%s: group policy id = %v; want %d", tpl.Slug, d.Group.PolicyID, created.PolicyID)
		}
		if d.Group.TurnMode != tpl.TurnMode {
			t.Fatalf("%s: turn mode = %q; want %q", tpl.Slug, d.Group.TurnMode, tpl.TurnMode)
		}
		if d.Group.MaxTurns != tpl.PolicyPreset.MaxRounds {
			t.Fatalf("%s: maxTurns = %d; want %d", tpl.Slug, d.Group.MaxTurns, tpl.PolicyPreset.MaxRounds)
		}
		if len(d.Members) != len(tpl.SuggestedPersonas) {
			t.Fatalf("%s: members = %d; want %d", tpl.Slug, len(d.Members), len(tpl.SuggestedPersonas))
		}
		for i, m := range d.Members {
			persona := tpl.SuggestedPersonas[i]
			if m.PersonaID == nil {
				t.Fatalf("%s: member %s has no persona", tpl.Slug, m.BotID)
			}
			if m.RoleTitle != persona.RoleTitle {
				t.Fatalf("%s: member %s role = %q; want %q", tpl.Slug, m.BotID, m.RoleTitle, persona.RoleTitle)
			}
			if !strings.Contains(m.RolePrompt, persona.Stance) {
				t.Fatalf("%s: member prompt misses the persona stance: %q", tpl.Slug, m.RolePrompt)
			}
			p, err := st.GetPersona(ctx, *m.PersonaID)
			if err != nil {
				t.Fatalf("%s: GetPersona: %v", tpl.Slug, err)
			}
			if !p.IsBuiltin {
				t.Fatalf("%s: persona %q is not builtin", tpl.Slug, p.Slug)
			}
			if p.Slug != persona.Slug {
				t.Fatalf("%s: persona slug = %q; want %q", tpl.Slug, p.Slug, persona.Slug)
			}
		}

		policy, err := st.GetPolicy(ctx, created.PolicyID)
		if err != nil {
			t.Fatalf("%s: GetPolicy: %v", tpl.Slug, err)
		}
		if policy.SpeakerStrategy != tpl.PolicyPreset.SpeakerStrategy {
			t.Fatalf("%s: speaker strategy = %q", tpl.Slug, policy.SpeakerStrategy)
		}
		if policy.MaxRounds != tpl.PolicyPreset.MaxRounds {
			t.Fatalf("%s: max rounds = %d", tpl.Slug, policy.MaxRounds)
		}
		if !strings.Contains(policy.EndRulesJSON, "no_progress") {
			t.Fatalf("%s: policy end rules miss no_progress: %q", tpl.Slug, policy.EndRulesJSON)
		}
	}

	// Built-in personas are created once and shared by idempotent re-creation.
	groups, err := st.ListGroups(ctx, now)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 6 {
		t.Fatalf("groups = %d; want 6", len(groups))
	}
	before, _ := st.ListPersonas(ctx)
	again, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
		TemplateSlug: "structured-debate",
	}, now)
	if err != nil {
		t.Fatalf("second structured-debate: %v", err)
	}
	after, _ := st.ListPersonas(ctx)
	if len(after) != len(before) {
		t.Fatalf("personas grew from %d to %d; built-in personas must be idempotent", len(before), len(after))
	}
	if again.PolicyID == 0 || again.GroupID == 0 {
		t.Fatal("second creation returned empty ids")
	}
}

func TestCreateGroupFromTemplateIsAtomic(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()

	// 1. Unknown template: nothing is written.
	if _, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{TemplateSlug: "ghost"}, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown template err = %v; want ErrNotFound", err)
	}

	// 2. A bad override fails after the personas were written
	// inside the transaction; the rollback must leave no orphan row.
	bad := int64(0)
	_, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
		TemplateSlug: "incident-triage",
		Override:     &TemplatePolicyOverride{MaxRounds: &bad},
	}, now)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("bad override err = %v; want ErrValidation", err)
	}

	// 3. An unknown persona inside the assignment list rolls back too.
	_, err = st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
		TemplateSlug: "incident-triage",
		Members: []TemplateMemberAssignment{
			{PersonaSlug: "incident-commander"},
			{PersonaSlug: "not-a-persona"},
		},
	}, now)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("unknown persona err = %v; want ErrValidation", err)
	}

	groups, err := st.ListGroups(ctx, now)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 0 {
		t.Fatalf("groups = %d; want 0 after rolled-back creates", len(groups))
	}
	personas, err := st.ListPersonas(ctx)
	if err != nil {
		t.Fatalf("ListPersonas: %v", err)
	}
	if len(personas) != 0 {
		t.Fatalf("personas = %d; want 0 after rolled-back creates", len(personas))
	}
	policies, err := st.ListPolicies(ctx)
	if err != nil {
		t.Fatalf("ListPolicies: %v", err)
	}
	if len(policies) != 0 {
		t.Fatalf("policies = %d; want 0 after rolled-back creates", len(policies))
	}
}

func TestCreateGroupFromTemplateOverridesAndHumanMember(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()

	rounds := int64(5)
	threshold := 0.4
	created, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
		TemplateSlug: "arabic-editorial-review",
		Name:         "مراجعة النص التسويقي",
		Topic:        "النص: افتح المتجر اليوم.",
		Override: &TemplatePolicyOverride{
			MaxRounds:           &rounds,
			RepetitionThreshold: &threshold,
		},
		Members: []TemplateMemberAssignment{
			{PersonaSlug: "editorial-proofreader"},
			{PersonaSlug: "editorial-stylist", Name: "المحرر الثاني"},
			{PersonaSlug: "editorial-fact-checker", MemberType: "human"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroupFromTemplate: %v", err)
	}

	d := detail(t, st, created.GroupID, now)
	if d.Group.Name != "مراجعة النص التسويقي" {
		t.Fatalf("group name = %q", d.Group.Name)
	}
	if d.Group.MaxTurns != rounds {
		t.Fatalf("maxTurns = %d; want %d", d.Group.MaxTurns, rounds)
	}
	if d.Group.Topic != "النص: افتح المتجر اليوم." {
		t.Fatalf("topic = %q", d.Group.Topic)
	}
	var human *Member
	for i := range d.Members {
		if d.Members[i].MemberType == "human" {
			human = &d.Members[i]
		}
		if d.Members[i].Name == "المحرر الثاني" && d.Members[i].RoleTitle != "تحرير الأسلوب" {
			t.Fatalf("override name changed the template role: %q", d.Members[i].RoleTitle)
		}
	}
	if human == nil {
		t.Fatal("human member was not stored")
	}
	policy, err := st.GetPolicy(ctx, *d.Group.PolicyID)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if policy.MaxRounds != rounds {
		t.Fatalf("policy max rounds = %d; want %d", policy.MaxRounds, rounds)
	}
	if !strings.Contains(policy.EndRulesJSON, "0.4") {
		t.Fatalf("policy end rules miss the repetition override: %s", policy.EndRulesJSON)
	}
}

// TestTemplatePolicyDrivesARealCycle creates a template group whose members are
// mocks and runs a full turn cycle end to end on the template policy.
func TestTemplatePolicyDrivesARealCycle(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	zero := int64(0)

	tpl, ok := GetBuiltinTemplate("structured-debate")
	if !ok {
		t.Fatal("missing structured-debate")
	}
	members := make([]TemplateMemberAssignment, len(tpl.SuggestedPersonas))
	for i, p := range tpl.SuggestedPersonas {
		members[i] = TemplateMemberAssignment{PersonaSlug: p.Slug, IsMock: true}
	}
	created, err := st.CreateGroupFromTemplate(ctx, CreateGroupFromTemplateInput{
		TemplateSlug: tpl.Slug,
		Topic:        "Should the panel ship weekly?",
		MockDelaySec: &zero,
		Members:      members,
	}, now)
	if err != nil {
		t.Fatalf("CreateGroupFromTemplate: %v", err)
	}

	// Each detail read applies the due mock reply, so three reads advance three
	// turns on the template's policy-driven group.
	clock := now
	for i := 0; i < 3; i++ {
		clock += 1000
		d := detail(t, st, created.GroupID, clock)
		if d.Group.Status == "completed" || d.Group.Status == "stopped" {
			t.Fatalf("group ended after %d turns", i)
		}
	}
	d := detail(t, st, created.GroupID, clock+1000)
	if len(d.Messages) < 3 {
		t.Fatalf("messages = %d; want at least 3 turns of mock dialogue", len(d.Messages))
	}
	for _, m := range d.Messages {
		if m.SenderBotID == "" || m.Content == "" {
			t.Fatalf("empty message in the template cycle: %+v", m)
		}
	}

	// The run ledger is attached to the policy and the group row.
	runs, err := st.ListRuns(ctx, created.GroupID, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("no run recorded for the template group")
	}
	if runs[len(runs)-1].PolicyID == nil {
		t.Fatal("run has no policy id")
	}

	// The JSONL export carries the template slug.
	raw, err := st.BuildRoomEventsJSONL(ctx, created.GroupID)
	if err != nil {
		t.Fatalf("BuildRoomEventsJSONL: %v", err)
	}
	if !strings.Contains(string(raw), `"templateSlug":"structured-debate"`) {
		t.Fatalf("export misses the template slug:\n%s", string(raw))
	}
}
