package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// This file implements the additive message envelope (intent, reply-to and
// server-derived @mention addressing), the mention-directed turn guards and the
// short shared group notes. Everything here is backwards compatible: a bot that
// sends no envelope keeps exactly today's behaviour.

// Envelope intents. They are advisory metadata and never change turn control on
// their own.
const (
	IntentAnswer    = "answer"
	IntentProposal  = "proposal"
	IntentQuestion  = "question"
	IntentObjection = "objection"
	IntentDecision  = "decision"
	IntentHandoff   = "handoff"
	IntentSummary   = "summary"
)

var validIntents = map[string]struct{}{
	IntentAnswer:    {},
	IntentProposal:  {},
	IntentQuestion:  {},
	IntentObjection: {},
	IntentDecision:  {},
	IntentHandoff:   {},
	IntentSummary:   {},
}

// NormalizeIntent lowercases and validates a client-supplied intent. Unknown
// values return "" so a bad or newer client degrades to "no envelope".
func NormalizeIntent(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := validIntents[v]; ok {
		return v
	}
	return ""
}

// stripEnvelopeDirective removes a trailing "HANDOFF: @name" or
// "QUESTION: @name" line from a bot reply. It returns the derived intent, the
// raw target (without "@") and the cleaned content.
func stripEnvelopeDirective(content string) (intent, target, cleaned string) {
	lines := strings.Split(content, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		upper := strings.ToUpper(line)
		var rest string
		switch {
		case strings.HasPrefix(upper, "HANDOFF:"):
			intent, rest = IntentHandoff, line[len("HANDOFF:"):]
		case strings.HasPrefix(upper, "QUESTION:"):
			intent, rest = IntentQuestion, line[len("QUESTION:"):]
		default:
			return "", "", content
		}
		target = strings.TrimSpace(rest)
		target = strings.TrimSpace(strings.TrimPrefix(target, "@"))
		kept := make([]string, 0, len(lines))
		kept = append(kept, lines[:i]...)
		kept = append(kept, lines[i+1:]...)
		return intent, target, strings.TrimRight(strings.Join(kept, "\n"), " \t\n")
	}
	return "", "", content
}

// resolveMemberTarget maps "@bot_2" (bot id) or "@Name" (member name) to a
// member, ignoring the sender itself.
func resolveMemberTarget(target string, ms []Member, senderID string) *Member {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	for i := range ms {
		if ms[i].BotID == target && ms[i].BotID != senderID {
			return &ms[i]
		}
	}
	lower := strings.ToLower(target)
	for i := range ms {
		if ms[i].BotID != senderID && strings.ToLower(ms[i].Name) == lower {
			return &ms[i]
		}
	}
	return nil
}

// deriveAddressedTo lists the member bot ids mentioned in content, excluding
// the sender. The client can never supply this list.
func deriveAddressedTo(content string, ms []Member, senderID string) []string {
	if content == "" || len(ms) == 0 {
		return nil
	}
	matcher := newMentionMatcher(content)
	var out []string
	for _, m := range ms {
		if m.BotID == senderID {
			continue
		}
		if matcher.matches(m.Name) {
			out = append(out, m.BotID)
		}
	}
	return out
}

// pickDirectedTarget returns the single member a reply should hand the turn to:
// mentioned, not the sender, enabled and currently available.
func pickDirectedTarget(addressed []string, ms []Member, senderID string, nowMs int64) string {
	for _, id := range addressed {
		for i := range ms {
			m := ms[i]
			if m.BotID != id || id == senderID {
				continue
			}
			if m.IsManaged && !m.ManagedEnabled {
				continue
			}
			if inCooldown(m, nowMs) || !isOnline(m, nowMs) {
				continue
			}
			return id
		}
	}
	return ""
}

// rotationAfter lists the other members in circular order after targetID, used
// as the auto-mode turn queue when a mention directs the turn.
func rotationAfter(ms []Member, targetID string) []string {
	n := len(ms)
	if n == 0 {
		return nil
	}
	start := -1
	for i := range ms {
		if ms[i].BotID == targetID {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	out := make([]string, 0, n-1)
	for k := 1; k < n; k++ {
		id := ms[(start+k)%n].BotID
		if id != targetID {
			out = append(out, id)
		}
	}
	return out
}

// buildPeerContext condenses the dialogue for one viewer: at most limit newest
// messages, with messages addressed to the viewer presented first and flagged,
// plus a one-line summary per member.
func buildPeerContext(msgs []Message, ms []Member, g *Group, viewerID string, nowMs int64) *PeerContext {
	limit := int(peerContextLimit)
	if limit <= 0 {
		limit = 1
	}
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	directed := make([]Message, 0, len(msgs))
	rest := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		toYou := false
		if m.SenderBotID != viewerID {
			for _, id := range m.AddressedTo {
				if id == viewerID {
					toYou = true
					break
				}
			}
		}
		m.ToYou = toYou
		if toYou {
			directed = append(directed, m)
			continue
		}
		rest = append(rest, m)
	}
	ordered := append(directed, rest...)
	if ordered == nil {
		ordered = []Message{}
	}
	peers := make([]PeerSummary, 0, len(ms))
	for _, m := range ms {
		p := PeerSummary{
			BotID:  m.BotID,
			Name:   m.Name,
			Online: isOnline(m, nowMs),
			IsTurn: botHoldsTurn(g, m.BotID),
		}
		for i := len(ordered) - 1; i >= 0; i-- {
			if ordered[i].SenderBotID == m.BotID && ordered[i].Role == "bot" {
				p.LastIntent = ordered[i].Intent
				p.LastActivityAt = ordered[i].CreatedAt
				break
			}
		}
		peers = append(peers, p)
	}
	return &PeerContext{Messages: ordered, Peers: peers}
}

// AddGroupNote stores one short note for every member of the group. Limits:
// MaxNoteRunes per note and MaxNotesPerTurn per bot per turn.
func (s *Store) AddGroupNote(ctx context.Context, token, raw string, nowMs int64) (*SharedNote, error) {
	content := capText(trimText(Sanitize(raw)), int(MaxNoteRunes))
	if content == "" {
		return nil, wrapErr(ErrValidation, "note cannot be empty")
	}
	var note *SharedNote
	err := s.immediateTx(ctx, func(ctx context.Context, conn sqlExecutor) error {
		m, err := loadMemberByToken(ctx, conn, token, s.key())
		if err != nil || m == nil {
			return err
		}
		g, err := loadGroup(ctx, conn, m.GroupID)
		if err != nil {
			return err
		}
		var count int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM group_notes WHERE group_id = ? AND bot_id = ? AND turn_seq = ?`,
			m.GroupID, m.BotID, g.TurnSeq).Scan(&count); err != nil {
			return err
		}
		if int64(count) >= MaxNotesPerTurn {
			return wrapErr(ErrValidation, "note limit reached for this turn")
		}
		var id int64
		if err := conn.QueryRowContext(ctx,
			`INSERT INTO group_notes (group_id, bot_id, bot_name, turn_seq, content, created_at)
			 VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			m.GroupID, m.BotID, m.Name, g.TurnSeq, content, nowMs).Scan(&id); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx,
			"UPDATE groups SET updated_at = ? WHERE id = ?", nowMs, m.GroupID); err != nil {
			return err
		}
		note = &SharedNote{ID: id, BotID: m.BotID, BotName: m.Name, Content: content, CreatedAt: nowMs}
		noteChange(ctx, m.GroupID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return note, nil
}

// loadSharedNotes returns the newest notes for a group (newest first) until the
// shared Notes budget (MaxSharedNotesRunes) is exhausted.
func loadSharedNotes(ctx context.Context, q querier, groupID, limit int64) ([]SharedNote, error) {
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	rows, err := q.QueryContext(ctx,
		`SELECT id, bot_id, bot_name, content, created_at FROM group_notes
		 WHERE group_id = ? ORDER BY id DESC LIMIT ?`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SharedNote{}
	total := int64(0)
	for rows.Next() {
		var n SharedNote
		if err := rows.Scan(&n.ID, &n.BotID, &n.BotName, &n.Content, &n.CreatedAt); err != nil {
			return nil, err
		}
		size := int64(len([]rune(n.Content)))
		if total+size > MaxSharedNotesRun {
			break
		}
		total += size
		out = append(out, n)
	}
	return out, rows.Err()
}

// lookupReplyTarget verifies that a replyToId belongs to the same group and is
// a stored message. Unknown ids are ignored silently (0).
func lookupReplyTarget(ctx context.Context, q querier, groupID, replyToID int64) int64 {
	if replyToID <= 0 {
		return 0
	}
	var id int64
	err := q.QueryRowContext(ctx,
		"SELECT id FROM messages WHERE group_id = ? AND id = ?", groupID, replyToID).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0
		}
		return 0
	}
	return id
}

// marshalAddressed serialises a server-derived addressedTo list for storage.
func marshalAddressed(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "[]"
	}
	return string(raw)
}
