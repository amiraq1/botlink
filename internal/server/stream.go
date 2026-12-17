package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

// handleGroupEvents streams coalesced change notifications for one admin
// group. Authentication is enforced by requireAdmin and re-checked on every
// heartbeat, so a revoked session stops receiving events.
func (s *Server) handleGroupEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := s.groupID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid group id")
		return
	}
	s.streamEvents(w, r, id, "", true)
}

// handleRoomEvents streams change notifications for a public agent room. The
// stream carries the group id plus a minimal turn-state snapshot: no tokens,
// no message content.
func (s *Server) handleRoomEvents(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	ip := s.clientIP(r)
	now := time.Now()

	// 1. IP rate limit checked first before any database query
	if !s.checkIPLimit(w, ip, now) {
		return
	}

	// 2. Read-only token lookup by hash
	groupID, botID, ok, err := s.store.RoomMemberForToken(r.Context(), token)
	if err != nil {
		s.handleStoreErr(w, err)
		return
	}
	if !ok {
		if ok, retry := s.badTokenLimiter.Check(ip, now); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, "too many bad token attempts, try again later")
			return
		}
		s.badTokenLimiter.Hit(ip, now)
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	// 3. Check token-specific rate limit
	if !s.roomTokenRateOK(w, r, token, false) {
		return
	}
	s.streamEvents(w, r, groupID, botID, false)
}

// sseEventData is the JSON payload of ready/change frames. State is the
// perf-item-8 turn snapshot; it is omitted only when the snapshot read
// fails, in which case clients fall back to the old group-only behavior
// (refetch on every pulse).
type sseEventData struct {
	Group int64                 `json:"group"`
	State *store.GroupTurnState `json:"state,omitempty"`
}

// eventFrame builds one ready/change frame with a fresh turn snapshot. The
// snapshot is read at write time, so coalesced bursts report the latest
// state, and it is one read-pool group-row read per delivered frame.
func (s *Server) eventFrame(ctx context.Context, event string, groupID int64, botID string) string {
	data := sseEventData{Group: groupID}
	if state, err := s.store.TurnState(ctx, groupID, botID); err == nil {
		data.State = state
	}
	payload, err := json.Marshal(data)
	if err != nil {
		payload = []byte(fmt.Sprintf(`{"group":%d}`, groupID))
	}
	return fmt.Sprintf("event: %s\ndata: %s\n\n", event, payload)
}

func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request, groupID int64, botID string, revalidateAdmin bool) {
	sub, ok := s.broker.Subscribe(groupID)
	if !ok {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "event stream unavailable")
		return
	}
	defer s.broker.Unsubscribe(groupID, sub)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	writeFrame := func(frame string) bool {
		// Refresh the per-write deadline: this is what lets a stream outlive
		// the server's WriteTimeout.
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteDeadline))
		if _, err := w.Write([]byte(frame)); err != nil {
			return false
		}
		if err := rc.Flush(); err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}

	readyFrame := fmt.Sprintf("retry: %d\n\n", streamRetryMs) +
		s.eventFrame(r.Context(), "ready", groupID, botID)
	if !writeFrame(readyFrame) {
		return
	}

	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	life := time.NewTimer(streamLifetime)
	defer life.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.streamCtx.Done():
			return
		case <-sub.Closing():
			return
		case <-life.C:
			return
		case <-heartbeat.C:
			if revalidateAdmin && !s.isAuthenticated(r) {
				_ = writeFrame("event: unauthorized\ndata: {}\n\n")
				return
			}
			if !writeFrame(": ping\n\n") {
				return
			}
		case <-sub.Events():
			if !writeFrame(s.eventFrame(r.Context(), "change", groupID, botID)) {
				return
			}
		}
	}
}
