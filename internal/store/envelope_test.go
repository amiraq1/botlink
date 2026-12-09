package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func tokensByBot(t *testing.T, st *Store, gid, now int64) map[string]string {
	t.Helper()
	d, err := st.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatalf("GetGroupDetail: %v", err)
	}
	out := make(map[string]string, len(d.Members))
	for _, m := range d.Members {
		out[m.BotID] = m.AgentToken
	}
	return out
}

func markAllOnline(t *testing.T, st *Store, toks map[string]string, now int64) {
	t.Helper()
	for _, tok := range toks {
		if _, err := st.GetRoomState(context.Background(), tok, now); err != nil {
			t.Fatalf("GetRoomState: %v", err)
		}
	}
}

func TestMentionDirectedTurnAndLoopGuard(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(1_000_000)
	gid := createTestGroup(t, st, now, "auto_round_robin", realMembers)
	toks := tokensByBot(t, st, gid, now)
	markAllOnline(t, st, toks, now)

	submit := func(botID string, seq int64, content string) {
		t.Helper()
		ok, err := st.SubmitBotReply(ctx, toks[botID], seq, content, now)
		if err != nil || !ok {
			t.Fatalf("SubmitBotReply(%s, seq=%d) = %v, %v", botID, seq, ok, err)
		}
	}

	// First directed turn: Alpha -> Beta.
	submit("bot_1", 1, "أقترح أن يبدأ @Beta بالتحليل")
	room, err := st.GetRoomState(ctx, toks["bot_2"], now)
	if err != nil {
		t.Fatalf("GetRoomState: %v", err)
	}
	if !room.IsYourTurn {
		t.Fatalf("mentioned bot_2 does not hold the turn after @Beta")
	}
	d, err := st.GetGroupDetail(ctx, gid, now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Group.DirectedStreak != 1 {
		t.Fatalf("directedStreak = %d; want 1", d.Group.DirectedStreak)
	}
	if d.Group.LastHandoffAt != now {
		t.Fatalf("lastHandoffAt = %d; want %d", d.Group.LastHandoffAt, now)
	}
	if len(d.Group.TurnQueue) == 0 {
		t.Fatalf("turnQueue is empty; want the remaining rotation after the mentioned bot")
	}
	last := d.Messages[len(d.Messages)-1]
	if last.Intent != "" || len(last.AddressedTo) != 1 || last.AddressedTo[0] != "bot_2" {
		t.Fatalf("stored envelope = intent %q addressed %v; want addressed [bot_2]", last.Intent, last.AddressedTo)
	}

	// Two more directed turns keep the streak growing.
	submit("bot_2", 2, "تمام، أسلم لـ @Gamma")
	submit("bot_3", 3, "سأراجع، ثم @Alpha")
	d, err = st.GetGroupDetail(ctx, gid, now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Group.DirectedStreak != 3 {
		t.Fatalf("directedStreak = %d; want 3", d.Group.DirectedStreak)
	}

	// The fourth consecutive mention trips the guard: one system event, silent
	// fallback to automatic rotation, streak reset.
	submit("bot_1", 4, "أعيد التوجيه إلى @Beta")
	d, err = st.GetGroupDetail(ctx, gid, now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Group.DirectedStreak != 0 {
		t.Fatalf("directedStreak after guard = %d; want 0", d.Group.DirectedStreak)
	}
	guardEvents := 0
	for _, m := range d.Messages {
		if m.SenderBotID == "system" && strings.Contains(m.Content, "توقّف توجيه الدور المتتالي") {
			guardEvents++
		}
	}
	if guardEvents != 1 {
		t.Fatalf("loop-guard system events = %d; want 1", guardEvents)
	}
}

func TestHandoffDirectiveIsParsedAndStripped(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(2_000_000)
	gid := createTestGroup(t, st, now, "auto_round_robin", realMembers)
	toks := tokensByBot(t, st, gid, now)
	markAllOnline(t, st, toks, now)

	ok, err := st.SubmitBotReply(ctx, toks["bot_1"], 1,
		"انتهيت من مراجعة الأرقام.\nHANDOFF: @Beta", now)
	if err != nil || !ok {
		t.Fatalf("SubmitBotReply = %v, %v", ok, err)
	}
	room, err := st.GetRoomState(ctx, toks["bot_2"], now)
	if err != nil {
		t.Fatal(err)
	}
	if !room.IsYourTurn {
		t.Fatalf("HANDOFF target does not hold the turn")
	}
	d, err := st.GetGroupDetail(ctx, gid, now)
	if err != nil {
		t.Fatal(err)
	}
	last := d.Messages[len(d.Messages)-1]
	if last.Intent != IntentHandoff {
		t.Fatalf("intent = %q; want %q", last.Intent, IntentHandoff)
	}
	if strings.Contains(strings.ToUpper(last.Content), "HANDOFF:") {
		t.Fatalf("stored content still contains the directive: %q", last.Content)
	}
	if len(last.AddressedTo) != 1 || last.AddressedTo[0] != "bot_2" {
		t.Fatalf("addressedTo = %v; want [bot_2]", last.AddressedTo)
	}
}

func TestReplyToIdIsValidatedPerGroup(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(3_000_000)
	gidA := createTestGroup(t, st, now, "auto_round_robin", realMembers)
	gidB := createTestGroup(t, st, now, "auto_round_robin", realMembers)
	toksA := tokensByBot(t, st, gidA, now)
	toksB := tokensByBot(t, st, gidB, now)

	if ok, err := st.SubmitBotReply(ctx, toksB["bot_1"], 1, "رسالة في المجموعة ب", now); err != nil || !ok {
		t.Fatalf("group B reply = %v, %v", ok, err)
	}
	dB, err := st.GetGroupDetail(ctx, gidB, now)
	if err != nil {
		t.Fatal(err)
	}
	foreignID := dB.Messages[len(dB.Messages)-1].ID

	// A reply pointing at another group's message is ignored, not an error.
	ok, _, _, err := st.SubmitBotReplyWithEnvelope(ctx, toksA["bot_1"],
		ReplyInput{ExpectedTurnSeq: 1, Content: "رد على رسالة خارجية", ReplyToID: foreignID},
		ReplyUsageInput{}, now)
	if err != nil || !ok {
		t.Fatalf("foreign replyTo submit = %v, %v", ok, err)
	}
	dA, err := st.GetGroupDetail(ctx, gidA, now)
	if err != nil {
		t.Fatal(err)
	}
	first := dA.Messages[len(dA.Messages)-1]
	if first.ReplyToID != 0 {
		t.Fatalf("foreign replyToId stored as %d; want 0", first.ReplyToID)
	}

	// A valid same-group id is stored, along with a normalized intent.
	ok, _, _, err = st.SubmitBotReplyWithEnvelope(ctx, toksA["bot_2"],
		ReplyInput{ExpectedTurnSeq: 2, Content: "إجابة", Intent: "ANSWER", ReplyToID: first.ID},
		ReplyUsageInput{}, now)
	if err != nil || !ok {
		t.Fatalf("valid replyTo submit = %v, %v", ok, err)
	}
	dA, err = st.GetGroupDetail(ctx, gidA, now)
	if err != nil {
		t.Fatal(err)
	}
	second := dA.Messages[len(dA.Messages)-1]
	if second.ReplyToID != first.ID {
		t.Fatalf("replyToId = %d; want %d", second.ReplyToID, first.ID)
	}
	if second.Intent != IntentAnswer {
		t.Fatalf("intent = %q; want %q", second.Intent, IntentAnswer)
	}
}

func TestPeerContextAndSharedNotes(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := int64(4_000_000)
	gid := createTestGroup(t, st, now, "auto_round_robin", realMembers)
	toks := tokensByBot(t, st, gid, now)
	markAllOnline(t, st, toks, now)

	if ok, err := st.SubmitBotReply(ctx, toks["bot_1"], 1, "سؤال موجّه إلى @Beta", now); err != nil || !ok {
		t.Fatalf("SubmitBotReply = %v, %v", ok, err)
	}

	room, err := st.GetRoomState(ctx, toks["bot_2"], now)
	if err != nil {
		t.Fatal(err)
	}
	if room.PeerContext == nil {
		t.Fatalf("peerContext is nil")
	}
	if len(room.PeerContext.Peers) != len(realMembers) {
		t.Fatalf("peer lines = %d; want %d", len(room.PeerContext.Peers), len(realMembers))
	}
	if len(room.PeerContext.Messages) == 0 || len(room.PeerContext.Messages) > int(peerContextMax) {
		t.Fatalf("peer context messages = %d; want 1..%d", len(room.PeerContext.Messages), peerContextMax)
	}
	if !room.PeerContext.Messages[0].ToYou {
		t.Fatalf("directed message is not flagged toYou for bot_2")
	}
	for _, p := range room.PeerContext.Peers {
		if p.BotID == "bot_2" && !p.IsTurn {
			t.Fatalf("peer line for the bot holding the turn does not report isTurn")
		}
	}

	note, err := st.AddGroupNote(ctx, toks["bot_1"], "الخلاصة: نبدأ بالنسخة الأولى", now)
	if err != nil || note == nil {
		t.Fatalf("AddGroupNote = %v, %v", note, err)
	}
	other, err := st.GetRoomState(ctx, toks["bot_3"], now)
	if err != nil {
		t.Fatal(err)
	}
	if len(other.SharedNotes) != 1 || other.SharedNotes[0].Content != note.Content {
		t.Fatalf("sharedNotes = %+v; want the note written by bot_1", other.SharedNotes)
	}
	if _, err := st.AddGroupNote(ctx, toks["bot_1"], "", now); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty note error = %v; want ErrValidation", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := st.AddGroupNote(ctx, toks["bot_1"], "ملاحظة إضافية", now); err != nil {
			t.Fatalf("note %d: %v", i+2, err)
		}
	}
	if _, err := st.AddGroupNote(ctx, toks["bot_1"], "رابعة", now); !errors.Is(err, ErrValidation) {
		t.Fatalf("fourth note error = %v; want ErrValidation", err)
	}
}
