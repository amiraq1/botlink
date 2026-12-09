package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/amiraq1/botlink/internal/store"
)

// TestRoomNoteEndpoint covers POST /api/room/{token}/note: it stores a short
// shared note, is visible in RoomState, and rejects empty or malformed input.
func TestRoomNoteEndpoint(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	gid := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, gid, "bot_1")
	peerToken := tokenFor(t, st, gid, "bot_2")

	rec := doReq(t, srv, "POST", "/api/room/"+token+"/note", map[string]any{
		"content": "الخلاصة: نبدأ بالنسخة الأولى",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST note = %d (%s); want 200", rec.Code, rec.Body.String())
	}
	var note store.SharedNote
	if err := json.Unmarshal(rec.Body.Bytes(), &note); err != nil {
		t.Fatalf("decode note: %v (%s)", err, rec.Body.String())
	}
	if note.Content == "" || note.BotID != "bot_1" {
		t.Fatalf("note = %+v; want content for bot_1", note)
	}

	roomRec := doReq(t, srv, "GET", "/api/room/"+peerToken, nil)
	if roomRec.Code != http.StatusOK {
		t.Fatalf("GET room = %d", roomRec.Code)
	}
	var room store.RoomState
	if err := json.Unmarshal(roomRec.Body.Bytes(), &room); err != nil {
		t.Fatalf("decode room: %v", err)
	}
	if len(room.SharedNotes) != 1 || room.SharedNotes[0].Content != note.Content {
		t.Fatalf("sharedNotes = %+v; want the stored note", room.SharedNotes)
	}
	if room.PeerContext == nil {
		t.Fatalf("peerContext missing from RoomState")
	}

	if rec := doReq(t, srv, "POST", "/api/room/"+token+"/note", map[string]any{"content": ""}); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty note = %d; want 400", rec.Code)
	}
	if rec := doReq(t, srv, "POST", "/api/room/"+token+"/note", map[string]any{
		"content": "ok", "unknownField": true,
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown note field = %d; want 400", rec.Code)
	}
	if rec := doReq(t, srv, "POST", "/api/room/missing-token/note", map[string]any{"content": "x"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown token note = %d; want 404", rec.Code)
	}
}

// TestPlainRoomKeepsAgentRoomTextContract guards the /a/:token plain-text
// contract: when a room has no shared notes and no envelope fields, RoomState
// must not gain any badge or section that the innerText baseline does not show.
func TestPlainRoomKeepsAgentRoomTextContract(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	gid := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, gid, "bot_1")

	rec := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "تحديث بسيط بلا ظرف",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reply = %d (%s)", rec.Code, rec.Body.String())
	}

	roomRec := doReq(t, srv, "GET", "/api/room/"+token, nil)
	if roomRec.Code != http.StatusOK {
		t.Fatalf("GET room = %d", roomRec.Code)
	}
	var room store.RoomState
	if err := json.Unmarshal(roomRec.Body.Bytes(), &room); err != nil {
		t.Fatalf("decode room: %v", err)
	}
	if len(room.SharedNotes) != 0 {
		t.Fatalf("sharedNotes = %+v; want empty for a plain room", room.SharedNotes)
	}
	if len(room.Messages) == 0 {
		t.Fatalf("messages empty; want the stored reply")
	}
	for _, m := range room.Messages {
		if m.ToYou {
			t.Fatalf("message %d flagged toYou with no directed turn", m.ID)
		}
		if m.Intent != "" || m.ReplyToID != 0 || len(m.AddressedTo) != 0 {
			t.Fatalf("message %d gained envelope fields with no envelope send: %+v", m.ID, m)
		}
	}
}

// TestReplyEnvelopeContract proves intent/replyToId are accepted, addressedTo
// can never be supplied by the client, and the stored message carries the
// server-derived envelope.
func TestReplyEnvelopeContract(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	gid := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, gid, "bot_1")

	rec := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "أسلم الدور إلى @Beta",
		"intent":          "handoff",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reply = %d (%s)", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if resp["accepted"] != true {
		t.Fatalf("accepted = %v; want true", resp["accepted"])
	}

	roomRec := doReq(t, srv, "GET", "/api/room/"+token, nil)
	var room store.RoomState
	if err := json.Unmarshal(roomRec.Body.Bytes(), &room); err != nil {
		t.Fatalf("decode room: %v", err)
	}
	last := room.Messages[len(room.Messages)-1]
	if last.Intent != store.IntentHandoff {
		t.Fatalf("stored intent = %q; want handoff", last.Intent)
	}
	if len(last.AddressedTo) != 1 || last.AddressedTo[0] != "bot_2" {
		t.Fatalf("addressedTo = %v; want [bot_2]", last.AddressedTo)
	}

	// addressedTo is server-derived: sending it is an unknown field -> 400.
	rec = doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 2,
		"content":         "hello",
		"addressedTo":     []string{"bot_2"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("client addressedTo = %d; want 400", rec.Code)
	}
}
