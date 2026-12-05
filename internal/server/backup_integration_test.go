package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

func TestBackupExportAndCrossKeyRestoreHTTP(t *testing.T) {
	keyA := []byte("http-key-alpha-0123456789abcdef0")
	keyB := []byte("http-key-bravo-fedcba98765432109")
	passphrase := "cross-host-passphrase-2026"
	now := time.Now().UnixMilli()

	// Instance A with keyA
	stA, err := store.Open(filepath.Join(t.TempDir(), "a.db"), keyA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stA.Close() })
	secA, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatal(err)
	}
	srvA := New(Config{
		Addr:            ":0",
		DBPath:          filepath.Join(t.TempDir(), "ax.db"),
		FrontendDistDir: t.TempDir(),
		AdminPassword:   "secret123",
		SessionSecret:   secA,
	}, stA)
	t.Cleanup(srvA.Close)
	cookieA := login(t, srvA)

	gid, err := stA.CreateGroup(context.Background(), store.CreateGroupInput{
		Name:     "HTTP Backup Group",
		TurnMode: "auto_round_robin",
		MaxTurns: 5,
		Members: []store.MemberInput{
			{Name: "One", RoleTitle: "Planner"},
			{Name: "Two", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	dA, err := stA.GetGroupDetail(context.Background(), gid, now)
	if err != nil {
		t.Fatal(err)
	}
	tok1 := dA.Members[0].AgentToken
	tok2 := dA.Members[1].AgentToken
	if _, err := stA.GetRoomState(context.Background(), tok1, now+5); err != nil {
		t.Fatal(err)
	}
	if ok, err := stA.SubmitBotReply(context.Background(), tok1, 1, "Turn 1 on A", now+10); err != nil || !ok {
		t.Fatalf("submit on A = %v, %v", ok, err)
	}

	// Unauth export blocked (401); short passphrase rejected (400).
	if rec := doReq(t, srvA, "POST", "/api/admin/backup/export", map[string]string{"passphrase": passphrase}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth export = %d; want 401", rec.Code)
	}
	if rec := doReq(t, srvA, "POST", "/api/admin/backup/export", map[string]string{"passphrase": "short"}, cookieA); rec.Code != http.StatusBadRequest {
		t.Fatalf("short passphrase export = %d; want 400", rec.Code)
	}

	recExport := doReq(t, srvA, "POST", "/api/admin/backup/export", map[string]string{"passphrase": passphrase}, cookieA)
	if recExport.Code != http.StatusOK {
		t.Fatalf("export = %d (%s)", recExport.Code, recExport.Body.String())
	}
	if cc := recExport.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("export Cache-Control = %q; want no-store", cc)
	}
	if disp := recExport.Header().Get("Content-Disposition"); !strings.Contains(disp, ".botlink") {
		t.Fatalf("export Content-Disposition = %q", disp)
	}
	archive := recExport.Body.Bytes()

	// Instance B with keyB
	stB, err := store.Open(filepath.Join(t.TempDir(), "b.db"), keyB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stB.Close() })
	secB, err := GenerateEphemeralSecret()
	if err != nil {
		t.Fatal(err)
	}
	srvB := New(Config{
		Addr:            ":0",
		DBPath:          filepath.Join(t.TempDir(), "bx.db"),
		FrontendDistDir: t.TempDir(),
		AdminPassword:   "secret123",
		SessionSecret:   secB,
	}, stB)
	t.Cleanup(srvB.Close)
	cookieB := login(t, srvB)

	// Unauth restore blocked (401).
	if rec := doReq(t, srvB, "POST", "/api/admin/backup/restore", map[string]string{
		"passphrase": passphrase,
		"data":       base64.StdEncoding.EncodeToString(archive),
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth restore = %d; want 401", rec.Code)
	}

	// Wrong passphrase & tampered archive rejected with 400.
	if rec := doReq(t, srvB, "POST", "/api/admin/backup/restore", map[string]string{
		"passphrase": "wrong-passphrase-attempt",
		"data":       base64.StdEncoding.EncodeToString(archive),
	}, cookieB); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong passphrase restore = %d; want 400", rec.Code)
	}
	tampered := append([]byte(nil), archive...)
	tampered[len(tampered)-5] ^= 0x55
	if rec := doReq(t, srvB, "POST", "/api/admin/backup/restore", map[string]string{
		"passphrase": passphrase,
		"data":       base64.StdEncoding.EncodeToString(tampered),
	}, cookieB); rec.Code != http.StatusBadRequest {
		t.Fatalf("tampered restore = %d; want 400", rec.Code)
	}

	// Multipart upload restore (exact browser FormData path).
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	if err := mw.WriteField("passphrase", passphrase); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile("file", "botlink-backup.botlink")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(archive); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	reqRestore := httptest.NewRequest(http.MethodPost, "/api/admin/backup/restore", &mbuf)
	reqRestore.Header.Set("Content-Type", mw.FormDataContentType())
	reqRestore.AddCookie(cookieB)
	recRestore := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recRestore, reqRestore)
	if recRestore.Code != http.StatusOK {
		t.Fatalf("multipart restore = %d (%s)", recRestore.Code, recRestore.Body.String())
	}
	var sum store.BackupRestoreSummary
	if err := json.Unmarshal(recRestore.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.GroupsRestored != 1 || sum.MembersRestored != 2 || sum.MessagesRestored != 1 {
		t.Fatalf("unexpected restore summary = %+v", sum)
	}

	// Original room token works over HTTP on Server B!
	recRoom := doReq(t, srvB, "GET", "/api/room/"+tok2, nil)
	if recRoom.Code != http.StatusOK {
		t.Fatalf("GET /api/room/{tok2} on B = %d (%s)", recRoom.Code, recRoom.Body.String())
	}
	var rs store.RoomState
	if err := json.Unmarshal(recRoom.Body.Bytes(), &rs); err != nil {
		t.Fatal(err)
	}
	if !rs.IsYourTurn || rs.TurnSeq != 2 || len(rs.Messages) != 1 || rs.Messages[0].Content != "Turn 1 on A" {
		t.Fatalf("unexpected RoomState on B: %+v", rs)
	}

	recReply := doReq(t, srvB, "POST", "/api/room/"+tok2+"/reply", map[string]any{
		"expectedTurnSeq": 2,
		"content":         "Turn 2 on restored server B",
	})
	if recReply.Code != http.StatusOK || !strings.Contains(recReply.Body.String(), `"accepted":true`) {
		t.Fatalf("POST reply on B = %d (%s)", recReply.Code, recReply.Body.String())
	}
}
