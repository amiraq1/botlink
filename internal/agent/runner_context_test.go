package agent

import (
	"strings"
	"testing"

	"github.com/amiraq1/botlink/internal/store"
)

func TestSystemPromptInjectsSharedContextSkillsAndApprovedSummaries(t *testing.T) {
	p := &store.AgentRunPrompt{
		Agent: store.ManagedAgent{
			BotID:     "bot_1",
			BotName:   "المهندس",
			RoleTitle: "معماري",
		},
		Group: store.Group{
			Name:          "فريق التصميم",
			Topic:         "هيكلة النظام",
			SharedContext: "الالتزام ببساطة التخزين المحلي بدون اعتماديات ثقيلة.",
		},
		MemberRolePrompt: "قدّم توصيات عملية فقط.",
		Skills: []store.RoomSkill{
			{Name: "مراجعة الأمان", Content: "تحقق من حدود الحجم قبل الحفظ."},
		},
		Summaries: []store.GroupSummaryEntry{
			{SummarySeq: 1, TurnSeq: 2, Content: "اعتماد SQLite WAL كقاعدة بيانات أساسية."},
		},
	}

	got := systemPrompt(p)
	for _, want := range []string{
		"قدّم توصيات عملية فقط.",
		"الالتزام ببساطة التخزين المحلي بدون اعتماديات ثقيلة.",
		"مراجعة الأمان: تحقق من حدود الحجم قبل الحفظ.",
		"1. [الدور 2] اعتماد SQLite WAL كقاعدة بيانات أساسية.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("systemPrompt missing %q in:\n%s", want, got)
		}
	}
}
