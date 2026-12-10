package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/amiraq1/botlink/internal/store"
)

func TestTemplatesEndpointsRequireAdmin(t *testing.T) {
	srv, _ := newTestServer(t, "secret123")
	for _, target := range []struct {
		method string
		path   string
	}{
		{"GET", "/api/admin/templates"},
		{"GET", "/api/admin/templates/structured-debate"},
		{"POST", "/api/admin/groups/from-template"},
	} {
		if rec := doReq(t, srv, target.method, target.path, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s = %d; want 401", target.method, target.path, rec.Code)
		}
	}
}

func TestListAndGetTemplates(t *testing.T) {
	srv, _ := newTestServer(t, "secret123")
	cookie := login(t, srv)

	rec := doReq(t, srv, "GET", "/api/admin/templates", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("list templates = %d: %s", rec.Code, rec.Body.String())
	}
	var list []store.GroupTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list) != 6 {
		t.Fatalf("templates = %d; want 6", len(list))
	}
	arabic := 0
	for _, tpl := range list {
		if tpl.Locale == store.TemplateLocaleAR {
			arabic++
		}
		if tpl.Slug == "" || tpl.Name == "" || tpl.PolicyPreset.SpeakerStrategy == "" || len(tpl.SuggestedPersonas) == 0 {
			t.Fatalf("incomplete template in the API payload: %+v", tpl)
		}
	}
	if arabic != 2 {
		t.Fatalf("Arabic templates = %d; want 2", arabic)
	}

	// Filters.
	rec = doReq(t, srv, "GET", "/api/admin/templates?locale=ar", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("locale filter = %d", rec.Code)
	}
	var arabicOnly []store.GroupTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &arabicOnly); err != nil {
		t.Fatal(err)
	}
	if len(arabicOnly) != 2 {
		t.Fatalf("locale=ar returned %d templates; want 2", len(arabicOnly))
	}
	rec = doReq(t, srv, "GET", "/api/admin/templates?category=engineering", nil, cookie)
	var byCategory []store.GroupTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &byCategory); err != nil {
		t.Fatal(err)
	}
	if len(byCategory) != 1 || byCategory[0].Slug != "code-review-panel" {
		t.Fatalf("category=engineering returned %+v", byCategory)
	}
	if rec := doReq(t, srv, "GET", "/api/admin/templates?locale=fr", nil, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad locale = %d; want 400", rec.Code)
	}

	// Single template and its structured 404.
	rec = doReq(t, srv, "GET", "/api/admin/templates/arabic-majlis-decision", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("get template = %d", rec.Code)
	}
	var one store.GroupTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one.Locale != store.TemplateLocaleAR || one.PolicyPreset.DecisionField != "verdict_json" {
		t.Fatalf("unexpected template: %+v", one)
	}
	rec = doReq(t, srv, "GET", "/api/admin/templates/does-not-exist", nil, cookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing template = %d; want 404", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "template not found" || body["slug"] != "does-not-exist" {
		t.Fatalf("404 body = %v", body)
	}
}

func TestCreateGroupFromTemplateEndpoint(t *testing.T) {
	srv, st := newTestServer(t, "secret123")
	cookie := login(t, srv)

	// Both the snake_case key and the camelCase alias are accepted.
	for _, key := range []string{"template_slug", "templateSlug"} {
		body := map[string]any{
			key:            "arabic-majlis-decision",
			"name":         "مجلس الإطلاق",
			"topic":        "هل نطلق النسخة الأولى هذا الأسبوع؟",
			"mockDelaySec": 0,
			"members": []map[string]any{
				{"personaSlug": "majlis-support"},
				{"personaSlug": "majlis-critic"},
				{"personaSlug": "majlis-risk", "memberType": "human"},
			},
			"policyOverride": map[string]any{"maxRounds": 6},
		}
		rec := doReq(t, srv, "POST", "/api/admin/groups/from-template", body, cookie)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s create = %d: %s", key, rec.Code, rec.Body.String())
		}
		var created store.CreatedFromTemplate
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode create: %v", err)
		}
		if created.GroupID == 0 || created.PolicyID == 0 || created.TemplateSlug != "arabic-majlis-decision" {
			t.Fatalf("create result = %+v", created)
		}
		detail, err := st.GetGroupDetail(t.Context(), created.GroupID, 1)
		if err != nil {
			t.Fatalf("GetGroupDetail: %v", err)
		}
		if detail.Group.TemplateSlug != "arabic-majlis-decision" {
			t.Fatalf("stored template slug = %q", detail.Group.TemplateSlug)
		}
		if detail.Group.Name != "مجلس الإطلاق" {
			t.Fatalf("group name = %q", detail.Group.Name)
		}
		if detail.Group.PolicyID == nil || *detail.Group.PolicyID != created.PolicyID {
			t.Fatalf("group policy id = %v; want %d", detail.Group.PolicyID, created.PolicyID)
		}
		policies, err := st.ListPolicies(t.Context())
		if err != nil {
			t.Fatalf("ListPolicies: %v", err)
		}
		var found bool
		for _, p := range policies {
			if p.ID == created.PolicyID {
				found = true
				if p.MaxRounds != 6 {
					t.Fatalf("policy max rounds = %d; want the override 6", p.MaxRounds)
				}
			}
		}
		if !found {
			t.Fatal("policy row is missing")
		}
	}

	// Unknown template -> structured 404 and no rows.
	beforeGroups, err := st.ListGroups(t.Context(), 1)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	rec := doReq(t, srv, "POST", "/api/admin/groups/from-template",
		map[string]any{"template_slug": "ghost-template"}, cookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown template = %d; want 404", rec.Code)
	}
	afterGroups, err := st.ListGroups(t.Context(), 1)
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(afterGroups) != len(beforeGroups) {
		t.Fatalf("unknown template created a group: %d -> %d", len(beforeGroups), len(afterGroups))
	}

	// Missing slug -> 400; bad member count -> 400.
	if rec := doReq(t, srv, "POST", "/api/admin/groups/from-template", map[string]any{}, cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing slug = %d; want 400", rec.Code)
	}
	if rec := doReq(t, srv, "POST", "/api/admin/groups/from-template",
		map[string]any{"template_slug": "structured-debate", "members": []map[string]any{{"personaSlug": "debate-judge"}}},
		cookie); rec.Code != http.StatusBadRequest {
		t.Fatalf("one-member create = %d; want 400", rec.Code)
	}

	// The legacy endpoint keeps working unchanged and stores no template slug.
	rec = doReq(t, srv, "POST", "/api/admin/groups", map[string]any{
		"name": "Custom", "turnMode": "auto_round_robin", "maxTurns": 4,
		"members": []map[string]any{
			{"name": "A", "accentColor": "#3B82F6"},
			{"name": "B", "accentColor": "#A855F7"},
		},
	}, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("legacy create = %d: %s", rec.Code, rec.Body.String())
	}
	var legacy struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	detail, err := st.GetGroupDetail(t.Context(), legacy.ID, 1)
	if err != nil {
		t.Fatalf("legacy GetGroupDetail: %v", err)
	}
	if detail.Group.TemplateSlug != "" {
		t.Fatalf("legacy group template slug = %q; want empty", detail.Group.TemplateSlug)
	}
}
