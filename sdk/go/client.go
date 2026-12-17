package botlink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRequestTimeout = 15 * time.Second
	maxErrorBodyBytes     = 16 * 1024
	maxResponseBodyBytes  = 2 * 1024 * 1024
)

// ClientOption configures a Client.
type ClientOption func(*Client)

// WithHTTPClient overrides the HTTP client used for unary requests (GET/POST).
// For SSE streams, Client clones the transport with no request timeout so long-lived
// streams are bounded only by the caller's context.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithUserAgent sets a custom User-Agent header on SDK requests.
func WithUserAgent(ua string) ClientOption {
	return func(c *Client) {
		if ua != "" {
			c.userAgent = ua
		}
	}
}

// Client speaks BOTLINK Agent Protocol v1 (/api/room/{token}*) using stdlib only.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	sseClient  *http.Client
	userAgent  string
}

// NewClient constructs a Protocol v1 client for a single agent token.
func NewClient(baseURL, token string, opts ...ClientOption) (*Client, error) {
	trimmedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedURL == "" {
		return nil, errors.New("botlink: baseURL is required")
	}
	u, err := url.Parse(trimmedURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("botlink: invalid baseURL %q", baseURL)
	}
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return nil, errors.New("botlink: token is required")
	}

	c := &Client{
		baseURL: trimmedURL,
		token:   trimmedToken,
		httpClient: &http.Client{
			Timeout: defaultRequestTimeout,
		},
		userAgent: "botlink-go-sdk/1.0",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.sseClient = &http.Client{
		Transport: c.httpClient.Transport,
		Timeout:   0, // SSE streams are bounded by context, never a short client timeout.
	}
	return c, nil
}

func (c *Client) roomURL(suffix string) string {
	return c.baseURL + "/api/room/" + url.PathEscape(c.token) + suffix
}

func (c *Client) newRequest(ctx context.Context, method, fullURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, err
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	return req, nil
}

// GetRoomState polls GET /api/room/{token} with optional weak ETag revalidation.
//
// When the server responds with 304 Not Modified, notModified is true and state is nil.
// When the server responds with HTTP 200 JSON null (unknown or rotated token),
// ErrUnknownToken is returned.
func (c *Client) GetRoomState(ctx context.Context, ifNoneMatch string) (state *RoomState, etag string, notModified bool, err error) {
	req, err := c.newRequest(ctx, http.MethodGet, c.roomURL(""), nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("Accept", "application/json")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()

	etag = resp.Header.Get("ETag")
	if etag == "" {
		etag = ifNoneMatch
	}

	if resp.StatusCode == http.StatusNotModified {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil, etag, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, etag, false, decodeAPIError(resp)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return nil, etag, false, err
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, etag, false, ErrUnknownToken
	}

	var parsed RoomState
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return nil, etag, false, fmt.Errorf("botlink: decode room state: %w", err)
	}
	return &parsed, resp.Header.Get("ETag"), false, nil
}

// SendReply submits a reply to POST /api/room/{token}/reply with expectedTurnSeq
// deduplication. Stale/duplicate turns return ReplyResponse{Accepted: false} with nil error.
func (c *Client) SendReply(ctx context.Context, payload ReplyRequest) (ReplyResponse, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ReplyResponse{}, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, c.roomURL("/reply"), bytes.NewReader(raw))
	if err != nil {
		return ReplyResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ReplyResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ReplyResponse{}, decodeAPIError(resp)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return ReplyResponse{}, err
	}
	var out ReplyResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return ReplyResponse{}, fmt.Errorf("botlink: decode reply response: %w", err)
	}
	return out, nil
}

// CallTool invokes an assigned tool via POST /api/room/{token}/tool-call.
func (c *Client) CallTool(ctx context.Context, payload ToolCallRequest) (ToolCallResponse, error) {
	if len(bytes.TrimSpace(payload.Arguments)) == 0 {
		payload.Arguments = json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ToolCallResponse{}, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, c.roomURL("/tool-call"), bytes.NewReader(raw))
	if err != nil {
		return ToolCallResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ToolCallResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ToolCallResponse{}, decodeAPIError(resp)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return ToolCallResponse{}, err
	}
	var out ToolCallResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return ToolCallResponse{}, fmt.Errorf("botlink: decode tool-call response: %w", err)
	}
	return out, nil
}

// StreamEvents connects to GET /api/room/{token}/events and delivers parsed SSE
// frames until the stream ends or ctx is cancelled. Callers should drain or cancel
// ctx to close the stream cleanly.
func (c *Client) StreamEvents(ctx context.Context) (<-chan SSEEvent, <-chan error) {
	events := make(chan SSEEvent, 8)
	errs := make(chan error, 1)

	go func() {
		defer close(events)
		defer close(errs)

		req, err := c.newRequest(ctx, http.MethodGet, c.roomURL("/events"), nil)
		if err != nil {
			errs <- err
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Cache-Control", "no-cache")

		resp, err := c.sseClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				errs <- err
			}
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errs <- decodeAPIError(resp)
			return
		}

		if err := readSSEStream(ctx, resp.Body, events); err != nil && ctx.Err() == nil {
			errs <- err
		}
	}()

	return events, errs
}

func readSSEStream(ctx context.Context, r io.Reader, events chan<- SSEEvent) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 64*1024)

	var curEvent string
	var dataLines []string
	retryMs := 0

	flush := func() bool {
		if curEvent == "" && len(dataLines) == 0 {
			return true
		}
		data := strings.Join(dataLines, "\n")
		ev := SSEEvent{
			Event:   curEvent,
			Data:    data,
			RetryMs: retryMs,
		}
		if data != "" {
			var payload struct {
				Group int64     `json:"group"`
				State *SSEState `json:"state"`
			}
			if json.Unmarshal([]byte(data), &payload) == nil {
				ev.Group = payload.Group
				ev.State = payload.State
			}
		}
		curEvent = ""
		dataLines = nil

		select {
		case events <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if !flush() {
				return ctx.Err()
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, found := strings.Cut(line, ":")
		if !found {
			field = line
			val = ""
		} else {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "event":
			curEvent = val
		case "data":
			dataLines = append(dataLines, val)
		case "retry":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				retryMs = n
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func decodeAPIError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	msg := strings.TrimSpace(string(raw))
	var env struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error != "" {
		msg = env.Error
	}

	var cause error
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		cause = ErrBadRequest
	case http.StatusForbidden:
		cause = ErrForbidden
	case http.StatusNotFound:
		cause = ErrUnknownToken
	case http.StatusConflict:
		cause = ErrConflict
	case http.StatusTooManyRequests:
		cause = ErrRateLimited
	}

	return &APIError{
		StatusCode: resp.StatusCode,
		Message:    msg,
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		Cause:      cause,
	}
}

func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
