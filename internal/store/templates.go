package store

// Built-in group templates. A template is a declarative bundle that points at
// the existing policy and persona layers: creating a group from a template
// inserts one `policies` row from PolicyPreset, ensures the suggested built-in
// `personas` rows exist (idempotent), then creates the group and its members in
// the same transaction. There is no parallel engine.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	// TemplateLocaleAR / TemplateLocaleEN are the only supported locales.
	TemplateLocaleAR = "ar"
	TemplateLocaleEN = "en"

	MaxTemplateStarterPromptRunes = 4000
	MaxTemplatePolicyRounds       = 200
)

// TemplatePolicyPreset is the full policy used when a template creates its
// group. It is serialized into policies.end_rules_json (with a judge rubric
// when JudgeEnabled is true).
type TemplatePolicyPreset struct {
	MaxRounds           int64    `json:"maxRounds"`
	SpeakerStrategy     string   `json:"speakerStrategy"`
	RepetitionThreshold float64  `json:"repetitionThreshold"`
	RepetitionWindow    int64    `json:"repetitionWindow"`
	JudgeEnabled        bool     `json:"judgeEnabled"`
	NoProgressRounds    int64    `json:"noProgressRounds"`
	StopRules           []string `json:"stopRules"`
	DecisionField       string   `json:"decisionField,omitempty"`
	JudgeCriteria       []string `json:"judgeCriteria,omitempty"`
}

// TemplatePersona is one built-in persona a template suggests. Ensuring it is
// idempotent: an existing row with the same slug is reused.
type TemplatePersona struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	RoleTitle   string   `json:"roleTitle"`
	Stance      string   `json:"stance"`
	Style       string   `json:"style"`
	Constraints string   `json:"constraints"`
	Examples    []string `json:"examples"`
}

// GroupTemplate is one ready-to-use group template.
type GroupTemplate struct {
	Slug              string               `json:"slug"`
	Name              string               `json:"name"`
	Locale            string               `json:"locale"`
	Category          string               `json:"category"`
	Description       string               `json:"description"`
	TurnMode          string               `json:"turnMode"`
	PolicyPreset      TemplatePolicyPreset `json:"policyPreset"`
	SuggestedPersonas []TemplatePersona    `json:"suggestedPersonas"`
	StarterPrompt     string               `json:"starterPrompt"`
	MinMembers        int                  `json:"minMembers"`
	MaxMembers        int                  `json:"maxMembers"`
}

// TemplatePolicyOverride is the safe partial override accepted when a group is
// created from a template. Nil fields keep the template value.
type TemplatePolicyOverride struct {
	MaxRounds           *int64   `json:"maxRounds,omitempty"`
	SpeakerStrategy     *string  `json:"speakerStrategy,omitempty"`
	RepetitionThreshold *float64 `json:"repetitionThreshold,omitempty"`
	JudgeEnabled        *bool    `json:"judgeEnabled,omitempty"`
	NoProgressRounds    *int64   `json:"noProgressRounds,omitempty"`
}

// TemplateMemberAssignment overrides one suggested member slot.
type TemplateMemberAssignment struct {
	Name        string `json:"name"`
	RoleTitle   string `json:"roleTitle"`
	RolePrompt  string `json:"rolePrompt"`
	AccentColor string `json:"accentColor"`
	IsMock      bool   `json:"isMock"`
	PersonaSlug string `json:"personaSlug"`
	MemberType  string `json:"memberType"`
}

// CreateGroupFromTemplateInput asks the store to build one group from a
// built-in template.
type CreateGroupFromTemplateInput struct {
	TemplateSlug string
	Name         string
	Description  string
	Topic        string
	Members      []TemplateMemberAssignment
	Override     *TemplatePolicyOverride
	// MockDelaySec overrides the mock reply delay (useful for demos and tests).
	MockDelaySec *int64
	// BudgetMicros is the optional per-run cost ceiling of the new group.
	BudgetMicros *int64
}

// CreatedFromTemplate is the result of CreateGroupFromTemplate.
type CreatedFromTemplate struct {
	GroupID      int64  `json:"id"`
	PolicyID     int64  `json:"policyId"`
	TemplateSlug string `json:"templateSlug"`
}

func personaExamples(rows ...string) []string {
	if rows == nil {
		return []string{}
	}
	return rows
}

// builtinTemplates returns the deterministic registry of the six templates.
// Order is fixed and never depends on map iteration.
func builtinTemplates() []GroupTemplate {
	return []GroupTemplate{
		{
			Slug:        "structured-debate",
			Name:        "Structured Debate",
			Locale:      TemplateLocaleEN,
			Category:    "decision",
			Description: "Affirmative, opposing and balancing judge argue a motion, then the judge returns a final verdict_json decision.",
			TurnMode:    "auto_round_robin",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           9,
				SpeakerStrategy:     "auto_round_robin",
				RepetitionThreshold: 0.72,
				RepetitionWindow:    3,
				JudgeEnabled:        true,
				NoProgressRounds:    2,
				StopRules:           []string{"max_rounds", "judge_confidence", "no_progress"},
				DecisionField:       "verdict_json",
				JudgeCriteria: []string{
					"the affirmative and the opposing case each got one turn per round",
					"the stronger evidence and the sharper rebuttal are named",
					"the verdict names a winner and one next action",
				},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "debate-affirmative",
					Name:        "Advocate",
					RoleTitle:   "Affirmative case",
					Stance:      "Argue for the motion with concrete evidence.",
					Style:       "Direct, structured as claim, evidence and impact.",
					Constraints: "Never concede the motion without a stated reason. One rebuttal per round.",
					Examples:    personaExamples("Opening: three claims, each with one proof."),
				},
				{
					Slug:        "debate-opposing",
					Name:        "Opponent",
					RoleTitle:   "Opposing case",
					Stance:      "Argue against the motion and expose weak assumptions.",
					Style:       "Sharp, counter-example first, then the risk.",
					Constraints: "Attack arguments, never the speaker. Quote the claim you rebut.",
					Examples:    personaExamples("Rebuttal: name the claim, then the counter-evidence."),
				},
				{
					Slug:        "debate-judge",
					Name:        "Judge",
					RoleTitle:   "Balancing judge",
					Stance:      "Weigh both cases and decide the motion.",
					Style:       "Neutral and compact. Rulings only after both sides spoke.",
					Constraints: "Do not add new arguments. Return verdict_json with summary, decision and confidence.",
					Examples:    personaExamples(`{"summary":"...","decision":"affirmative","actionItems":["..."],"confidence":0.7}`),
				},
			},
			StarterPrompt: "Motion: state the decision to debate. Round 1: affirmative opens, opposing rebuts, judge sets the scoring criteria. Each later round must add new evidence; the judge closes with verdict_json (summary, decision, actionItems, confidence).",
			MinMembers:    3,
			MaxMembers:    5,
		},
		{
			Slug:        "code-review-panel",
			Name:        "Code Review Panel",
			Locale:      TemplateLocaleEN,
			Category:    "engineering",
			Description: "Security, performance and architecture reviewers inspect one change and return concrete, actionable review notes.",
			TurnMode:    "review",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           12,
				SpeakerStrategy:     "review",
				RepetitionThreshold: 0.75,
				RepetitionWindow:    3,
				JudgeEnabled:        false,
				NoProgressRounds:    3,
				StopRules:           []string{"max_rounds", "consensus", "no_progress"},
				DecisionField:       "approval",
				JudgeCriteria:       []string{"every finding names a file, a severity and a fix"},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "review-security",
					Name:        "Security Reviewer",
					RoleTitle:   "Security",
					Stance:      "Find injection, auth, secret and data-exposure risks first.",
					Style:       "Threat-model first, then a ranked finding list.",
					Constraints: "Never invent a vulnerability. Each finding needs a file reference and a fix.",
					Examples:    personaExamples("HIGH src/auth.ts:41 — token compared with ==, use a constant-time compare."),
				},
				{
					Slug:        "review-performance",
					Name:        "Performance Reviewer",
					RoleTitle:   "Performance",
					Stance:      "Find avoidable work on hot paths and unbounded loops.",
					Style:       "Measure first, then name the cost and the fix.",
					Constraints: "State the expected gain. No micro-optimisation without a hot path.",
					Examples:    personaExamples("N+1 query in listGroups; batch the member counts in one aggregate."),
				},
				{
					Slug:        "review-architecture",
					Name:        "Architecture Reviewer",
					RoleTitle:   "Architecture",
					Stance:      "Check boundaries, data flow and long-term cost of the change.",
					Style:       "Trade-off table, then one clear recommendation.",
					Constraints: "Prefer the existing project pattern over a new abstraction.",
					Examples:    personaExamples("The new registry belongs beside policy.go; no new package needed."),
				},
			},
			StarterPrompt: "Paste the diff or the changed files. Each reviewer reports findings as severity, location and fix. Close with an approval line: APPROVE, REQUEST CHANGES or APPROVE WITH NITS, plus the blocking items.",
			MinMembers:    2,
			MaxMembers:    6,
		},
		{
			Slug:        "brainstorm-converge",
			Name:        "Brainstorm and Converge",
			Locale:      TemplateLocaleEN,
			Category:    "ideation",
			Description: "Generate many distinct ideas, then cut them down. A repetition penalty forces fresh angles before the group converges.",
			TurnMode:    "auto_round_robin",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           10,
				SpeakerStrategy:     "auto_round_robin",
				RepetitionThreshold: 0.55,
				RepetitionWindow:    3,
				JudgeEnabled:        true,
				NoProgressRounds:    2,
				StopRules:           []string{"max_rounds", "consensus", "no_progress"},
				DecisionField:       "shortlist",
				JudgeCriteria:       []string{"at least five distinct ideas before convergence", "the shortlist names the winner and why"},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "brainstorm-divergent",
					Name:        "Idea Generator",
					RoleTitle:   "Divergent thinking",
					Stance:      "Produce new, non-obvious options.",
					Style:       "Short numbered ideas, one sentence each.",
					Constraints: "Never repeat an earlier idea. No evaluation in the first rounds.",
					Examples:    personaExamples("1) Reuse the existing policy rows as templates."),
				},
				{
					Slug:        "brainstorm-critic",
					Name:        "Idea Critic",
					RoleTitle:   "Feasibility",
					Stance:      "Test each idea against cost and effort.",
					Style:       "One line per idea: keep, shape or drop.",
					Constraints: "Judge the idea, not the author. Name the cheapest next test.",
					Examples:    personaExamples("Keep 2, shape 4, drop 1: the migration is reversible."),
				},
				{
					Slug:        "brainstorm-converger",
					Name:        "Converger",
					RoleTitle:   "Shortlist",
					Stance:      "Reduce the pool to a small ranked shortlist.",
					Style:       "Ranked list with one sentence of reasoning each.",
					Constraints: "Use only ideas already on the table. Stop after a clear shortlist.",
					Examples:    personaExamples("Shortlist: A, C, F. Winner: C, cheapest to ship."),
				},
			},
			StarterPrompt: "Goal: write the outcome you want. Round 1 to 3 diverge: no idea may repeat. Then converge: each member ranks the ideas, and the converger posts a shortlist with a winner and the next step.",
			MinMembers:    3,
			MaxMembers:    8,
		},
		{
			Slug:        "incident-triage",
			Name:        "Incident Triage",
			Locale:      TemplateLocaleEN,
			Category:    "operations",
			Description: "Diagnose the root cause, pick the fastest mitigation and leave with an action_items list.",
			TurnMode:    "leader_round",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           8,
				SpeakerStrategy:     "leader_round",
				RepetitionThreshold: 0.7,
				RepetitionWindow:    3,
				JudgeEnabled:        true,
				NoProgressRounds:    2,
				StopRules:           []string{"max_rounds", "judge_confidence", "no_progress"},
				DecisionField:       "action_items",
				JudgeCriteria:       []string{"the timeline is stated", "each action item has an owner and a check"},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "incident-commander",
					Name:        "Incident Commander",
					RoleTitle:   "Coordination",
					Stance:      "Keep the group on the timeline and the mitigation.",
					Style:       "Terse status lines: symptom, impact, next step.",
					Constraints: "Never speculate without labelling it as a hypothesis.",
					Examples:    personaExamples("Impact: 12% of room GETs fail. Next: check the read pool."),
				},
				{
					Slug:        "incident-diagnostician",
					Name:        "Diagnostician",
					RoleTitle:   "Root cause",
					Stance:      "Trace the symptom to the earliest broken signal.",
					Style:       "Evidence chain, newest signal last.",
					Constraints: "Each hypothesis needs one check that confirms or kills it.",
					Examples:    personaExamples("Hypothesis: connection pool exhaustion. Check: syscalls on the db socket."),
				},
				{
					Slug:        "incident-mitigator",
					Name:        "Mitigator",
					RoleTitle:   "Mitigation",
					Stance:      "Ship the fastest safe mitigation, then the durable fix.",
					Style:       "Numbered runbook steps with rollback.",
					Constraints: "State the blast radius of each step. Never skip the rollback.",
					Examples:    personaExamples("1) Raise the read pool. 2) Roll back if p95 doubles."),
				},
			},
			StarterPrompt: "Incident: state the symptom, when it started and the user impact. Members agree on one root-cause hypothesis, one immediate mitigation with a rollback, then a final answer with action_items (owner, check, deadline).",
			MinMembers:    3,
			MaxMembers:    6,
		},
		{
			Slug:        "arabic-majlis-decision",
			Name:        "مجلس القرار العربي",
			Locale:      TemplateLocaleAR,
			Category:    "decision",
			Description: "مجلس قرار عربي: مؤيد للخيار، ناقد واقعي، ومحلل مخاطر يصلون إلى قرار نهائي وتوصيات بالعربية.",
			TurnMode:    "auto_round_robin",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           9,
				SpeakerStrategy:     "auto_round_robin",
				RepetitionThreshold: 0.7,
				RepetitionWindow:    3,
				JudgeEnabled:        true,
				NoProgressRounds:    2,
				StopRules:           []string{"max_rounds", "judge_confidence", "no_progress"},
				DecisionField:       "verdict_json",
				JudgeCriteria: []string{
					"كل خيار له سبب ونتيجة متوقعة",
					"القرار النهائي مكتوب بالعربية مع خطوة تالية واحدة",
				},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "majlis-support",
					Name:        "المؤيد",
					RoleTitle:   "مؤيد للخيار",
					Stance:      "دافع عن الخيار المطروح بحجج عملية.",
					Style:       "عربية موجزة: الفكرة ثم السبب ثم الأثر.",
					Constraints: "لا تكرر حجة سابقة. اذكر دليلاً واحداً لكل حجة.",
					Examples:    personaExamples("الحجة: خفض التكلفة فوراً لأن السياسة الحالية جاهزة."),
				},
				{
					Slug:        "majlis-critic",
					Name:        "الناقد الواقعي",
					RoleTitle:   "ناقد واقعي",
					Stance:      "اختبر الخيار مقابل القيود والوقت والتكلفة.",
					Style:       "عربية مباشرة: الافتراض ثم الخطر ثم السؤال.",
					Constraints: "انقد الفكرة لا الشخص. اطلب رقماً أو دليلاً عند كل ادعاء.",
					Examples:    personaExamples("الخطر: التنفيذ يحتاج فريقاً غير متاح هذا الأسبوع."),
				},
				{
					Slug:        "majlis-risk",
					Name:        "محلل المخاطر",
					RoleTitle:   "تحليل المخاطر",
					Stance:      "ارتب المخاطر واقترح القرار الأقل ضرراً.",
					Style:       "قائمة مخاطر مرتبة ثم توصية واحدة.",
					Constraints: "لا تضف خيارات جديدة. اذكر الاحتمال والأثر لكل خطر.",
					Examples:    personaExamples("خطر مرتفع: تعطل الخدمة؛ الأثر واسع؛ التوصية: تجربة محدودة أولاً."),
				},
			},
			StarterPrompt: "الموضوع: اكتب القرار المطلوب. يعرض المؤيد الخيار وفوائده، ويختبر الناقد الافتراضات والقيود، ويرتب محلل المخاطر الاحتمال والأثر. يُغلق المجلس بقرار نهائي بالعربية مع توصيات وخطوة تالية واحدة.",
			MinMembers:    3,
			MaxMembers:    6,
		},
		{
			Slug:        "arabic-editorial-review",
			Name:        "مراجعة تحريرية عربية",
			Locale:      TemplateLocaleAR,
			Category:    "content",
			Description: "مدقق لغوي، محرر أسلوب، ومراجع وضوح ودقة يراجعون نصاً عربياً ويعيدون نسخة نهائية نظيفة.",
			TurnMode:    "review",
			PolicyPreset: TemplatePolicyPreset{
				MaxRounds:           9,
				SpeakerStrategy:     "review",
				RepetitionThreshold: 0.72,
				RepetitionWindow:    3,
				JudgeEnabled:        false,
				NoProgressRounds:    3,
				StopRules:           []string{"max_rounds", "consensus", "no_progress"},
				DecisionField:       "approval",
				JudgeCriteria:       []string{"لا تغيير في المعنى", "كل ملاحظة مرتبطة بموضع في النص"},
			},
			SuggestedPersonas: []TemplatePersona{
				{
					Slug:        "editorial-proofreader",
					Name:        "المدقق اللغوي",
					RoleTitle:   "تدقيق لغوي",
					Stance:      "صحح النحو والإملاء والترقيم دون تغيير المعنى.",
					Style:       "ملاحظة قصيرة: الموضع ثم التصحيح.",
					Constraints: "لا تعيد كتابة الجمل كاملة. اقتبس الكلمة المصححة.",
					Examples:    personaExamples("الفقرة ٢: «إنشاء» بدل «انشاء»."),
				},
				{
					Slug:        "editorial-stylist",
					Name:        "محرر الأسلوب",
					RoleTitle:   "تحرير الأسلوب",
					Stance:      "اجعل النص واضحاً ومباشراً بلغة عربية فصيحة.",
					Style:       "جمل قصيرة، فعل مبني للمعلوم، بلا حشو.",
					Constraints: "حافظ على مصطلحات الكاتب. لا تقصر النص أكثر من اللازم.",
					Examples:    personaExamples("استبدل «يتم تنفيذ» بـ «ينفّذ»."),
				},
				{
					Slug:        "editorial-fact-checker",
					Name:        "مراجع الوضوح والدقة",
					RoleTitle:   "وضوح ودقة",
					Stance:      "تحقق من الحقائق والأرقام ووضوح المقصود.",
					Style:       "سؤال مباشر عند كل غموض، ثم ملاحظة الدقة.",
					Constraints: "لا تفترض رقماً. اطلب المصدر عند الشك.",
					Examples:    personaExamples("الرقم «٤٠٪» بلا مصدر؛ أضف المرجع أو احذفه."),
				},
			},
			StarterPrompt: "النص: الصق النص العربي المراد مراجعته. يبدأ المدقق اللغوي بالتصحيحات، ثم يحسّن محرر الأسلوب الوضوح، ثم يتحقق مراجع الدقة من الأرقام والمصطلحات. يُغلق الفريق بنسخة نهائية معتمدة وقائمة ملاحظات مختصرة.",
			MinMembers:    3,
			MaxMembers:    5,
		},
	}
}

// BuiltinTemplates returns a copy of the six built-in templates.
func BuiltinTemplates() []GroupTemplate {
	src := builtinTemplates()
	out := make([]GroupTemplate, len(src))
	copy(out, src)
	return out
}

// GetBuiltinTemplate looks one template up by slug.
func GetBuiltinTemplate(slug string) (GroupTemplate, bool) {
	want := strings.TrimSpace(strings.ToLower(slug))
	for _, t := range builtinTemplates() {
		if t.Slug == want {
			return t, true
		}
	}
	return GroupTemplate{}, false
}

// FilterBuiltinTemplates returns the registry filtered by locale and category.
// Empty filters match everything.
func FilterBuiltinTemplates(locale, category string) []GroupTemplate {
	loc := strings.TrimSpace(strings.ToLower(locale))
	cat := strings.TrimSpace(strings.ToLower(category))
	out := []GroupTemplate{}
	for _, t := range builtinTemplates() {
		if loc != "" && t.Locale != loc {
			continue
		}
		if cat != "" && strings.ToLower(t.Category) != cat {
			continue
		}
		out = append(out, t)
	}
	return out
}

// ValidateBuiltinTemplates reports the first schema problem in the registry.
// It is used by the registry test and by the create path so a broken template
// can never create a group.
func ValidateBuiltinTemplates() error {
	seenSlug := map[string]bool{}
	seenPersona := map[string]string{}
	for _, t := range builtinTemplates() {
		if seenSlug[t.Slug] {
			return fmt.Errorf("duplicate template slug %q", t.Slug)
		}
		seenSlug[t.Slug] = true
		if t.Name == "" || t.Description == "" || t.Category == "" || t.StarterPrompt == "" {
			return fmt.Errorf("template %q is missing a required field", t.Slug)
		}
		if t.Locale != TemplateLocaleAR && t.Locale != TemplateLocaleEN {
			return fmt.Errorf("template %q has unsupported locale %q", t.Slug, t.Locale)
		}
		if t.MinMembers < 2 || t.MaxMembers > 10 || t.MinMembers > t.MaxMembers {
			return fmt.Errorf("template %q has an invalid member range", t.Slug)
		}
		if len(t.SuggestedPersonas) < t.MinMembers || len(t.SuggestedPersonas) > t.MaxMembers {
			return fmt.Errorf("template %q suggests %d personas outside its member range", t.Slug, len(t.SuggestedPersonas))
		}
		if len([]rune(t.StarterPrompt)) > MaxTemplateStarterPromptRunes {
			return fmt.Errorf("template %q starter prompt is too long", t.Slug)
		}
		if !validTemplateTurnMode(t.TurnMode) {
			return fmt.Errorf("template %q has unknown turn mode %q", t.Slug, t.TurnMode)
		}
		if err := validatePolicyPreset(t.PolicyPreset); err != nil {
			return fmt.Errorf("template %q: %w", t.Slug, err)
		}
		for _, p := range t.SuggestedPersonas {
			if p.Slug == "" || p.Name == "" || p.RoleTitle == "" || p.Stance == "" || p.Style == "" || p.Constraints == "" {
				return fmt.Errorf("template %q has an incomplete persona %q", t.Slug, p.Slug)
			}
			if other, dup := seenPersona[p.Slug]; dup {
				return fmt.Errorf("persona %q is shared by %q and %q", p.Slug, other, t.Slug)
			}
			seenPersona[p.Slug] = t.Slug
			if len(p.Examples) > 3 {
				return fmt.Errorf("template %q persona %q has more than three examples", t.Slug, p.Slug)
			}
		}
	}
	return nil
}

func validTemplateTurnMode(mode string) bool {
	switch mode {
	case "auto_round_robin", "leader_round", "review", "parallel":
		return true
	}
	return false
}

func validatePolicyPreset(p TemplatePolicyPreset) error {
	if p.MaxRounds < 1 || p.MaxRounds > MaxTemplatePolicyRounds {
		return fmt.Errorf("policy maxRounds %d is out of range", p.MaxRounds)
	}
	if p.RepetitionThreshold < 0 || p.RepetitionThreshold > 1 {
		return fmt.Errorf("policy repetitionThreshold %v is out of range", p.RepetitionThreshold)
	}
	if p.RepetitionWindow < 1 || p.RepetitionWindow > 10 {
		return fmt.Errorf("policy repetitionWindow %d is out of range", p.RepetitionWindow)
	}
	if p.NoProgressRounds < 1 || p.NoProgressRounds > 10 {
		return fmt.Errorf("policy noProgressRounds %d is out of range", p.NoProgressRounds)
	}
	if len(p.StopRules) == 0 {
		return fmt.Errorf("policy has no stop rules")
	}
	for _, r := range p.StopRules {
		if !IsValidEndReason(r) {
			return fmt.Errorf("policy stop rule %q is not an end reason", r)
		}
	}
	if !validTemplateTurnMode(p.SpeakerStrategy) {
		return fmt.Errorf("policy speaker strategy %q is unknown", p.SpeakerStrategy)
	}
	return nil
}

// applyPolicyOverride validates a partial override and returns the new preset.
func applyPolicyOverride(base TemplatePolicyPreset, ov *TemplatePolicyOverride) (TemplatePolicyPreset, error) {
	if ov == nil {
		return base, nil
	}
	out := base
	if ov.MaxRounds != nil {
		out.MaxRounds = *ov.MaxRounds
	}
	if ov.SpeakerStrategy != nil {
		out.SpeakerStrategy = strings.TrimSpace(*ov.SpeakerStrategy)
	}
	if ov.RepetitionThreshold != nil {
		out.RepetitionThreshold = *ov.RepetitionThreshold
	}
	if ov.NoProgressRounds != nil {
		out.NoProgressRounds = *ov.NoProgressRounds
	}
	if ov.JudgeEnabled != nil {
		out.JudgeEnabled = *ov.JudgeEnabled
	}
	if err := validatePolicyPreset(out); err != nil {
		return base, wrapErr(ErrValidation, err.Error())
	}
	return out, nil
}

func marshalEndRules(p TemplatePolicyPreset) string {
	payload := map[string]any{
		"maxRounds":           p.MaxRounds,
		"speakerStrategy":     p.SpeakerStrategy,
		"repetitionThreshold": p.RepetitionThreshold,
		"repetitionWindow":    p.RepetitionWindow,
		"judgeEnabled":        p.JudgeEnabled,
		"noProgressRounds":    p.NoProgressRounds,
		"stopRules":           p.StopRules,
		"noProgress":          true,
	}
	if p.DecisionField != "" {
		payload["decisionField"] = p.DecisionField
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func marshalJudgeRubric(p TemplatePolicyPreset) string {
	if !p.JudgeEnabled {
		return ""
	}
	payload := map[string]any{
		"enabled":  true,
		"format":   "verdict_json",
		"criteria": p.JudgeCriteria,
	}
	if p.DecisionField != "" {
		payload["decisionField"] = p.DecisionField
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// templatePolicyRow builds the policy row a template inserts.
func templatePolicyRow(t GroupTemplate, preset TemplatePolicyPreset) Policy {
	name := "template:" + t.Slug
	return Policy{
		Name:            name,
		Mode:            "rules",
		SpeakerStrategy: preset.SpeakerStrategy,
		MaxRounds:       preset.MaxRounds,
		EndRulesJSON:    marshalEndRules(preset),
		JudgeRubricJSON: marshalJudgeRubric(preset),
	}
}

// ensureBuiltinPersonaTx returns the id of the persona with this slug, inserting
// it as a built-in row on first use. A concurrent insert is resolved by reading
// the row again after the unique-slug violation.
func ensureBuiltinPersonaTx(ctx context.Context, conn sqlExecutor, tp TemplatePersona, nowMs int64) (int64, error) {
	var id int64
	err := conn.QueryRowContext(ctx, `SELECT id FROM personas WHERE slug = ?`, tp.Slug).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	examples := tp.Examples
	if len(examples) > 3 {
		examples = examples[:3]
	}
	raw, _ := json.Marshal(examples)
	insertErr := conn.QueryRowContext(ctx,
		`INSERT INTO personas (slug, name, stance, style, constraints, examples_json, is_builtin, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		tp.Slug, tp.Name, tp.Stance, tp.Style, tp.Constraints, string(raw), 1, nowMs, nowMs).Scan(&id)
	if insertErr == nil {
		return id, nil
	}
	if isUniqueConstraintErr(insertErr) {
		if err := conn.QueryRowContext(ctx, `SELECT id FROM personas WHERE slug = ?`, tp.Slug).Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}
	return 0, insertErr
}

// CreateGroupFromTemplate creates the policy, the built-in personas, the group
// and its members in one atomic transaction. Any validation error inside the
// transaction rolls back every row it wrote, so no orphan policy or persona is
// left behind.
func (s *Store) CreateGroupFromTemplate(ctx context.Context, in CreateGroupFromTemplateInput, nowMs int64) (CreatedFromTemplate, error) {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	tpl, ok := GetBuiltinTemplate(in.TemplateSlug)
	if !ok {
		return CreatedFromTemplate{}, wrapErr(ErrNotFound, "unknown template")
	}
	if strings.TrimSpace(in.Name) != "" && len([]rune(in.Name)) > 80 {
		return CreatedFromTemplate{}, wrapErr(ErrValidation, "group name exceeds 80 characters")
	}
	if len(in.Members) > 0 && (len(in.Members) < 2 || len(in.Members) > 10) {
		return CreatedFromTemplate{}, wrapErr(ErrValidation, "A group needs between 2 and 10 members")
	}
	if len(in.Members) == 0 && (len(tpl.SuggestedPersonas) < 2 || len(tpl.SuggestedPersonas) > 10) {
		return CreatedFromTemplate{}, wrapErr(ErrValidation, "template does not suggest enough members")
	}
	if !validTemplateTurnMode(tpl.TurnMode) {
		return CreatedFromTemplate{}, wrapErr(ErrValidation, "template turn mode is invalid")
	}

	assignments := in.Members
	if len(assignments) == 0 {
		for _, p := range tpl.SuggestedPersonas {
			assignments = append(assignments, TemplateMemberAssignment{PersonaSlug: p.Slug})
		}
	}

	tokens := make([]string, len(assignments))
	for i := range tokens {
		t, err := NewAgentToken()
		if err != nil {
			return CreatedFromTemplate{}, err
		}
		tokens[i] = t
	}

	out := CreatedFromTemplate{TemplateSlug: tpl.Slug}
	err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		personaIDs := map[string]int64{}
		for _, p := range tpl.SuggestedPersonas {
			id, err := ensureBuiltinPersonaTx(ctx, conn, p, nowMs)
			if err != nil {
				return err
			}
			personaIDs[p.Slug] = id
		}

		preset, err := applyPolicyOverride(tpl.PolicyPreset, in.Override)
		if err != nil {
			return err
		}
		policy := templatePolicyRow(tpl, preset)
		var policyID int64
		if err := conn.QueryRowContext(ctx,
			`INSERT INTO policies (name, mode, speaker_strategy, max_rounds, budget_micros, end_rules_json, judge_rubric_json, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			policy.Name, policy.Mode, policy.SpeakerStrategy, policy.MaxRounds, policy.BudgetMicros,
			policy.EndRulesJSON, policy.JudgeRubricJSON, nowMs).Scan(&policyID); err != nil {
			return err
		}
		out.PolicyID = policyID

		members := make([]MemberInput, len(assignments))
		for i, a := range assignments {
			slug := strings.TrimSpace(a.PersonaSlug)
			if slug == "" {
				slug = tpl.SuggestedPersonas[i%len(tpl.SuggestedPersonas)].Slug
			}
			def, found := templatePersonaBySlug(tpl, slug)
			if !found {
				return wrapErr(ErrValidation, fmt.Sprintf("persona %q is not part of template %q", slug, tpl.Slug))
			}
			pid := personaIDs[slug]
			name := strings.TrimSpace(a.Name)
			if name == "" {
				name = def.Name
			}
			roleTitle := strings.TrimSpace(a.RoleTitle)
			if roleTitle == "" {
				roleTitle = def.RoleTitle
			}
			rolePrompt := strings.TrimSpace(a.RolePrompt)
			if rolePrompt == "" {
				rolePrompt = personaRolePrompt(def)
			}
			members[i] = MemberInput{
				Name:        name,
				RoleTitle:   roleTitle,
				RolePrompt:  rolePrompt,
				AccentColor: a.AccentColor,
				IsMock:      a.IsMock,
				PersonaID:   &pid,
				MemberType:  a.MemberType,
			}
		}

		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = tpl.Name
		}
		topic := strings.TrimSpace(in.Topic)
		if topic == "" {
			topic = tpl.StarterPrompt
		}
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			desc = tpl.Description
		}

		groupInput := CreateGroupInput{
			Name:         name,
			Description:  desc,
			Topic:        capText(topic, 500),
			TurnMode:     tpl.TurnMode,
			MaxTurns:     preset.MaxRounds,
			MockDelaySec: in.MockDelaySec,
			BudgetMicros: in.BudgetMicros,
			PolicyID:     &policyID,
			Members:      members,
			TemplateSlug: tpl.Slug,
		}
		groupID, err := s.createGroupTx(ctx, conn, groupInput, tokens, nowMs)
		if err != nil {
			return err
		}
		out.GroupID = groupID
		return nil
	})
	if err != nil {
		return CreatedFromTemplate{}, err
	}
	return out, nil
}

func templatePersonaBySlug(t GroupTemplate, slug string) (TemplatePersona, bool) {
	for _, p := range t.SuggestedPersonas {
		if p.Slug == slug {
			return p, true
		}
	}
	return TemplatePersona{}, false
}

// personaRolePrompt renders one persona into the member role prompt the group
// engine already understands.
func personaRolePrompt(p TemplatePersona) string {
	parts := []string{
		"Role: " + p.RoleTitle + ".",
		"Stance: " + p.Stance,
		"Style: " + p.Style,
		"Constraints: " + p.Constraints,
	}
	if len(p.Examples) > 0 {
		parts = append(parts, "Example: "+p.Examples[0])
	}
	return strings.Join(parts, "\n")
}
