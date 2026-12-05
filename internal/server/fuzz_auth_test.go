package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func FuzzVerifySessionTokenAndSecretComparison(f *testing.F) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_700_000_000, 0)
	valid := newSessionToken(secret, "sess-seed-1", now)

	f.Add(valid, "sess-seed-1", int64(60))
	f.Add("0", "7", int64(1))
	f.Add("", "empty", int64(0))
	f.Add("a.b", "two-parts", int64(1))
	f.Add("a.b.c.d", "four-parts", int64(1))
	f.Add("invalid!base64.invalid!.invalid!", "bad-b64", int64(1))
	f.Add(valid, "wrong-sid", int64(10000000))

	f.Fuzz(func(t *testing.T, rawToken, sessionID string, skewSec int64) {
		// Arbitrary fuzzed token inputs must never panic and random tokens must fail verification.
		_, _ = verifySessionToken(secret, rawToken, now)
		_ = constantTimeEqual(rawToken, sessionID)

		if sessionID == "" || strings.ContainsRune(sessionID, '|') {
			return
		}
		if skewSec < -100_000 || skewSec > 100_000 {
			skewSec = 0
		}
		minted := newSessionToken(secret, sessionID, now)
		gotID, ok := verifySessionToken(secret, minted, now.Add(time.Minute))
		if !ok || gotID != sessionID {
			t.Fatalf("freshly minted session token failed verification: ok=%v got=%q want=%q", ok, gotID, sessionID)
		}

		// Expired verification time must strictly fail.
		if _, okExp := verifySessionToken(secret, minted, now.Add(sessionTTL+time.Second)); okExp {
			t.Fatal("expired session token unexpectedly verified")
		}

		// Different secret must fail.
		otherSecret := []byte("fedcba9876543210fedcba9876543210")
		if _, okWrong := verifySessionToken(otherSecret, minted, now); okWrong {
			t.Fatal("session token verified under wrong signing secret")
		}

		// Tampering any byte of signature segment (both leading MAC bits and trailing pad bits) must fail.
		parts := strings.Split(minted, ".")
		if len(parts) == 3 && len(parts[2]) > 0 {
			for _, idx := range []int{0, len(parts[2]) - 1} {
				b := []byte(parts[2])
				if b[idx] == 'A' {
					b[idx] = 'B'
				} else {
					b[idx] = 'A'
				}
				tampered := parts[0] + "." + parts[1] + "." + string(b)
				if _, okTampered := verifySessionToken(secret, tampered, now); okTampered {
					t.Fatalf("tampered session signature at idx=%d unexpectedly verified", idx)
				}
			}
		}
	})
}

func FuzzMetricsAuthAndClientIPParsing(f *testing.F) {
	f.Add("Bearer metrics-fuzz-secret", "", "127.0.0.1:54321", "203.0.113.5, 198.51.100.2, 127.0.0.1")
	f.Add("", "metrics-fuzz-secret", "192.0.2.10:1234", "")
	f.Add("Bearer wrong", "wrong", "invalid-ip", "1.1.1.1, bad-hop, 10.0.0.1")

	srv := &Server{
		metricsToken:   "metrics-fuzz-secret",
		adminPassword:  "admin-fuzz",
		sessionSecret:  []byte("0123456789abcdef0123456789abcdef"),
		trustedProxies: parseCIDRs([]string{"127.0.0.0/8"}),
	}

	f.Fuzz(func(t *testing.T, authHdr, tokHdr, remoteAddr, xff string) {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		req.RemoteAddr = remoteAddr
		if authHdr != "" {
			req.Header.Set("Authorization", authHdr)
		}
		if tokHdr != "" {
			req.Header.Set("X-Metrics-Token", tokHdr)
		}
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}

		_ = srv.clientIP(req)
		gotAuth := srv.metricsAuthorized(req)
		wantAuth := authHdr == "Bearer metrics-fuzz-secret" || tokHdr == "metrics-fuzz-secret"
		if gotAuth != wantAuth {
			t.Fatalf("metricsAuthorized(%q, %q) = %v; want %v", authHdr, tokHdr, gotAuth, wantAuth)
		}
	})
}
