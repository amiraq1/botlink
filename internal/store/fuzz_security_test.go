package store

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzSanitizeAndRedactSecrets(f *testing.F) {
	seeds := []string{
		"",
		"hello team",
		"مرحبا بكم في الفريق",
		"see https://example.com/a/secret_tok now",
		"visit [HTTP://EVIL.TEST/x] and WWW.EXAMPLE.ORG/path",
		"a\x00b\x07c\u202e d\u200f e\u200b f\ufe0f g\U000e0100 h\uffa0",
		"Authorization: Bearer abcdef123456\napi_key=my_secret_value_123",
		"AuthoriZAtion:",
		"/a/0123456789abcdef0123456789abcdef and /api/room/abcdef9876543210/reply",
		strings.Repeat("مرحبا", 700),
		strings.Repeat("🤖", 3200),
		string([]byte{0xff, 0xfe, 'a', 'b', 0x00, 0x1f}),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	injectedTok := "tokfuzz-" + strings.Repeat("x", 16)
	injectedKey := "sk-fuzz-" + strings.Repeat("a", 16)
	injectedBearer := "fuzz-bearer-" + strings.Repeat("b", 12)

	f.Fuzz(func(t *testing.T, input string) {
		out := Sanitize(input)

		if !utf8.ValidString(out) {
			t.Fatalf("Sanitize returned invalid UTF-8: %x", []byte(out))
		}
		if n := utf8.RuneCountInString(out); n > 3000 {
			t.Fatalf("Sanitize exceeded 3000-rune cap: %d", n)
		}
		if out != strings.TrimSpace(out) {
			t.Fatalf("Sanitize result not trimmed: %q", out)
		}
		for _, r := range out {
			if r != '\n' && isStripped(r) {
				t.Fatalf("Sanitize retained stripped rune %U in %q", r, out)
			}
		}
		if Sanitize(out) != out {
			t.Fatalf("Sanitize is not idempotent on %q", out)
		}

		// sanitizeText never panics and obeys trimming + link stripping invariants.
		st := sanitizeText(input)
		if !utf8.ValidString(st) {
			t.Fatalf("sanitizeText returned invalid UTF-8")
		}

		// RedactSecrets must never leave injected secrets, bearer headers, or room URL tokens intact.
		combined := input + "\nAuthorization: Bearer " + injectedBearer + "\n/a/" + injectedTok + "\nkey=" + injectedKey
		redacted := RedactSecrets(combined, []string{injectedTok})
		for _, forbidden := range []string{injectedTok, injectedBearer, injectedKey} {
			if strings.Contains(redacted, forbidden) {
				t.Fatalf("RedactSecrets leaked %q in %q", forbidden, redacted)
			}
		}
	})
}

func FuzzOpenBackupEnvelopeMalformedAndTamper(f *testing.F) {
	validSeed, err := SealBackupEnvelope([]byte(`{"version":1,"groups":[]}`), "fuzz-valid-passphrase-123")
	if err == nil {
		f.Add(validSeed)
		if len(validSeed) > 20 {
			tamperedHdr := append([]byte(nil), validSeed...)
			tamperedHdr[len(backupMagic)+3] ^= 0x42
			f.Add(tamperedHdr)

			tamperedTag := append([]byte(nil), validSeed...)
			tamperedTag[len(tamperedTag)-1] ^= 0x01
			f.Add(tamperedTag)
		}
	}
	f.Add([]byte{})
	f.Add([]byte("BOTLINK1"))
	f.Add([]byte("BOTLINK1\x00\x02{}ciphertext"))
	f.Add([]byte("BOTLINK1\xff\xff" + strings.Repeat("A", 128)))

	f.Fuzz(func(t *testing.T, data []byte) {
		// Arbitrary input with an unmatched passphrase must fail closed without panicking.
		if _, err := OpenBackupEnvelope(data, "unmatched-fuzz-passphrase-99"); err == nil {
			t.Fatalf("OpenBackupEnvelope unexpectedly succeeded with wrong passphrase on len=%d", len(data))
		}
	})
}

func TestPropertyTokenEncryptDecryptAndBackupTamperResistance(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	otherKey := make([]byte, 32)
	if _, err := rand.Read(otherKey); err != nil {
		t.Fatal(err)
	}

	// Property 1: EncryptToken/DecryptToken round-trips and fails on wrong key, AAD, or single-bit flips.
	for i := 0; i < 25; i++ {
		tokBytes := make([]byte, 16)
		_, _ = rand.Read(tokBytes)
		plain := hex.EncodeToString(tokBytes)
		aad := MemberAAD(int64(i+1), "bot_1")

		enc, err := EncryptToken(key, plain, aad)
		if err != nil {
			t.Fatalf("EncryptToken[%d]: %v", i, err)
		}
		got, err := DecryptToken(key, enc, aad)
		if err != nil || got != plain {
			t.Fatalf("DecryptToken[%d] = %q, %v; want %q", i, got, err, plain)
		}
		if _, err := DecryptToken(otherKey, enc, aad); err == nil {
			t.Fatalf("DecryptToken[%d] succeeded with wrong key", i)
		}
		if _, err := DecryptToken(key, enc, MemberAAD(int64(i+1), "bot_2")); err == nil {
			t.Fatalf("DecryptToken[%d] succeeded with mismatched AAD", i)
		}

		rawHex := strings.TrimPrefix(enc, "v1:")
		b, _ := hex.DecodeString(rawHex)
		b[len(b)-1-(i%len(b))] ^= 0x01
		if _, err := DecryptToken(key, "v1:"+hex.EncodeToString(b), aad); err == nil {
			t.Fatalf("DecryptToken[%d] accepted bit-flipped ciphertext", i)
		}
	}

	// Property 2: SealBackupEnvelope/OpenBackupEnvelope rejects single-bit flips across header and payload.
	payload := []byte(`{"version":1,"groups":[{"id":1,"name":"Prop"}]}`)
	pass := "property-test-passphrase-2026"
	env, err := SealBackupEnvelope(payload, pass)
	if err != nil {
		t.Fatalf("SealBackupEnvelope: %v", err)
	}
	opened, err := OpenBackupEnvelope(env, pass)
	if err != nil || string(opened) != string(payload) {
		t.Fatalf("OpenBackupEnvelope mismatch: %q, %v", string(opened), err)
	}
	// Sample flips across magic, length prefix, header JSON, and trailing tag/ciphertext.
	offsets := []int{0, 7, 8, 10, len(env) / 2, len(env) - 16, len(env) - 1}
	for _, off := range offsets {
		if off < 0 || off >= len(env) {
			continue
		}
		mut := append([]byte(nil), env...)
		mut[off] ^= 0x01
		if _, err := OpenBackupEnvelope(mut, pass); err == nil {
			t.Fatalf("OpenBackupEnvelope accepted bit flip at offset %d", off)
		}
	}
}
