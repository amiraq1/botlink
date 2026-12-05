package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/amiraq1/botlink/internal/store"
	"github.com/amiraq1/botlink/internal/tools"
	_ "github.com/amiraq1/botlink/internal/tools/builtin"
)

// protocolV1Dir locates docs/protocol/v1 relative to internal/server.
func protocolV1Dir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "docs", "protocol", "v1")
	if _, err := os.Stat(filepath.Join(dir, "openapi.json")); err != nil {
		t.Fatalf("protocol v1 openapi.json not found at %s: %v", dir, err)
	}
	return dir
}

type schemaRegistry struct {
	baseDir string
	docs    map[string]map[string]any
}

func loadSchemaRegistry(t *testing.T) *schemaRegistry {
	t.Helper()
	reg := &schemaRegistry{
		baseDir: protocolV1Dir(t),
		docs:    make(map[string]map[string]any),
	}
	files := []string{
		"openapi.json",
		"schemas/error.schema.json",
		"schemas/usage.schema.json",
		"schemas/message.schema.json",
		"schemas/public-tool.schema.json",
		"schemas/room-state.schema.json",
		"schemas/reply-request.schema.json",
		"schemas/reply-response.schema.json",
		"schemas/tool-call-request.schema.json",
		"schemas/tool-call-response.schema.json",
		"schemas/sse-event.schema.json",
	}
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(reg.baseDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var doc map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		reg.docs[rel] = doc
	}
	return reg
}

func (r *schemaRegistry) resolveRef(currentDoc string, ref string) (string, map[string]any, error) {
	parts := strings.SplitN(ref, "#", 2)
	targetDoc := currentDoc
	if parts[0] != "" {
		joined := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(currentDoc), filepath.FromSlash(parts[0]))))
		targetDoc = joined
	}
	doc, ok := r.docs[targetDoc]
	if !ok {
		return "", nil, fmt.Errorf("unknown schema document %q (from ref %q in %q)", targetDoc, ref, currentDoc)
	}
	if len(parts) == 1 || parts[1] == "" {
		return targetDoc, doc, nil
	}
	pointer := strings.TrimPrefix(parts[1], "/")
	var cur any = doc
	for _, seg := range strings.Split(pointer, "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return "", nil, fmt.Errorf("pointer %q traversed non-object in %q", ref, targetDoc)
		}
		next, exists := m[seg]
		if !exists {
			return "", nil, fmt.Errorf("pointer segment %q missing for ref %q in %q", seg, ref, targetDoc)
		}
		cur = next
	}
	sub, ok := cur.(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("ref %q in %q does not resolve to an object", ref, targetDoc)
	}
	return targetDoc, sub, nil
}

func decodeJSONValue(t *testing.T, body []byte) any {
	t.Helper()
	var val any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&val); err != nil {
		t.Fatalf("decode JSON %q: %v", string(body), err)
	}
	return val
}

func (r *schemaRegistry) validateSchema(docName string, schema map[string]any, val any, path string) error {
	if ref, ok := schema["$ref"].(string); ok {
		nextDoc, nextSchema, err := r.resolveRef(docName, ref)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return r.validateSchema(nextDoc, nextSchema, val, path)
	}

	if oneOfRaw, ok := schema["oneOf"].([]any); ok {
		var errs []string
		matched := 0
		for _, item := range oneOfRaw {
			sub, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if err := r.validateSchema(docName, sub, val, path); err == nil {
				matched++
			} else {
				errs = append(errs, err.Error())
			}
		}
		if matched != 1 {
			return fmt.Errorf("%s: oneOf matched %d branches (want 1); errors: %s", path, matched, strings.Join(errs, "; "))
		}
		return nil
	}

	if expectedConst, hasConst := schema["const"]; hasConst {
		if !jsonEqual(val, expectedConst) {
			return fmt.Errorf("%s: got %v, want const %v", path, val, expectedConst)
		}
	}

	if enumRaw, ok := schema["enum"].([]any); ok {
		okMatch := false
		for _, allowed := range enumRaw {
			if jsonEqual(val, allowed) {
				okMatch = true
				break
			}
		}
		if !okMatch {
			return fmt.Errorf("%s: value %v not in enum %v", path, val, enumRaw)
		}
	}

	if typeSpec, ok := schema["type"]; ok {
		if err := checkJSONType(typeSpec, val, path); err != nil {
			return err
		}
	}

	switch v := val.(type) {
	case string:
		if minLen, ok := asInt(schema["minLength"]); ok && len([]rune(v)) < minLen {
			return fmt.Errorf("%s: string len %d < minLength %d", path, len([]rune(v)), minLen)
		}
		if maxLen, ok := asInt(schema["maxLength"]); ok && len([]rune(v)) > maxLen {
			return fmt.Errorf("%s: string len %d > maxLength %d", path, len([]rune(v)), maxLen)
		}
		if pat, ok := schema["pattern"].(string); ok {
			re, err := regexp.Compile(pat)
			if err != nil {
				return fmt.Errorf("%s: invalid regex %q: %w", path, pat, err)
			}
			if !re.MatchString(v) {
				return fmt.Errorf("%s: %q does not match pattern %q", path, v, pat)
			}
		}
	case json.Number:
		if minVal, ok := asInt64(schema["minimum"]); ok {
			n, err := v.Int64()
			if err != nil {
				return fmt.Errorf("%s: expected integer for minimum check, got %q", path, v)
			}
			if n < minVal {
				return fmt.Errorf("%s: %d < minimum %d", path, n, minVal)
			}
		}
	case []any:
		if maxItems, ok := asInt(schema["maxItems"]); ok && len(v) > maxItems {
			return fmt.Errorf("%s: array len %d > maxItems %d", path, len(v), maxItems)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, elem := range v {
				if err := r.validateSchema(docName, itemSchema, elem, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		if reqRaw, ok := schema["required"].([]any); ok {
			for _, rk := range reqRaw {
				key, _ := rk.(string)
				if _, present := v[key]; !present {
					return fmt.Errorf("%s: missing required field %q", path, key)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		disallowExtra, hasAddl := schema["additionalProperties"].(bool)
		for k, propVal := range v {
			propSchemaAny, known := props[k]
			if !known {
				if hasAddl && !disallowExtra {
					return fmt.Errorf("%s: unexpected additional property %q", path, k)
				}
				continue
			}
			propSchema, ok := propSchemaAny.(map[string]any)
			if !ok {
				continue
			}
			if err := r.validateSchema(docName, propSchema, propVal, path+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkJSONType(typeSpec any, val any, path string) error {
	var allowed []string
	switch ts := typeSpec.(type) {
	case string:
		allowed = []string{ts}
	case []any:
		for _, item := range ts {
			if s, ok := item.(string); ok {
				allowed = append(allowed, s)
			}
		}
	default:
		return nil
	}
	actual := jsonTypeOf(val)
	for _, a := range allowed {
		if a == actual || (a == "number" && actual == "integer") {
			return nil
		}
	}
	return fmt.Errorf("%s: got type %s (%v), want %v", path, actual, val, allowed)
}

func jsonTypeOf(val any) string {
	switch v := val.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case json.Number:
		if _, err := v.Int64(); err == nil {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", val)
	}
}

func jsonEqual(a, b any) bool {
	if an, ok := a.(json.Number); ok {
		if bn, ok := b.(json.Number); ok {
			return an.String() == bn.String()
		}
	}
	return fmt.Sprintf("%T:%v", a, a) == fmt.Sprintf("%T:%v", b, b)
}

func asInt(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return int(i), true
}

func asInt64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

func collectRefs(v any, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		if ref, ok := x["$ref"].(string); ok {
			*out = append(*out, ref)
		}
		for _, val := range x {
			collectRefs(val, out)
		}
	case []any:
		for _, item := range x {
			collectRefs(item, out)
		}
	}
}

func TestProtocolV1SpecIntegrity(t *testing.T) {
	reg := loadSchemaRegistry(t)
	openapi := reg.docs["openapi.json"]
	if openapi["openapi"] != "3.1.0" {
		t.Fatalf("openapi version = %v; want 3.1.0", openapi["openapi"])
	}
	paths, ok := openapi["paths"].(map[string]any)
	if !ok {
		t.Fatal("openapi.json missing paths object")
	}
	wantPaths := []string{
		"/healthz",
		"/api/room/{token}",
		"/api/room/{token}/reply",
		"/api/room/{token}/tool-call",
		"/api/room/{token}/events",
	}
	for _, p := range wantPaths {
		if _, exists := paths[p]; !exists {
			t.Errorf("openapi.json missing documented path %q", p)
		}
	}

	// Verify every $ref across openapi.json and all schema files resolves cleanly.
	for name, doc := range reg.docs {
		var refs []string
		collectRefs(doc, &refs)
		for _, ref := range refs {
			if _, _, err := reg.resolveRef(name, ref); err != nil {
				t.Errorf("broken $ref in %s: %v", name, err)
			}
		}
	}

	// Verify protocol docs and agent room UI baseline remain present.
	if _, err := os.Stat(filepath.Join(reg.baseDir, "README.md")); err != nil {
		t.Errorf("missing docs/protocol/v1/README.md: %v", err)
	}
	if _, err := os.Stat(filepath.Join("..", "..", "docs", "ui-audit", "agent-room-innertext-baseline.txt")); err != nil {
		t.Errorf("missing agent-room-innertext-baseline.txt: %v", err)
	}
}

func TestProtocolV1HealthzContract(t *testing.T) {
	srv, _ := newTestServer(t, "secret123")
	rec := doReq(t, srv, "GET", "/healthz", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz = %d; want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q; want text/plain; charset=utf-8", ct)
	}
	if rec.Body.String() != "ok\n" {
		t.Errorf("body = %q; want %q", rec.Body.String(), "ok\\n")
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q; want no-referrer", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q; want nosniff", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q; want DENY", got)
	}
}

func TestProtocolV1RoomStateAndETagContract(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	if err := tools.SyncBuiltinTools(context.Background(), st, time.Now().UnixMilli()); err != nil {
		t.Fatalf("SyncBuiltinTools: %v", err)
	}
	id := createPerfGroup(t, st, []store.MemberInput{
		{Name: "Alpha", RoleTitle: "Planner"},
		{Name: "Beta", RoleTitle: "Reviewer"},
	})
	tCalc, err := st.GetToolByName(context.Background(), "calculate")
	if err != nil {
		t.Fatalf("GetToolByName: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), id, "bot_1", tCalc.ID, true, 3); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}
	if err := st.SendLeaderMessage(context.Background(), id, "Start protocol review", time.Now().UnixMilli()); err != nil {
		t.Fatalf("SendLeaderMessage: %v", err)
	}
	token := tokenFor(t, st, id, "bot_1")

	rec := doReq(t, srv, "GET", "/api/room/"+token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/room/{token} = %d (%s)", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Errorf("Cache-Control = %q; want private, no-cache", cc)
	}
	etag := rec.Header().Get("ETag")
	if ok, _ := regexp.MatchString(`^W/"[0-9a-f]+"$`, etag); !ok {
		t.Errorf("ETag = %q; does not match WeakETag contract", etag)
	}
	bodyBytes := rec.Body.Bytes()
	if strings.Contains(string(bodyBytes), token) {
		t.Fatal("security contract breach: GET /api/room/{token} leaked agent token")
	}
	val := decodeJSONValue(t, bodyBytes)
	if err := reg.validateSchema("schemas/room-state.schema.json", reg.docs["schemas/room-state.schema.json"], val, "$"); err != nil {
		t.Fatalf("RoomState contract violation: %v\nbody: %s", err, string(bodyBytes))
	}

	// Conditional GET -> 304 empty body.
	req304 := httptest.NewRequest("GET", "/api/room/"+token, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("conditional GET = %d (%d bytes); want 304 empty", rec304.Code, rec304.Body.Len())
	}

	// Set rolePrompt live and verify updated RoomState still satisfies schema + invalidates ETag.
	if err := st.SetMemberRolePrompt(context.Background(), id, "bot_1", "Review SQLite migrations.", time.Now().UnixMilli()); err != nil {
		t.Fatalf("SetMemberRolePrompt: %v", err)
	}
	reqRole := httptest.NewRequest("GET", "/api/room/"+token, nil)
	reqRole.Header.Set("If-None-Match", etag)
	recRole := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRole, reqRole)
	if recRole.Code != http.StatusOK {
		t.Fatalf("after rolePrompt update = %d; want 200", recRole.Code)
	}
	roleVal := decodeJSONValue(t, recRole.Body.Bytes())
	if err := reg.validateSchema("schemas/room-state.schema.json", reg.docs["schemas/room-state.schema.json"], roleVal, "$.withRolePrompt"); err != nil {
		t.Fatalf("RoomState with rolePrompt contract violation: %v", err)
	}

	// Unknown token -> HTTP 200 JSON null.
	recNull := doReq(t, srv, "GET", "/api/room/nonexistent-token-0000", nil)
	if recNull.Code != http.StatusOK || recNull.Body.String() != "null" {
		t.Fatalf("unknown token = %d %q; want 200 null", recNull.Code, recNull.Body.String())
	}
}

func TestProtocolV1ReplyAndDeduplicationContract(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	id := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, id, "bot_1")

	// Valid turn reply -> accepted: true.
	rec := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "First reply on turn 1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reply = %d (%s)", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Errorf("Cache-Control = %q; want private, no-cache", cc)
	}
	val := decodeJSONValue(t, rec.Body.Bytes())
	if err := reg.validateSchema("schemas/reply-response.schema.json", reg.docs["schemas/reply-response.schema.json"], val, "$"); err != nil {
		t.Fatalf("ReplyResponse contract violation: %v", err)
	}
	if obj := val.(map[string]any); obj["accepted"] != true {
		t.Fatalf("accepted = %v; want true", obj["accepted"])
	}

	// Duplicate/stale turnSeq -> HTTP 200 accepted: false.
	dup := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "Duplicate reply",
	})
	if dup.Code != http.StatusOK {
		t.Fatalf("duplicate reply = %d; want 200", dup.Code)
	}
	dupVal := decodeJSONValue(t, dup.Body.Bytes())
	if err := reg.validateSchema("schemas/reply-response.schema.json", reg.docs["schemas/reply-response.schema.json"], dupVal, "$"); err != nil {
		t.Fatalf("duplicate ReplyResponse contract violation: %v", err)
	}
	if obj := dupVal.(map[string]any); obj["accepted"] != false {
		t.Fatalf("duplicate accepted = %v; want false", obj["accepted"])
	}

	// Unknown field -> 400 error envelope.
	badField := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 2,
		"content":         "hello",
		"unknownField":    true,
	})
	assertErrorContract(t, reg, badField, http.StatusBadRequest)

	// Body > 64 KiB -> 413 error envelope.
	tooBig := strings.Repeat("a", maxRoomPayloadBytes+100)
	oversize := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 2,
		"content":         tooBig,
	})
	assertErrorContract(t, reg, oversize, http.StatusRequestEntityTooLarge)

	// Unknown token -> 404 error envelope.
	notFound := doReq(t, srv, "POST", "/api/room/missing-token/reply", map[string]any{
		"expectedTurnSeq": 1,
		"content":         "hello",
	})
	assertErrorContract(t, reg, notFound, http.StatusNotFound)
}

func TestProtocolV1ToolCallContract(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	if err := tools.SyncBuiltinTools(context.Background(), st, time.Now().UnixMilli()); err != nil {
		t.Fatalf("SyncBuiltinTools: %v", err)
	}
	id := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	tCalc, err := st.GetToolByName(context.Background(), "calculate")
	if err != nil {
		t.Fatalf("GetToolByName: %v", err)
	}
	if err := st.SetMemberTool(context.Background(), id, "bot_1", tCalc.ID, true, 3); err != nil {
		t.Fatalf("SetMemberTool: %v", err)
	}
	token := tokenFor(t, st, id, "bot_1")

	// Valid tool call -> 200 ToolCallResponse.
	rec := doReq(t, srv, "POST", "/api/room/"+token+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"arguments":       map[string]any{"expression": "6 * 7"},
		"callId":          "contract-call-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tool-call = %d (%s)", rec.Code, rec.Body.String())
	}
	val := decodeJSONValue(t, rec.Body.Bytes())
	if err := reg.validateSchema("schemas/tool-call-response.schema.json", reg.docs["schemas/tool-call-response.schema.json"], val, "$"); err != nil {
		t.Fatalf("ToolCallResponse contract violation: %v", err)
	}
	if obj := val.(map[string]any); obj["status"] != "success" {
		t.Fatalf("tool status = %v; want success", obj["status"])
	}

	// Idempotent replay with same callId -> 200 with cached: true.
	replay := doReq(t, srv, "POST", "/api/room/"+token+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"arguments":       map[string]any{"expression": "6 * 7"},
		"callId":          "contract-call-1",
	})
	if replay.Code != http.StatusOK {
		t.Fatalf("replay tool-call = %d (%s)", replay.Code, replay.Body.String())
	}
	replayVal := decodeJSONValue(t, replay.Body.Bytes())
	if err := reg.validateSchema("schemas/tool-call-response.schema.json", reg.docs["schemas/tool-call-response.schema.json"], replayVal, "$"); err != nil {
		t.Fatalf("cached ToolCallResponse contract violation: %v", err)
	}
	if obj := replayVal.(map[string]any); obj["cached"] != true {
		t.Fatalf("cached = %v; want true", obj["cached"])
	}

	// Invalid callId -> 400 error envelope.
	badCallID := doReq(t, srv, "POST", "/api/room/"+token+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "calculate",
		"callId":          "bad call id!",
	})
	assertErrorContract(t, reg, badCallID, http.StatusBadRequest)

	// Unassigned tool -> 403 error envelope.
	unassigned := doReq(t, srv, "POST", "/api/room/"+token+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "get_time",
		"callId":          "contract-call-2",
	})
	assertErrorContract(t, reg, unassigned, http.StatusForbidden)

	// Unknown tool -> 404 error envelope.
	missingTool := doReq(t, srv, "POST", "/api/room/"+token+"/tool-call", map[string]any{
		"expectedTurnSeq": 1,
		"tool":            "no_such_tool",
		"callId":          "contract-call-3",
	})
	assertErrorContract(t, reg, missingTool, http.StatusNotFound)
}

func TestProtocolV1RateLimitContract(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	id := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, id, "bot_1")

	// 1. Exhaust roomPOSTLimiter (10/min per IP+token).
	for i := 0; i < 10; i++ {
		rec := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
			"expectedTurnSeq": 999,
			"content":         "probe",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("reply %d = %d; want 200 before rate limit", i+1, rec.Code)
		}
	}
	limited := doReq(t, srv, "POST", "/api/room/"+token+"/reply", map[string]any{
		"expectedTurnSeq": 999,
		"content":         "probe",
	})
	assertRateLimitedContract(t, reg, limited)

	// 2. Exhaust badTokenLimiter (15/min per IP).
	for i := 0; i < 15; i++ {
		rec := doReq(t, srv, "GET", fmt.Sprintf("/api/room/unknown-tok-%02d", i), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("bad token probe %d = %d; want 200 null before limit", i+1, rec.Code)
		}
	}
	badLimited := doReq(t, srv, "GET", "/api/room/unknown-tok-99", nil)
	assertRateLimitedContract(t, reg, badLimited)
}

func TestProtocolV1SSEEventsContract(t *testing.T) {
	reg := loadSchemaRegistry(t)
	srv, st := newTestServer(t, "secret123")
	id := createPerfGroup(t, st, []store.MemberInput{{Name: "Alpha"}, {Name: "Beta"}})
	token := tokenFor(t, st, id, "bot_1")

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.Close()
		ts.Close()
	})

	headers, body := streamLines(t, ts, "/api/room/"+token+"/events", nil, func() {
		_ = st.SendLeaderMessage(context.Background(), id, "sse trigger", time.Now().UnixMilli())
	}, "change")

	if ct := headers.Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Errorf("SSE Content-Type = %q; want text/event-stream; charset=utf-8", ct)
	}
	if cc := headers.Get("Cache-Control"); cc != "no-cache, no-transform" {
		t.Errorf("SSE Cache-Control = %q; want no-cache, no-transform", cc)
	}
	if !strings.Contains(body, "event: ready\n") || !strings.Contains(body, "event: change\n") {
		t.Fatalf("SSE stream missing expected events:\n%s", body)
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "data: ") {
			payload := decodeJSONValue(t, []byte(strings.TrimPrefix(line, "data: ")))
			if err := reg.validateSchema("schemas/sse-event.schema.json", reg.docs["schemas/sse-event.schema.json"], payload, "sse.data"); err != nil {
				t.Fatalf("SSE data contract violation: %v (line=%q)", err, line)
			}
		}
	}

	// Unknown token on SSE endpoint -> 404 error envelope.
	resp, err := http.Get(ts.URL + "/api/room/unknown-sse-token/events")
	if err != nil {
		t.Fatalf("GET unknown SSE: %v", err)
	}
	defer resp.Body.Close()
	rawErr, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown SSE status = %d; want 404", resp.StatusCode)
	}
	errVal := decodeJSONValue(t, rawErr)
	if err := reg.validateSchema("schemas/error.schema.json", reg.docs["schemas/error.schema.json"], errVal, "$"); err != nil {
		t.Fatalf("SSE 404 error contract violation: %v", err)
	}
}

func TestProtocolV1Phase3ForwardCompatibility(t *testing.T) {
	reg := loadSchemaRegistry(t)

	usageTokens := map[string]any{
		"promptTokens":     json.Number("120"),
		"completionTokens": json.Number("45"),
		"totalTokens":      json.Number("165"),
	}
	usageCost := map[string]any{
		"costMicros":    json.Number("250"),
		"estCostMicros": json.Number("240"),
		"currency":      "USD",
		"costBasis":     "usage",
		"costConfirmed": true,
	}

	// RoomState with optional Phase 3 tokens and cost fields.
	roomWithUsage := map[string]any{
		"status":      "running",
		"botId":       "bot_1",
		"botName":     "Alpha",
		"roleTitle":   "Planner",
		"groupName":   "Phase 3 Preview",
		"onlineNames": []any{"Alpha", "Beta"},
		"turnSeq":     json.Number("2"),
		"maxTurns":    json.Number("20"),
		"topic":       "Metering",
		"isYourTurn":  true,
		"messages": []any{
			map[string]any{
				"id":          json.Number("10"),
				"groupId":     json.Number("1"),
				"turnSeq":     json.Number("1"),
				"senderBotId": "bot_2",
				"senderName":  "Beta",
				"senderColor": "#A855F7",
				"role":        "bot",
				"content":     "Ready",
				"createdAt":   json.Number("1764930000000"),
				"tokens":      usageTokens,
				"cost":        usageCost,
			},
		},
		"tools":  []any{},
		"tokens": usageTokens,
		"cost":   usageCost,
	}
	if err := reg.validateSchema("schemas/room-state.schema.json", reg.docs["schemas/room-state.schema.json"], roomWithUsage, "roomWithUsage"); err != nil {
		t.Fatalf("Phase 3 RoomState compatibility failed: %v", err)
	}

	// ReplyResponse with optional Phase 3 tokens and cost (both populated and null).
	replyWithUsage := map[string]any{
		"accepted": true,
		"tokens":   usageTokens,
		"cost":     nil,
	}
	if err := reg.validateSchema("schemas/reply-response.schema.json", reg.docs["schemas/reply-response.schema.json"], replyWithUsage, "replyWithUsage"); err != nil {
		t.Fatalf("Phase 3 ReplyResponse compatibility failed: %v", err)
	}
}

func assertErrorContract(t *testing.T, reg *schemaRegistry, rec *httptest.ResponseRecorder, wantStatus int) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d (%s); want %d", rec.Code, rec.Body.String(), wantStatus)
	}
	val := decodeJSONValue(t, rec.Body.Bytes())
	if err := reg.validateSchema("schemas/error.schema.json", reg.docs["schemas/error.schema.json"], val, "$"); err != nil {
		t.Fatalf("ErrorResponse contract violation: %v (body=%s)", err, rec.Body.String())
	}
}

func assertRateLimitedContract(t *testing.T, reg *schemaRegistry, rec *httptest.ResponseRecorder) {
	t.Helper()
	assertErrorContract(t, reg, rec, http.StatusTooManyRequests)
	retryAfter := rec.Header().Get("Retry-After")
	n, err := strconv.Atoi(retryAfter)
	if err != nil || n < 1 {
		t.Fatalf("Retry-After = %q; want positive integer seconds", retryAfter)
	}
}
