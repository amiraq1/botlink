package server

import (
	"strings"
	"testing"
)

func TestRedactLogCoversHexAndPrefixedSecrets(t *testing.T) {
	msg := "store error: api_key=sk-abcdefghijklmnopqrstuvwxyz failed for token 0123456789abcdef0123456789abcdef"
	got := redactLog(msg)
	if strings.Contains(got, "sk-abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("prefixed secret not redacted: %s", got)
	}
	if strings.Contains(got, "0123456789abcdef0123456789abcdef") {
		t.Fatalf("hex token not redacted: %s", got)
	}
}
