package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/amiraq1/botlink/internal/store"
)

// Admin endpoints for the built-in group templates (sprint 4). They are thin
// over the store registry and create path, so the templates stay one
// deterministic layer on top of the existing policy and persona tables.

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	locale := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("locale")))
	category := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("category")))
	if locale != "" && locale != store.TemplateLocaleAR && locale != store.TemplateLocaleEN {
		writeError(w, http.StatusBadRequest, "locale must be 'ar' or 'en'")
		return
	}
	if err := store.ValidateBuiltinTemplates(); err != nil {
		writeError(w, http.StatusInternalServerError, "template registry is invalid")
		return
	}
	writeJSON(w, http.StatusOK, store.FilterBuiltinTemplates(locale, category))
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimSpace(r.PathValue("slug"))
	tpl, ok := store.GetBuiltinTemplate(slug)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": "template not found",
			"slug":  slug,
		})
		return
	}
	writeJSON(w, http.StatusOK, tpl)
}

type templateMemberRequest struct {
	Name        string `json:"name"`
	RoleTitle   string `json:"roleTitle"`
	RolePrompt  string `json:"rolePrompt"`
	AccentColor string `json:"accentColor"`
	IsMock      bool   `json:"isMock"`
	PersonaSlug string `json:"personaSlug"`
	MemberType  string `json:"memberType"`
}

type createGroupFromTemplateRequest struct {
	// The documented key is template_slug; templateSlug is accepted as an
	// alias so the admin UI can stay camelCase like the rest of the API.
	TemplateSlug      string                        `json:"template_slug"`
	TemplateSlugCamel string                        `json:"templateSlug"`
	Name              string                        `json:"name"`
	Description       string                        `json:"description"`
	Topic             string                        `json:"topic"`
	Members           []templateMemberRequest       `json:"members"`
	PolicyOverride    *store.TemplatePolicyOverride `json:"policyOverride"`
	MockDelaySec      *int64                        `json:"mockDelaySec,omitempty"`
	BudgetMicros      *int64                        `json:"budgetMicros,omitempty"`
}

func (s *Server) handleCreateGroupFromTemplate(w http.ResponseWriter, r *http.Request) {
	var body createGroupFromTemplateRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	slug := strings.TrimSpace(body.TemplateSlug)
	if slug == "" {
		slug = strings.TrimSpace(body.TemplateSlugCamel)
	}
	if slug == "" {
		writeError(w, http.StatusBadRequest, "template_slug is required")
		return
	}
	in := store.CreateGroupFromTemplateInput{
		TemplateSlug: slug,
		Name:         body.Name,
		Description:  body.Description,
		Topic:        body.Topic,
		Override:     body.PolicyOverride,
		MockDelaySec: body.MockDelaySec,
		BudgetMicros: body.BudgetMicros,
	}
	for _, m := range body.Members {
		in.Members = append(in.Members, store.TemplateMemberAssignment{
			Name:        m.Name,
			RoleTitle:   m.RoleTitle,
			RolePrompt:  m.RolePrompt,
			AccentColor: m.AccentColor,
			IsMock:      m.IsMock,
			PersonaSlug: m.PersonaSlug,
			MemberType:  m.MemberType,
		})
	}
	created, err := s.store.CreateGroupFromTemplate(r.Context(), in, s.nowMs())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{
				"error": "template not found",
				"slug":  slug,
			})
			return
		}
		s.handleStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
