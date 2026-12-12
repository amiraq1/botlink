package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// adminContractDir locates docs/protocol/admin-api relative to internal/server.
func adminContractDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "docs", "protocol", "admin-api")
	if _, err := os.Stat(filepath.Join(dir, "openapi.json")); err != nil {
		t.Fatalf("admin api openapi.json not found at %s: %v", dir, err)
	}
	return dir
}

// loadAdminOpenAPI parses the Admin API specification with json.Number so
// numeric constraints compare exactly.
func loadAdminOpenAPI(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(adminContractDir(t), "openapi.json"))
	if err != nil {
		t.Fatalf("read admin openapi.json: %v", err)
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("parse admin openapi.json: %v", err)
	}
	return doc
}

// adminRoute is one registered route of the Go server.
type adminRoute struct {
	Method string
	Path   string
}

// outOfContractRoutes are registered by Server.routes but intentionally kept
// out of the mobile contract. Every entry needs a written reason; the coverage
// test still requires them to be listed in declaredAdminRoutes so the decision
// is explicit rather than an accidental omission.
var outOfContractRoutes = map[string]string{
	"GET /":        "static frontend assets served from disk; the Android client is a separate binary and never fetches them",
	"GET /metrics": "operator-only Prometheus probe guarded by a bearer token; not part of the admin or room surface a mobile client can use",
}

// declaredAdminRoutes lists every route the server registers, including the
// public and health endpoints. It is a literal mirror of Server.routes so a new
// handler forces a decision about the mobile contract.
func declaredAdminRoutes() []adminRoute {
	return []adminRoute{
		{"GET", "/"},
		{"GET", "/healthz"},
		{"GET", "/metrics"},

		{"POST", "/api/auth/login"},
		{"POST", "/api/auth/logout"},
		{"GET", "/api/auth/me"},

		{"GET", "/api/room/{token}"},
		{"POST", "/api/room/{token}/reply"},
		{"POST", "/api/room/{token}/note"},
		{"POST", "/api/room/{token}/tool-call"},
		{"GET", "/api/room/{token}/events"},

		{"GET", "/api/admin/groups"},
		{"POST", "/api/admin/groups"},
		{"GET", "/api/admin/groups/{id}"},
		{"DELETE", "/api/admin/groups/{id}"},
		{"GET", "/api/admin/groups/{id}/health"},
		{"GET", "/api/admin/groups/{id}/runs"},
		{"GET", "/api/admin/runs/{runId}/turns"},
		{"POST", "/api/admin/groups/{id}/budget"},
		{"POST", "/api/admin/groups/{id}/policy"},
		{"POST", "/api/admin/groups/{id}/moderate-stop"},
		{"GET", "/api/admin/policies"},
		{"GET", "/api/admin/templates"},
		{"GET", "/api/admin/templates/{slug}"},
		{"POST", "/api/admin/groups/from-template"},
		{"GET", "/api/admin/personas"},
		{"POST", "/api/admin/personas"},
		{"GET", "/api/admin/personas/{id}"},
		{"PATCH", "/api/admin/personas/{id}"},
		{"DELETE", "/api/admin/personas/{id}"},
		{"POST", "/api/admin/policies"},
		{"GET", "/api/admin/groups/{id}/events.jsonl"},
		{"GET", "/api/admin/groups/{id}/events"},
		{"POST", "/api/admin/groups/{id}/leader-message"},
		{"POST", "/api/admin/groups/{id}/skip"},
		{"POST", "/api/admin/groups/{id}/pause"},
		{"POST", "/api/admin/groups/{id}/resume"},
		{"POST", "/api/admin/groups/{id}/stop"},
		{"POST", "/api/admin/groups/{id}/turn-mode"},
		{"POST", "/api/admin/groups/{id}/max-turns"},
		{"POST", "/api/admin/groups/{id}/members"},
		{"DELETE", "/api/admin/groups/{id}/members/{botId}"},
		{"POST", "/api/admin/groups/{id}/members/{botId}/rotate-token"},
		{"POST", "/api/admin/groups/{id}/members/{botId}/role-prompt"},
		{"PUT", "/api/admin/groups/{id}/shared-context"},
		{"POST", "/api/admin/groups/{id}/skills"},
		{"DELETE", "/api/admin/groups/{id}/skills/{skillId}"},
		{"POST", "/api/admin/groups/{id}/summaries"},
		{"POST", "/api/admin/sessions/revoke-all"},
		{"POST", "/api/admin/backup/export"},
		{"POST", "/api/admin/backup/restore"},

		{"GET", "/api/admin/tools"},
		{"POST", "/api/admin/tools"},
		{"GET", "/api/admin/tools/{toolId}"},
		{"PUT", "/api/admin/tools/{toolId}"},
		{"POST", "/api/admin/tools/{toolId}/enable"},
		{"DELETE", "/api/admin/tools/{toolId}"},
		{"POST", "/api/admin/tools/{toolId}/test"},

		{"GET", "/api/admin/groups/{id}/member-tools"},
		{"POST", "/api/admin/groups/{id}/members/{botId}/tools/{toolId}"},
		{"DELETE", "/api/admin/groups/{id}/members/{botId}/tools/{toolId}"},

		{"GET", "/api/admin/groups/{id}/tool-calls"},

		{"GET", "/api/admin/groups/{id}/managed-agents"},
		{"POST", "/api/admin/groups/{id}/managed-agents"},
		{"PUT", "/api/admin/groups/{id}/managed-agents/{botId}"},
		{"DELETE", "/api/admin/groups/{id}/managed-agents/{botId}"},

		{"GET", "/api/admin/groups/{id}/agent-runs"},
		{"POST", "/api/admin/groups/{id}/agent-runs/{runId}/retry"},
		{"POST", "/api/admin/groups/{id}/agent-runs/{runId}/cancel"},
		{"GET", "/api/admin/groups/{id}/agents/{botId}/usage"},

		{"GET", "/api/admin/llm/connections"},
		{"POST", "/api/admin/llm/connections"},
		{"PUT", "/api/admin/llm/connections/{id}"},
		{"DELETE", "/api/admin/llm/connections/{id}"},
		{"POST", "/api/admin/llm/connections/{id}/check"},
		{"GET", "/api/admin/llm/connections/{id}/prices"},
		{"PUT", "/api/admin/llm/connections/{id}/prices/{model}"},
		{"DELETE", "/api/admin/llm/connections/{id}/prices/{model}"},
	}
}

// operations returns the {method, path} pairs documented in the spec, sorted.
func documentedOperations(t *testing.T, doc map[string]any) []string {
	t.Helper()
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatal("openapi.json has no paths object")
	}
	var out []string
	for p, raw := range paths {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("path %q is not an object", p)
		}
		for method := range item {
			switch method {
			case "get", "put", "post", "delete", "patch":
				out = append(out, strings.ToUpper(method)+" "+p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// TestAdminAPIContractCoversEveryRoute is the anti-drift gate: adding a Go
// route without documenting it in docs/protocol/admin-api/openapi.json fails
// the build, which is exactly the "zero guessing" rule the Android plan asks
// for.
func TestAdminAPIContractCoversEveryRoute(t *testing.T) {
	doc := loadAdminOpenAPI(t)
	documented := documentedOperations(t, doc)
	docSet := make(map[string]bool, len(documented))
	for _, op := range documented {
		docSet[op] = true
	}

	var serverOps []string
	serverSet := make(map[string]bool)
	for _, rt := range declaredAdminRoutes() {
		key := rt.Method + " " + rt.Path
		if serverSet[key] {
			t.Fatalf("duplicate route in declaredAdminRoutes: %s", key)
		}
		serverSet[key] = true
		serverOps = append(serverOps, key)
	}

	for _, op := range serverOps {
		if !docSet[op] {
			if reason, excluded := outOfContractRoutes[op]; excluded {
				if strings.TrimSpace(reason) == "" {
					t.Errorf("route %q is excluded from the contract without a reason", op)
				}
				continue
			}
			t.Errorf("route %q is registered in Server.routes but missing from docs/protocol/admin-api/openapi.json", op)
		}
	}
	for _, op := range documented {
		if !serverSet[op] {
			t.Errorf("operation %q is documented but not registered in declaredAdminRoutes", op)
		}
		if _, excluded := outOfContractRoutes[op]; excluded {
			t.Errorf("operation %q is documented and also marked out of contract; pick one", op)
		}
	}

	// The list above must stay a faithful mirror of the real mux. Compare it
	// against a scrape of the route table so a forgotten entry is caught.
	source, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	var scraped []string
	for _, line := range strings.Split(string(source), "\n") {
		const marker = "s.mux.HandleFunc(\""
		idx := strings.Index(line, marker)
		if idx < 0 {
			continue
		}
		rest := line[idx+len(marker):]
		end := strings.Index(rest, "\"")
		if end < 0 {
			continue
		}
		spec := rest[:end]
		parts := strings.SplitN(spec, " ", 2)
		if len(parts) != 2 {
			// A method-less pattern ("/healthz") answers every verb; the
			// contract only promises GET, which is how declaredAdminRoutes
			// records it.
			if strings.HasPrefix(spec, "/") {
				scraped = append(scraped, "GET "+spec)
			}
			continue
		}
		scraped = append(scraped, parts[0]+" "+parts[1])
	}
	sort.Strings(scraped)
	sort.Strings(serverOps)
	if strings.Join(scraped, "\n") != strings.Join(serverOps, "\n") {
		t.Errorf("declaredAdminRoutes drifted from Server.routes.\nregistered: %v\ndeclared:   %v", scraped, serverOps)
	}
}

// TestAdminAPISpecIntegrity checks the spec is OpenAPI 3.1, self-consistent and
// that every component it references exists.
func TestAdminAPISpecIntegrity(t *testing.T) {
	doc := loadAdminOpenAPI(t)
	if doc["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %v; want 3.1.0", doc["openapi"])
	}
	info, _ := doc["info"].(map[string]any)
	if info == nil {
		t.Fatal("missing info object")
	}
	for _, key := range []string{"title", "version", "description"} {
		if s, _ := info[key].(string); strings.TrimSpace(s) == "" {
			t.Errorf("info.%s is empty", key)
		}
	}

	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	responses, _ := components["responses"].(map[string]any)
	if len(schemas) == 0 {
		t.Fatal("no component schemas")
	}

	var refs []string
	collectRefs(doc, &refs)
	for _, ref := range refs {
		if !strings.HasPrefix(ref, "#/") {
			t.Errorf("non-local $ref %q; the admin spec must be a single self-contained document", ref)
			continue
		}
		ptr := strings.TrimPrefix(ref, "#/")
		var cur any = doc
		for _, seg := range strings.Split(ptr, "/") {
			seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
			m, ok := cur.(map[string]any)
			if !ok {
				t.Errorf("$ref %q traverses a non-object", ref)
				cur = nil
				break
			}
			next, exists := m[seg]
			if !exists {
				t.Errorf("$ref %q does not resolve", ref)
				cur = nil
				break
			}
			cur = next
		}
	}

	// Every operation must declare at least one response, and every response
	// must carry a description.
	paths, _ := doc["paths"].(map[string]any)
	for p, raw := range paths {
		item, _ := raw.(map[string]any)
		for method, opRaw := range item {
			op, ok := opRaw.(map[string]any)
			if !ok {
				continue
			}
			if method == "parameters" || method == "summary" || method == "description" {
				continue
			}
			if _, ok := op["operationId"].(string); !ok {
				t.Errorf("%s %s: missing operationId", strings.ToUpper(method), p)
			}
			resp, _ := op["responses"].(map[string]any)
			if len(resp) == 0 {
				t.Errorf("%s %s: no responses", strings.ToUpper(method), p)
			}
			for code, r := range resp {
				rr, _ := r.(map[string]any)
				if _, hasRef := rr["$ref"]; hasRef {
					continue
				}
				if d, _ := rr["description"].(string); strings.TrimSpace(d) == "" {
					t.Errorf("%s %s: response %s has no description", strings.ToUpper(method), p, code)
				}
			}
		}
	}

	// The cookie auth scheme the Android client relies on must be declared.
	securitySchemes, _ := components["securitySchemes"].(map[string]any)
	if _, ok := securitySchemes["adminSession"]; !ok {
		t.Error("components.securitySchemes.adminSession is missing")
	}
	if _, ok := responses["Unauthorized"]; !ok {
		t.Error("components.responses.Unauthorized is missing")
	}
	if _, ok := responses["RateLimited"]; !ok {
		t.Error("components.responses.RateLimited is missing")
	}
}

// TestAdminAPISpecMatchesServerResponses validates live server payloads
// against the documented component schemas, so the spec cannot drift from the
// actual JSON (field names, required fields, enums, nullability).
func TestAdminAPISpecMatchesServerResponses(t *testing.T) {
	doc := loadAdminOpenAPI(t)
	validator := &inlineValidator{doc: doc}

	srv, st := newTestServer(t, "secret123")
	cookie := login(t, srv)

	// A group with two members, a leader message and a running state gives
	// every response shape real content to validate.
	created := doReq(t, srv, "POST", "/api/admin/groups", map[string]any{
		"name":        "فريق الاختبار",
		"description": "وصف تجريبي",
		"topic":       "Contract validation",
		"turnMode":    "auto_round_robin",
		"maxTurns":    12,
		"members": []map[string]any{
			{"name": "Alpha", "roleTitle": "Planner", "accentColor": "#3B82F6", "isMock": true},
			{"name": "Beta", "roleTitle": "Reviewer", "accentColor": "#A855F7", "isMock": false},
		},
	}, cookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create group = %d %s", created.Code, created.Body.String())
	}
	var createResp struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	groupPath := fmt.Sprintf("/api/admin/groups/%d", createResp.ID)
	if rec := doReq(t, srv, "POST", groupPath+"/leader-message", map[string]string{"text": "لنبدأ المراجعة"}, cookie); rec.Code != http.StatusOK {
		t.Fatalf("leader message = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := st.ListGroups(t.Context(), 0); err != nil {
		t.Fatalf("ListGroups: %v", err)
	}

	type check struct {
		label  string
		method string
		path   string
		body   any
		schema string
		code   int
	}
	checks := []check{
		{"list groups", "GET", "/api/admin/groups", nil, "GroupSummaryList", http.StatusOK},
		{"create group", "POST", "/api/admin/groups", map[string]any{
			"name": "ثانية", "description": "د", "topic": "t", "turnMode": "leader_round", "maxTurns": 5,
			"members": []map[string]any{
				{"name": "A", "roleTitle": "x", "accentColor": "#3B82F6", "isMock": true},
				{"name": "B", "roleTitle": "y", "accentColor": "#10B981", "isMock": true},
			},
		}, "CreateGroupResponse", http.StatusCreated},
		{"group detail", "GET", groupPath, nil, "GroupDetail", http.StatusOK},
		{"group detail delta", "GET", groupPath + "?after_id=0&limit=10", nil, "GroupDetail", http.StatusOK},
		{"group health", "GET", groupPath + "/health", nil, "GroupHealthReport", http.StatusOK},
		{"group runs", "GET", groupPath + "/runs?limit=10", nil, "RunRowList", http.StatusOK},
		{"policies", "GET", "/api/admin/policies", nil, "PolicyRowList", http.StatusOK},
		{"templates", "GET", "/api/admin/templates", nil, "GroupTemplateList", http.StatusOK},
		{"personas", "GET", "/api/admin/personas", nil, "PersonaRowList", http.StatusOK},
		{"tools", "GET", "/api/admin/tools", nil, "ToolList", http.StatusOK},
		{"member tools", "GET", groupPath + "/member-tools", nil, "MemberToolList", http.StatusOK},
		{"tool calls", "GET", groupPath + "/tool-calls?limit=5", nil, "ToolCallList", http.StatusOK},
		{"managed agents", "GET", groupPath + "/managed-agents", nil, "ManagedAgentList", http.StatusOK},
		{"agent runs", "GET", groupPath + "/agent-runs", nil, "AgentRunList", http.StatusOK},
		{"llm connections", "GET", "/api/admin/llm/connections", nil, "LLMConnectionList", http.StatusOK},
		{"auth me", "GET", "/api/auth/me", nil, "AuthMe", http.StatusOK},
		{"pause", "POST", groupPath + "/pause", nil, "OkResponse", http.StatusOK},
		{"resume", "POST", groupPath + "/resume", nil, "OkResponse", http.StatusOK},
		{"skip", "POST", groupPath + "/skip", nil, "OkResponse", http.StatusOK},
		{"set turn mode", "POST", groupPath + "/turn-mode", map[string]string{"mode": "leader_round"}, "OkResponse", http.StatusOK},
		{"set max turns", "POST", groupPath + "/max-turns", map[string]int64{"maxTurns": 7}, "OkResponse", http.StatusOK},
		{"unauthorized", "GET", "/api/admin/groups", nil, "Error", http.StatusUnauthorized},
		{"not found", "GET", "/api/admin/groups/99999", nil, "Error", http.StatusNotFound},
		{"invalid id", "GET", "/api/admin/groups/abc", nil, "Error", http.StatusBadRequest},
		{"invalid body", "POST", "/api/admin/groups", map[string]any{"name": "x"}, "Error", http.StatusBadRequest},
	}

	for _, c := range checks {
		t.Run(c.label, func(t *testing.T) {
			var rec *httptest.ResponseRecorder
			if c.label == "unauthorized" {
				rec = doReq(t, srv, c.method, c.path, c.body)
			} else {
				rec = doReq(t, srv, c.method, c.path, c.body, cookie)
			}
			if rec.Code != c.code {
				t.Fatalf("%s %s = %d, want %d (%s)", c.method, c.path, rec.Code, c.code, rec.Body.String())
			}
			raw, err := io.ReadAll(rec.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if len(bytes.TrimSpace(raw)) == 0 {
				t.Fatalf("empty body for %s", c.schema)
			}
			var val any
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if err := dec.Decode(&val); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if err := validator.validateSchemaRef("#/components/schemas/"+c.schema, val, c.label); err != nil {
				t.Fatalf("%s does not match schema %s: %v\nbody: %s", c.path, c.schema, err, string(raw))
			}
		})
	}

	// Error bodies are always {"error": "<message>"} — no extra keys.
	rec := doReq(t, srv, "GET", "/api/admin/groups/99999", nil, cookie)
	var errBody map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if len(errBody) != 1 {
		t.Fatalf("error body has %d keys, want 1: %v", len(errBody), errBody)
	}
	if _, ok := errBody["error"].(string); !ok {
		t.Fatalf("error body missing string field 'error': %v", errBody)
	}
}

// TestAdminAPIRateLimitContract verifies the documented 429 shape and that the
// Retry-After header the Android client depends on is present.
func TestAdminAPIRateLimitContract(t *testing.T) {
	doc := loadAdminOpenAPI(t)
	validator := &inlineValidator{doc: doc}
	srv, _ := newTestServer(t, "secret123")

	var rec *httptest.ResponseRecorder
	for i := 0; i < 20; i++ {
		rec = doReq(t, srv, "POST", "/api/auth/login", map[string]string{"password": "wrong"})
		if rec.Code == http.StatusTooManyRequests {
			break
		}
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("login flood = %d; want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 response has no Retry-After header")
	}
	var val any
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.UseNumber()
	if err := dec.Decode(&val); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if err := validator.validateSchemaRef("#/components/schemas/Error", val, "429"); err != nil {
		t.Fatalf("429 body does not match Error schema: %v", err)
	}
}

// inlineValidator validates a value against a component schema of a single
// self-contained OpenAPI document.
type inlineValidator struct {
	doc map[string]any
}

func (v *inlineValidator) resolveRef(ref string) (map[string]any, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("non-local ref %q", ref)
	}
	var cur any = v.doc
	for _, seg := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("ref %q traverses non-object", ref)
		}
		next, exists := m[seg]
		if !exists {
			return nil, fmt.Errorf("ref %q unresolved at %q", ref, seg)
		}
		cur = next
	}
	out, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("ref %q does not point to an object", ref)
	}
	return out, nil
}

func (v *inlineValidator) validateSchemaRef(ref string, val any, path string) error {
	schema, err := v.resolveRef(ref)
	if err != nil {
		return err
	}
	return v.validate(schema, val, path)
}

func (v *inlineValidator) validate(schema map[string]any, val any, path string) error {
	if ref, ok := schema["$ref"].(string); ok {
		next, err := v.resolveRef(ref)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return v.validate(next, val, path)
	}

	if branches, ok := schema["oneOf"].([]any); ok {
		matched := 0
		var errs []string
		for _, raw := range branches {
			sub, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if err := v.validate(sub, val, path); err == nil {
				matched++
			} else {
				errs = append(errs, err.Error())
			}
		}
		if matched != 1 {
			return fmt.Errorf("%s: oneOf matched %d branches (want 1): %s", path, matched, strings.Join(errs, "; "))
		}
		return nil
	}
	if branches, ok := schema["anyOf"].([]any); ok {
		var errs []string
		for _, raw := range branches {
			sub, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if err := v.validate(sub, val, path); err == nil {
				return nil
			} else {
				errs = append(errs, err.Error())
			}
		}
		return fmt.Errorf("%s: anyOf matched no branch: %s", path, strings.Join(errs, "; "))
	}

	if expected, ok := schema["const"]; ok && !jsonEqual(val, expected) {
		return fmt.Errorf("%s: got %v, want const %v", path, val, expected)
	}
	if enumRaw, ok := schema["enum"].([]any); ok {
		found := false
		for _, allowed := range enumRaw {
			if jsonEqual(val, allowed) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s: value %v not in enum %v", path, val, enumRaw)
		}
	}
	if typeSpec, ok := schema["type"]; ok {
		if err := checkJSONType(typeSpec, val, path); err != nil {
			return err
		}
	}

	switch typed := val.(type) {
	case string:
		if minLen, ok := asInt(schema["minLength"]); ok && len([]rune(typed)) < minLen {
			return fmt.Errorf("%s: string shorter than minLength %d", path, minLen)
		}
		if maxLen, ok := asInt(schema["maxLength"]); ok && len([]rune(typed)) > maxLen {
			return fmt.Errorf("%s: string longer than maxLength %d", path, maxLen)
		}
	case json.Number:
		n, err := typed.Int64()
		if err != nil {
			return nil
		}
		if minVal, ok := asInt64(schema["minimum"]); ok && n < minVal {
			return fmt.Errorf("%s: %d < minimum %d", path, n, minVal)
		}
		if maxVal, ok := asInt64(schema["maximum"]); ok && n > maxVal {
			return fmt.Errorf("%s: %d > maximum %d", path, n, maxVal)
		}
	case []any:
		if maxItems, ok := asInt(schema["maxItems"]); ok && len(typed) > maxItems {
			return fmt.Errorf("%s: array len %d > maxItems %d", path, len(typed), maxItems)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, elem := range typed {
				if err := v.validate(itemSchema, elem, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		if reqRaw, ok := schema["required"].([]any); ok {
			for _, raw := range reqRaw {
				key, _ := raw.(string)
				if _, present := typed[key]; !present {
					return fmt.Errorf("%s: missing required field %q", path, key)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		addl, hasAddl := schema["additionalProperties"].(bool)
		for k, propVal := range typed {
			propSchema, known := props[k]
			if !known {
				if hasAddl && !addl {
					return fmt.Errorf("%s: undocumented additional property %q", path, k)
				}
				continue
			}
			sub, ok := propSchema.(map[string]any)
			if !ok {
				continue
			}
			if err := v.validate(sub, propVal, path+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}
