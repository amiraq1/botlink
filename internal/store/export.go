package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

// RoomExportEvent is one sanitized chronological NDJSON record emitted by
// GET /api/admin/groups/{id}/events.jsonl. It never includes tokens or secrets.
type RoomExportEvent struct {
	EventType string `json:"eventType"`
	GroupID   int64  `json:"groupId"`
	Timestamp int64  `json:"timestamp"`
	TurnSeq   *int64 `json:"turnSeq,omitempty"`
	BotID     string `json:"botId,omitempty"`
	BotName   string `json:"botName,omitempty"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status,omitempty"`
	Content   string `json:"content,omitempty"`
	Intent    string `json:"intent,omitempty"`
	ReplyToID int64  `json:"replyToId,omitempty"`
	// RunID, EndReason and EndNote describe the run ledger. They are additive
	// and omitted when empty, so old consumers keep working.
	RunID     int64  `json:"runId,omitempty"`
	EndReason string `json:"endReason,omitempty"`
	EndNote   string `json:"endNote,omitempty"`
	// TemplateSlug records which built-in template created the group.
	TemplateSlug string        `json:"templateSlug,omitempty"`
	VerdictJSON  string        `json:"verdictJson,omitempty"`
	SummarySeq   *int64        `json:"summarySeq,omitempty"`
	ToolName     string        `json:"toolName,omitempty"`
	CallID       string        `json:"callId,omitempty"`
	Arguments    string        `json:"arguments,omitempty"`
	Result       string        `json:"result,omitempty"`
	Error        string        `json:"error,omitempty"`
	Usage        *UsageSummary `json:"usage,omitempty"`
}

var (
	urlTokenSegRe    = regexp.MustCompile(`(?i)(/(?:a|api/room)/)([A-Za-z0-9._~-]{6,})`)
	authHeaderRe     = regexp.MustCompile(`(?i)((?:authorization|x-api-key|x-metrics-token|x-botlink-signature|cookie|set-cookie)[ \t]*[:=][ \t]*)(?:(?:bearer|basic)[ \t]+)?([^\s"',;\r\n]+)`)
	kvSecretRe       = regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|refresh[_-]?token|secret|password|passwd|private[_-]?key|agent[_-]?token|webhook[_-]?secret|session[_-]?secret|encryption[_-]?key)[ \t]*[:=][ \t]*["']?)([^\s"',;}\r\n]+)`)
	prefixedSecretRe = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{8,}|ghp_[A-Za-z0-9]{16,}|gho_[A-Za-z0-9]{16,}|glpat-[A-Za-z0-9_-]{12,}|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{20,}|botlink_[A-Za-z0-9_-]{12,})\b`)
)

// RedactSecrets scrubs known secret literals, agent room URL tokens, auth
// headers, and API key patterns before exporting audit logs.
func RedactSecrets(raw string, extraSecrets []string) string {
	out := raw
	for _, s := range extraSecrets {
		s = strings.TrimSpace(s)
		if len(s) >= 6 {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	out = urlTokenSegRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = authHeaderRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = kvSecretRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = prefixedSecretRe.ReplaceAllString(out, "[REDACTED]")
	return out
}

func (s *Store) collectGroupSecrets(ctx context.Context, groupID int64, extraSecrets []string) ([]string, error) {
	secrets := make([]string, 0, len(extraSecrets)+8)
	secrets = append(secrets, extraSecrets...)

	ms, err := loadMembers(ctx, s.readExec(), groupID, s.key())
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.AgentToken != "" {
			secrets = append(secrets, m.AgentToken)
		}
	}

	rows, err := s.readExec().QueryContext(ctx, `
		SELECT DISTINCT lc.id, lc.api_key_enc
		FROM managed_agents ma
		JOIN llm_connections lc ON lc.id = ma.connection_id
		WHERE ma.group_id = ?`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	key := s.key()
	for rows.Next() {
		var cid int64
		var enc string
		if err := rows.Scan(&cid, &enc); err != nil {
			return nil, err
		}
		if enc != "" && len(key) >= 32 {
			if dec, decErr := DecryptToken(key, enc, ConnectionAAD(cid)); decErr == nil && dec != "" {
				secrets = append(secrets, dec)
			}
		}
	}
	return secrets, rows.Err()
}

type sortableExportEvent struct {
	ts    int64
	order int
	seqID int64
	ev    RoomExportEvent
}

func classifySystemEventType(content string) string {
	if strings.Contains(content, "تهدئة") ||
		strings.Contains(content, "تخطي") ||
		strings.Contains(content, "تجاوز") ||
		strings.Contains(content, "إخفاق") {
		return "turn_skip_or_cooldown"
	}
	if strings.Contains(content, "إيقاف") ||
		strings.Contains(content, "استئناف") ||
		strings.Contains(content, "إيقافاً مؤقتاً") ||
		strings.Contains(content, "مكتمل") ||
		strings.Contains(content, "تغيير") {
		return "group_status"
	}
	return "system_event"
}

// BuildRoomEventsJSONL returns a chronologically ordered NDJSON transcript of
// messages, skips/cooldowns, round summaries, tool calls, usage records, and
// group status transitions with all tokens and secrets explicitly redacted.
func (s *Store) BuildRoomEventsJSONL(ctx context.Context, groupID int64, extraSecrets ...string) ([]byte, error) {
	g, err := loadGroup(ctx, s.readExec(), groupID)
	if err != nil {
		return nil, err
	}
	secrets, err := s.collectGroupSecrets(ctx, groupID, extraSecrets)
	if err != nil {
		return nil, err
	}

	var events []sortableExportEvent
	events = append(events, sortableExportEvent{
		ts:    g.CreatedAt,
		order: 0,
		seqID: 0,
		ev: RoomExportEvent{
			EventType:    "group_status",
			GroupID:      groupID,
			Timestamp:    g.CreatedAt,
			Status:       "created",
			Content:      RedactSecrets("المجموعة: "+g.Name+" · النمط: "+g.TurnMode, secrets),
			TemplateSlug: RedactSecrets(g.TemplateSlug, secrets),
		},
	})

	// 1. Messages (including skips/cooldown system messages and status events).
	msgRows, err := s.readExec().QueryContext(ctx, `
		SELECT id, turn_seq, sender_bot_id, sender_name, role, content,
		       COALESCE(intent, ''), COALESCE(reply_to_id, 0), created_at
		FROM messages WHERE group_id = ? ORDER BY created_at ASC, id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	for msgRows.Next() {
		var id, createdAt int64
		var turnSeq sql.NullInt64
		var senderBotID, senderName, role, content string
		var intent string
		var replyToID int64
		if err := msgRows.Scan(&id, &turnSeq, &senderBotID, &senderName, &role, &content, &intent, &replyToID, &createdAt); err != nil {
			msgRows.Close()
			return nil, err
		}
		var tsPtr *int64
		if turnSeq.Valid {
			v := turnSeq.Int64
			tsPtr = &v
		}
		evType := "bot_message"
		switch {
		case senderBotID == "system":
			evType = classifySystemEventType(content)
		case role == "leader":
			evType = "leader_message"
		}
		events = append(events, sortableExportEvent{
			ts:    createdAt,
			order: 1,
			seqID: id,
			ev: RoomExportEvent{
				EventType: evType,
				GroupID:   groupID,
				Timestamp: createdAt,
				TurnSeq:   tsPtr,
				BotID:     senderBotID,
				BotName:   senderName,
				Role:      role,
				Content:   RedactSecrets(content, secrets),
				Intent:    intent,
				ReplyToID: replyToID,
			},
		})
	}
	if err := msgRows.Close(); err != nil {
		return nil, err
	}
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	// 2. Approved round summaries.
	sumRows, err := s.readExec().QueryContext(ctx, `
		SELECT id, summary_seq, turn_seq, content, created_at
		FROM group_summaries WHERE group_id = ? ORDER BY created_at ASC, summary_seq ASC`, groupID)
	if err != nil {
		return nil, err
	}
	for sumRows.Next() {
		var id, sumSeq, turnSeq, createdAt int64
		var content string
		if err := sumRows.Scan(&id, &sumSeq, &turnSeq, &content, &createdAt); err != nil {
			sumRows.Close()
			return nil, err
		}
		ss := sumSeq
		ts := turnSeq
		events = append(events, sortableExportEvent{
			ts:    createdAt,
			order: 2,
			seqID: id,
			ev: RoomExportEvent{
				EventType:  "round_summary",
				GroupID:    groupID,
				Timestamp:  createdAt,
				TurnSeq:    &ts,
				SummarySeq: &ss,
				Content:    RedactSecrets(content, secrets),
			},
		})
	}
	if err := sumRows.Close(); err != nil {
		return nil, err
	}
	if err := sumRows.Err(); err != nil {
		return nil, err
	}

	// 3. Tool calls (audit metadata + sanitized payload/result/error).
	toolRows, err := s.readExec().QueryContext(ctx, `
		SELECT tc.id, tc.bot_id, tc.turn_seq, tc.call_id, COALESCE(t.name, ''), tc.status,
		       tc.arguments, tc.result, tc.error_msg, tc.created_at
		FROM tool_calls tc
		LEFT JOIN tools t ON t.id = tc.tool_id
		WHERE tc.group_id = ?
		ORDER BY tc.created_at ASC, tc.id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	for toolRows.Next() {
		var id, turnSeq, createdAt int64
		var botID, callID, toolName, status, argsJSON, resultJSON, errMsg string
		if err := toolRows.Scan(&id, &botID, &turnSeq, &callID, &toolName, &status,
			&argsJSON, &resultJSON, &errMsg, &createdAt); err != nil {
			toolRows.Close()
			return nil, err
		}
		ts := turnSeq
		events = append(events, sortableExportEvent{
			ts:    createdAt,
			order: 3,
			seqID: id,
			ev: RoomExportEvent{
				EventType: "tool_call",
				GroupID:   groupID,
				Timestamp: createdAt,
				TurnSeq:   &ts,
				BotID:     botID,
				ToolName:  toolName,
				CallID:    callID,
				Status:    status,
				Arguments: RedactSecrets(argsJSON, secrets),
				Result:    RedactSecrets(resultJSON, secrets),
				Error:     RedactSecrets(errMsg, secrets),
			},
		})
	}
	if err := toolRows.Close(); err != nil {
		return nil, err
	}
	if err := toolRows.Err(); err != nil {
		return nil, err
	}

	// 4. Recorded token/cost usage records.
	usageRows, err := s.readExec().QueryContext(ctx, `
		SELECT id, bot_id, turn_seq, prompt_tokens, completion_tokens, total_tokens,
		       cost_micros, est_cost_micros, currency, created_at
		FROM room_usage_records WHERE group_id = ? ORDER BY created_at ASC, id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	for usageRows.Next() {
		var id, turnSeq, createdAt int64
		var botID, currency string
		var prompt, comp, total, costM, estM sql.NullInt64
		if err := usageRows.Scan(&id, &botID, &turnSeq, &prompt, &comp, &total,
			&costM, &estM, &currency, &createdAt); err != nil {
			usageRows.Close()
			return nil, err
		}
		ts := turnSeq
		u := UsageSummary{
			ReportedTurns:    1,
			HasTokenUsage:    prompt.Valid || comp.Valid || total.Valid,
			PromptTokens:     prompt.Int64,
			CompletionTokens: comp.Int64,
			TotalTokens:      total.Int64,
			HasCostUsage:     costM.Valid || estM.Valid,
			Currency:         RedactSecrets(currency, secrets),
		}
		if !total.Valid && u.HasTokenUsage {
			u.TotalTokens = prompt.Int64 + comp.Int64
		}
		if costM.Valid {
			u.CostMicros = costM.Int64
		} else if estM.Valid {
			u.CostMicros = estM.Int64
		}
		if estM.Valid {
			u.EstCostMicros = estM.Int64
		}
		events = append(events, sortableExportEvent{
			ts:    createdAt,
			order: 4,
			seqID: id,
			ev: RoomExportEvent{
				EventType: "usage_recorded",
				GroupID:   groupID,
				Timestamp: createdAt,
				TurnSeq:   &ts,
				BotID:     botID,
				Usage:     &u,
			},
		})
	}
	if err := usageRows.Close(); err != nil {
		return nil, err
	}
	if err := usageRows.Err(); err != nil {
		return nil, err
	}

	// 5. Run ledger: one event per run with its explicit end reason.
	runRows, err := s.readExec().QueryContext(ctx, `
		SELECT id, status, COALESCE(end_reason, ''), COALESCE(end_note, ''),
		       tokens_total, cost_micros, budget_micros, COALESCE(verdict_json, ''), started_at, ended_at
		FROM runs WHERE group_id = ? ORDER BY started_at ASC, id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	for runRows.Next() {
		var id, tokensTotal, costMicros, budgetMicros, startedAt, endedAt int64
		var status, endReason, endNote, verdictJSON string
		if err := runRows.Scan(&id, &status, &endReason, &endNote,
			&tokensTotal, &costMicros, &budgetMicros, &verdictJSON, &startedAt, &endedAt); err != nil {
			runRows.Close()
			return nil, err
		}
		tsAt := endedAt
		if tsAt == 0 {
			tsAt = startedAt
		}
		u := UsageSummary{ReportedTurns: 1, TotalTokens: tokensTotal, HasTokenUsage: tokensTotal > 0,
			CostMicros: costMicros, HasCostUsage: costMicros > 0}
		events = append(events, sortableExportEvent{
			ts:    tsAt,
			order: 5,
			seqID: id,
			ev: RoomExportEvent{
				EventType:   "run_ended",
				GroupID:     groupID,
				Timestamp:   tsAt,
				RunID:       id,
				Status:      status,
				EndReason:   endReason,
				EndNote:     RedactSecrets(endNote, secrets),
				VerdictJSON: RedactSecrets(verdictJSON, secrets),
				Usage:       &u,
			},
		})
	}
	if err := runRows.Close(); err != nil {
		return nil, err
	}
	if err := runRows.Err(); err != nil {
		return nil, err
	}

	if g.Status != "running" {
		ts := clampCompletedTurn(g.TurnSeq, g.MaxTurns)
		events = append(events, sortableExportEvent{
			ts:    g.UpdatedAt,
			order: 5,
			seqID: g.UpdatedAt,
			ev: RoomExportEvent{
				EventType:    "group_status",
				GroupID:      groupID,
				Timestamp:    g.UpdatedAt,
				TurnSeq:      &ts,
				Status:       g.Status,
				EndReason:    g.endReason,
				TemplateSlug: RedactSecrets(g.TemplateSlug, secrets),
			},
		})
	}

	sort.SliceStable(events, func(i, j int) bool {
		if events[i].ts != events[j].ts {
			return events[i].ts < events[j].ts
		}
		if events[i].order != events[j].order {
			return events[i].order < events[j].order
		}
		return events[i].seqID < events[j].seqID
	})

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, item := range events {
		if err := enc.Encode(item.ev); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
