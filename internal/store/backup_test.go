package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestEncryptedBackupCrossKeyRestoreAndTamperRejection(t *testing.T) {
	ctx := context.Background()
	now := int64(3_000_000)
	keyA := []byte("alpha-key-0123456789abcdef012345")
	keyB := []byte("bravo-key-9876543210fedcba987654")
	passphrase := "strong-backup-passphrase-2026"

	dbA := filepath.Join(t.TempDir(), "instanceA.db")
	stA, err := Open(dbA, keyA)
	if err != nil {
		t.Fatalf("Open A: %v", err)
	}
	defer stA.Close()

	gid, err := stA.CreateGroup(ctx, CreateGroupInput{
		Name:     "Portable Group",
		Topic:    "Cross-Key Restore",
		TurnMode: "auto_round_robin",
		MaxTurns: 6,
		Members: []MemberInput{
			{Name: "Alpha", RoleTitle: "Planner"},
			{Name: "Beta", RoleTitle: "Reviewer"},
		},
	}, now)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if err := stA.SetSharedContext(ctx, gid, "Keep backups encrypted with Argon2id.", now+10); err != nil {
		t.Fatal(err)
	}
	if _, err := stA.UpsertGroupSkill(ctx, gid, "Audit", "Zero plaintext on disk.", now+15); err != nil {
		t.Fatal(err)
	}

	dA := detail(t, stA, gid, now+20)
	tok1 := tokenOf(dA, "bot_1")
	tok2 := tokenOf(dA, "bot_2")
	for _, tok := range []string{tok1, tok2} {
		if _, err := stA.GetRoomState(ctx, tok, now+25); err != nil {
			t.Fatal(err)
		}
	}
	pTok, cTok := int64(30), int64(15)
	if ok, _, _, err := stA.SubmitBotReplyWithUsage(ctx, tok1, 1, "Message preserved from A", ReplyUsageInput{
		Tokens: &UsageTokens{PromptTokens: &pTok, CompletionTokens: &cTok},
	}, now+30); err != nil || !ok {
		t.Fatalf("Turn 1 on A = %v, %v", ok, err)
	}
	if _, err := stA.ApproveRoundSummary(ctx, gid, "Approved snapshot state.", nil, now+35); err != nil {
		t.Fatal(err)
	}

	// Custom webhook tool + LLM connection so re-encryption across keys is proven for all secret tables.
	toolID, err := stA.CreateTool(ctx, ToolInput{
		Name:           "notifier",
		Description:    "Send note",
		InputSchema:    json.RawMessage(`{"type":"object"}`),
		TimeoutMs:      5000,
		Enabled:        true,
		Kind:           ToolKindHTTPWebhook,
		WebhookURL:     "https://hooks.example.test/notify",
		WebhookHeaders: map[string]string{"Authorization": "Bearer custom-hdr-val"},
		WebhookSecret:  "tool-signing-secret-val",
	}, now+40)
	if err != nil {
		t.Fatalf("CreateTool: %v", err)
	}
	conn, err := stA.CreateConnection(ctx, LLMConnectionInput{
		Provider: "deepseek", Label: "main", APIKey: testAPIKey,
	}, now+45)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	// Reject short passphrase (< 12 characters).
	if _, err := stA.ExportBackup(ctx, "shortpass", now+50); !errors.Is(err, ErrValidation) {
		t.Fatalf("short passphrase error = %v; want ErrValidation", err)
	}

	archive, err := stA.ExportBackup(ctx, passphrase, now+50)
	if err != nil {
		t.Fatalf("ExportBackup: %v", err)
	}
	for _, secret := range []string{tok1, tok2, testAPIKey, "tool-signing-secret-val", "Message preserved from A"} {
		if bytes.Contains(archive, []byte(secret)) {
			t.Fatalf(".botlink archive contained unencrypted literal %q", secret)
		}
	}

	// Instance B with completely different TOKEN_ENCRYPTION_KEY_B.
	dbB := filepath.Join(t.TempDir(), "instanceB.db")
	stB, err := Open(dbB, keyB)
	if err != nil {
		t.Fatalf("Open B: %v", err)
	}
	defer stB.Close()

	// Seed a sentinel group on B to confirm failed restore leaves B untouched.
	if _, err := stB.CreateGroup(ctx, CreateGroupInput{
		Name: "PreExisting B", TurnMode: "auto_round_robin", MaxTurns: 5,
		Members: []MemberInput{{Name: "X"}, {Name: "Y"}},
	}, now); err != nil {
		t.Fatal(err)
	}

	// 1. Wrong passphrase must fail cleanly without touching B.
	if _, err := stB.RestoreBackup(ctx, archive, "wrong-passphrase-2026", now+100); !errors.Is(err, ErrValidation) {
		t.Fatalf("wrong passphrase error = %v; want ErrValidation", err)
	}

	// 2. Flipping header AAD byte and flipping ciphertext/tag byte must fail immediately.
	tamperHeader := append([]byte(nil), archive...)
	tamperHeader[len(backupMagic)+4] ^= 0x01
	if _, err := stB.RestoreBackup(ctx, tamperHeader, passphrase, now+101); !errors.Is(err, ErrValidation) {
		t.Fatalf("tampered header error = %v; want ErrValidation", err)
	}
	tamperBody := append([]byte(nil), archive...)
	tamperBody[len(tamperBody)-1] ^= 0xFF
	if _, err := stB.RestoreBackup(ctx, tamperBody, passphrase, now+102); !errors.Is(err, ErrValidation) {
		t.Fatalf("tampered body error = %v; want ErrValidation", err)
	}

	// Sentinel row on B must still exist untouched.
	preGroups, err := stB.ListGroups(ctx, now+103)
	if err != nil || len(preGroups) != 1 || preGroups[0].Name != "PreExisting B" {
		t.Fatalf("failed restores modified target DB B: %+v, %v", preGroups, err)
	}

	// 3. Valid restore re-encrypts tokens and secrets under keyB.
	summary, err := stB.RestoreBackup(ctx, archive, passphrase, now+200)
	if err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if summary.GroupsRestored != 1 || summary.MembersRestored != 2 || summary.MessagesRestored != 1 {
		t.Fatalf("unexpected RestoreSummary = %+v", summary)
	}

	dB := detail(t, stB, gid, now+210)
	if dB.Group.Name != "Portable Group" || dB.Group.SharedContext != "Keep backups encrypted with Argon2id." {
		t.Fatalf("restored group mismatch: %+v", dB.Group)
	}
	if len(dB.Skills) != 1 || len(dB.Summaries) != 1 || dB.Usage == nil || dB.Usage.TotalTokens != 45 {
		t.Fatalf("restored skills/summaries/usage mismatch: skills=%d summaries=%d usage=%+v",
			len(dB.Skills), len(dB.Summaries), dB.Usage)
	}
	if tokenOf(dB, "bot_1") != tok1 || tokenOf(dB, "bot_2") != tok2 {
		t.Fatal("restored member agent tokens did not preserve originals under keyB")
	}

	// Original room token works seamlessly on B (turn 2 held by bot_2).
	rs2, err := stB.GetRoomState(ctx, tok2, now+220)
	if err != nil || rs2 == nil || !rs2.IsYourTurn {
		t.Fatalf("GetRoomState(tok2) on B = %+v, %v", rs2, err)
	}
	if ok, err := stB.SubmitBotReply(ctx, tok2, 2, "Continued on B", now+230); err != nil || !ok {
		t.Fatalf("SubmitBotReply(tok2) on B = %v, %v", ok, err)
	}

	// Re-encrypted connection key and tool secret decrypt cleanly on B using keyB.
	plainAPIKey, err := stB.DecryptConnectionKey(ctx, conn.ID)
	if err != nil || plainAPIKey != testAPIKey {
		t.Fatalf("DecryptConnectionKey on B = %q, %v; want %q", plainAPIKey, err, testAPIKey)
	}
	toolRow, err := stB.GetTool(ctx, toolID)
	if err != nil {
		t.Fatalf("GetTool on B = %v", err)
	}
	toolSec, err := stB.DecryptToolSecret(toolRow.WebhookSecretEnc, toolID)
	if err != nil || toolSec != "tool-signing-secret-val" {
		t.Fatalf("DecryptToolSecret on B = %q, %v; want tool-signing-secret-val", toolSec, err)
	}
}
