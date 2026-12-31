package instagram

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	directCursorVersion       = 1
	directPageSize            = 20
	directWriteTimeout        = 30 * time.Second
	directInboxCursorSurface  = "inbox"
	directThreadCursorSurface = "thread"
	directRetryTokenPrefix    = "direct-retry-v1."
)

type DirectSendError struct {
	ClientContext string
	ThreadID      string
	RetryToken    string
	Err           error
}

func (e *DirectSendError) Error() string {
	if e == nil {
		return "instagram: direct send failed"
	}
	return e.Err.Error()
}

func (e *DirectSendError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type directCursor struct {
	Version  int    `json:"v"`
	Surface  string `json:"surface"`
	ThreadID string `json:"thread_id,omitempty"`
	Cursor   string `json:"cursor"`
}

type directRetryState struct {
	Version       int    `json:"v"`
	RecipientID   string `json:"recipient_id"`
	ThreadID      string `json:"thread_id"`
	ClientContext string `json:"client_context"`
	TextDigest    string `json:"text_digest"`
}

func (c *Client) GetDirectInbox() *Iterator[*DirectThread] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*DirectThread], error) {
		upstreamCursor := ""
		if cursor != "" {
			state, err := decodeDirectCursor(cursor, directInboxCursorSurface, "")
			if err != nil {
				return Page[*DirectThread]{}, fmt.Errorf("instagram: GetDirectInbox: %w", err)
			}
			upstreamCursor = state.Cursor
		}
		vars := mergeVars(map[string]any{
			"device_id_for_iris_subscription": newSearchSessionID(),
		}, pv("IGDIsProfessionalAccountGK", false), pv("IGDPinnedThreadsRenderEnabledGK", true), map[string]any{"__relay_internal__pv__IGDMaxUnreadMessagesCountrelayprovider": 5}, pv("IGDThreadListActionsEnabledGK", true))
		if upstreamCursor != "" {
			vars["after"] = upstreamCursor
		}
		var resp struct {
			Mailbox *struct {
				Folders *struct {
					Edges []struct {
						Node json.RawMessage "json:\"node\""
					} "json:\"edges\""
					PageInfo struct {
						EndCursor   string "json:\"end_cursor\""
						HasNextPage bool   "json:\"has_next_page\""
					} "json:\"page_info\""
				} "json:\"threads_by_folder\""
			} "json:\"get_slide_mailbox_for_iris_subscription\""
		}
		if err := c.graphQL(ctx, opDirectInbox, vars, &resp, false, routeFeed); err != nil {
			return Page[*DirectThread]{}, err
		}
		threads := make([]*DirectThread, 0)
		if resp.Mailbox != nil && resp.Mailbox.Folders != nil {
			for _, e := range resp.Mailbox.Folders.Edges {
				var node struct {
					Thread *struct {
						ID    string "json:\"id\""
						FBID  string "json:\"thread_fbid\""
						Title string "json:\"thread_title\""
						Group bool   "json:\"is_group\""
						Muted bool   "json:\"is_muted\""
						Last  string "json:\"last_activity_timestamp_ms\""
						Users []struct {
							IGID string "json:\"igid\""
							ID   string "json:\"id\""
							Dict *struct {
								Username string "json:\"username\""
							} "json:\"user_dict\""
						} "json:\"users\""
						WithoutViewer []struct {
							IGID string "json:\"igid\""
							Dict *struct {
								Username string "json:\"username\""
							} "json:\"user_dict\""
						} "json:\"usersWithoutViewer\""
					} "json:\"as_ig_direct_thread\""
				}
				if err := json.Unmarshal(e.Node, &node); err != nil || node.Thread == nil || node.Thread.ID == "" {
					continue
				}
				th := node.Thread
				thread := &DirectThread{
					ID: th.ID, ThreadFBID: th.FBID, Title: th.Title, IsGroup: th.Group, Muted: th.Muted,
					LastActivityAt: parseMillis(th.Last), Raw: e.Node,
				}
				addUser := func(igid, id, username string) {
					user := &User{ID: igid, Username: username}
					if user.ID == "" {
						user.ID = id
					}
					if user.ID != "" {
						thread.Users = append(thread.Users, user)
					}
				}
				for _, u := range th.Users {
					if u.Dict != nil {
						addUser(u.IGID, u.ID, u.Dict.Username)
					} else {
						addUser(u.IGID, u.ID, "")
					}
				}
				for _, u := range th.WithoutViewer {
					if u.Dict != nil {
						addUser(u.IGID, "", u.Dict.Username)
					} else {
						addUser(u.IGID, "", "")
					}
				}
				threads = append(threads, thread)
			}
		}
		next, err := encodeDirectNextCursor(directInboxCursorSurface, "", resp.Mailbox.Folders.PageInfo.EndCursor, resp.Mailbox.Folders.PageInfo.HasNextPage)
		if err != nil {
			return Page[*DirectThread]{}, err
		}
		return Page[*DirectThread]{Items: threads, NextCursor: next, HasMore: resp.Mailbox.Folders.PageInfo.HasNextPage}, nil
	})
}

func (c *Client) GetDirectThread(threadID string) *Iterator[*DirectItem] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*DirectItem], error) {
		upstreamCursor := ""
		if cursor != "" {
			state, err := decodeDirectCursor(cursor, directThreadCursorSurface, threadID)
			if err != nil {
				return Page[*DirectItem]{}, fmt.Errorf("instagram: GetDirectThread: %w", err)
			}
			upstreamCursor = state.Cursor
		}
		vars := mergeVars(map[string]any{
			"min_uq_seq_id": nullableString(upstreamCursor),
			"thread_fbid":   threadID,
		}, pv("IGDEnableOffMsysChatThemesQE", false), map[string]any{"__relay_internal__pv__IGDInitialMessagePageCountrelayprovider": 20}, pv("IGDStoryReplyGroupingEnabled", false), pv("IGDHideSeenWhenReadReceiptsOffGK", false), pv("IGDSafetyNoticesWebEnabled", true))
		var resp struct {
			Thread *struct {
				Thread *struct {
					FBID     string "json:\"thread_fbid\""
					ID       string "json:\"id\""
					Title    string "json:\"thread_title\""
					Messages *struct {
						Edges []struct {
							Node json.RawMessage "json:\"node\""
						} "json:\"edges\""
						PageInfo struct {
							StartCursor string "json:\"start_cursor\""
							EndCursor   string "json:\"end_cursor\""
							HasNextPage bool   "json:\"has_next_page\""
						} "json:\"page_info\""
					} "json:\"slide_messages\""
				} "json:\"as_ig_direct_thread\""
			} "json:\"get_slide_thread_nullable\""
		}
		if err := c.graphQL(ctx, opDirectThread, vars, &resp, false, routeFeed); err != nil {
			return Page[*DirectItem]{}, err
		}
		if resp.Thread == nil || resp.Thread.Thread == nil {
			return Page[*DirectItem]{}, fmt.Errorf("%w: thread %q", ErrNotFound, threadID)
		}
		items := make([]*DirectItem, 0)
		msgs := resp.Thread.Thread.Messages
		if msgs != nil {
			for _, e := range msgs.Edges {
				var node struct {
					ID        string "json:\"message_id\""
					Fallback  string "json:\"id\""
					Type      string "json:\"content_type\""
					Text      string "json:\"text_body\""
					Timestamp string "json:\"timestamp_ms\""
					Offline   string "json:\"offline_threading_id\""
					Sender    *struct {
						IGID string "json:\"igid\""
						ID   string "json:\"id\""
					} "json:\"sender\""
				}
				if err := json.Unmarshal(e.Node, &node); err != nil || node.ID == "" && node.Fallback == "" {
					continue
				}
				item := &DirectItem{ThreadID: threadID, ItemType: strings.ToLower(node.Type), Text: node.Text, Timestamp: parseMillis(node.Timestamp), ClientContext: node.Offline, Raw: e.Node}
				if item.ID = node.ID; item.ID == "" {
					item.ID = node.Fallback
				}
				if node.Sender != nil {
					item.UserID = node.Sender.IGID
					if item.UserID == "" {
						item.UserID = node.Sender.ID
					}
					item.IsSentByViewer = item.UserID == c.cookies.DSUserID
				}
				items = append(items, item)
			}
		}
		var next string
		var err error
		if msgs != nil && msgs.PageInfo.HasNextPage {
			next, err = encodeDirectNextCursor(directThreadCursorSurface, threadID, msgs.PageInfo.StartCursor, true)
		}
		if err != nil {
			return Page[*DirectItem]{}, err
		}
		return Page[*DirectItem]{Items: items, NextCursor: next, HasMore: msgs != nil && msgs.PageInfo.HasNextPage}, nil
	})
}

func (c *Client) SendDirectText(ctx context.Context, in DirectTextRequest) (*DirectSendResult, error) {
	recipientID := strings.TrimSpace(in.RecipientID)
	text := in.Text
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("instagram: SendDirectText: text must not be empty")
	}
	threadID := strings.TrimSpace(in.ThreadID)
	if threadID == "" {
		if err := validateDirectID("recipientID", recipientID); err != nil {
			return nil, fmt.Errorf("instagram: SendDirectText: %w", err)
		}
		found, err := c.findDirectThread(ctx, recipientID)
		if err != nil {
			return nil, &DirectSendError{Err: err}
		}
		threadID = found
	}
	clientContext := strings.TrimSpace(in.ClientContext)
	if clientContext == "" {
		clientContext = directOfflineThreadingID(newSearchSessionID())
	}
	vars := map[string]any{
		"ig_thread_igid":                threadID,
		"offline_threading_id":          clientContext,
		"recipient_igids":               nil,
		"replied_to_client_context":     nil,
		"replied_to_item_id":            nil,
		"reply_to_message_id":           nil,
		"sampled":                       nil,
		"text":                          map[string]any{"sensitive_string_value": text},
		"mentions":                      []any{},
		"mentioned_user_ids":            []any{},
		"commands":                      nil,
		"forwarded_from_thread_id":      nil,
		"is_forwarded_from_own_message": nil,
		"send_attribution":              "igd_web_chat_tab:in_thread",
	}
	data, err := c.graphQLData(ctx, mutDirectTextSend, vars, true, routeFeed)
	if err != nil {
		return nil, &DirectSendError{ClientContext: clientContext, ThreadID: threadID, Err: err}
	}
	itemID := findJSONString(data, "message_id")
	return &DirectSendResult{
		RecipientID: recipientID, ThreadID: threadID, ItemID: itemID,
		ClientContext: clientContext,
	}, nil
}

func (c *Client) findDirectThread(ctx context.Context, recipientID string) (string, error) {
	it := c.GetDirectInbox().WithMaxPages(1)
	for it.Next(ctx) {
		th := it.Item()
		for _, u := range th.Users {
			if u.ID == recipientID {
				if th.ID != "" {
					return th.ID, nil
				}
				return th.ThreadFBID, nil
			}
		}
	}
	if err := it.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%w: no direct thread with user %q in the inbox", ErrNotFound, recipientID)
}

func findJSONString(data json.RawMessage, key string) string {
	var generic any
	if json.Unmarshal(data, &generic) != nil {
		return ""
	}
	var walk func(v any) string
	walk = func(v any) string {
		switch t := v.(type) {
		case map[string]any:
			if s, ok := t[key].(string); ok && s != "" {
				return s
			}
			for _, val := range t {
				if s := walk(val); s != "" {
					return s
				}
			}
		case []any:
			for _, val := range t {
				if s := walk(val); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return walk(generic)
}

func (c *Client) newDirectRetryToken(recipientID, threadID, text, clientContext string) (string, error) {
	state := directRetryState{
		Version: 1, RecipientID: recipientID, ThreadID: threadID,
		ClientContext: clientContext, TextDigest: directTextDigest(text),
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return "", fmt.Errorf("encode direct retry token: %w", err)
	}
	signature := c.signDirectRetryPayload(payload)
	return directRetryTokenPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(signature), nil
}

func (c *Client) validateDirectRetryToken(token, recipientID, threadID, text, clientContext string) error {
	if !strings.HasPrefix(token, directRetryTokenPrefix) {
		return fmt.Errorf("invalid retry token")
	}
	parts := strings.Split(strings.TrimPrefix(token, directRetryTokenPrefix), ".")
	if len(parts) != 2 {
		return fmt.Errorf("invalid retry token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("invalid retry token: %w", err)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(signature, c.signDirectRetryPayload(payload)) {
		return fmt.Errorf("invalid retry token signature")
	}
	var state directRetryState
	if err := json.Unmarshal(payload, &state); err != nil {
		return fmt.Errorf("invalid retry token: %w", err)
	}
	if state.Version != 1 || state.RecipientID != recipientID || state.ThreadID != threadID ||
		state.ClientContext != clientContext || state.TextDigest != directTextDigest(text) {
		return fmt.Errorf("retry token does not match recipient, thread, text, or client context")
	}
	return nil
}

func (c *Client) signDirectRetryPayload(payload []byte) []byte {
	key := sha256.Sum256([]byte(c.cookies.SessionID + "\x00" + c.cookies.CSRFToken + "\x00" + c.cookies.DSUserID))
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

func directTextDigest(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

func (c *Client) createDirectThread(ctx context.Context, recipientID string) (string, error) {
	recipients, _ := json.Marshal([]string{recipientID})
	form := url.Values{"recipient_users": {string(recipients)}}
	if c.cookies.IgDid != "" {
		form.Set("_uuid", c.cookies.IgDid)
	}
	var resp struct {
		Thread struct {
			ID json.RawMessage `json:"thread_id"`
		} `json:"thread"`
		ThreadID json.RawMessage `json:"thread_id"`
		Status   string          `json:"status"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/direct_v2/create_group_thread/", nil, &requestOptions{
		Host: requestHostAPI, IsWrite: true, FormBody: form, MaxAttempts: 1,
	}, &resp); err != nil {
		return "", err
	}
	if resp.Status != "ok" {
		return "", fmt.Errorf("%w: direct thread creation response omitted status=ok", ErrUnexpectedResponse)
	}
	threadID := stringifyID(resp.Thread.ID, resp.ThreadID)
	if err := validateDirectID("created thread ID", threadID); err != nil {
		return "", fmt.Errorf("%w: direct thread creation returned no usable thread ID", ErrUnexpectedResponse)
	}
	return threadID, nil
}

func (c *Client) broadcastDirectText(ctx context.Context, threadID, text, clientContext string) (string, string, error) {
	threadIDs, _ := json.Marshal([]string{threadID})
	form := url.Values{
		"action":               {"send_item"},
		"client_context":       {clientContext},
		"mutation_token":       {clientContext},
		"offline_threading_id": {directOfflineThreadingID(clientContext)},
		"text":                 {text},
		"thread_ids":           {string(threadIDs)},
	}
	if c.cookies.IgDid != "" {
		form.Set("_uuid", c.cookies.IgDid)
	}
	var resp struct {
		Payload struct {
			ItemID json.RawMessage `json:"item_id"`
		} `json:"payload"`
		ItemID json.RawMessage `json:"item_id"`
		Status string          `json:"status"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/direct_v2/threads/broadcast/text/", nil, &requestOptions{
		Host: requestHostAPI, IsWrite: true, FormBody: form,
	}, &resp); err != nil {
		return "", "", err
	}
	if resp.Status != "ok" {
		return "", "", fmt.Errorf("%w: direct text broadcast response omitted status=ok", ErrUnexpectedResponse)
	}
	itemID := stringifyID(resp.Payload.ItemID, resp.ItemID)
	if err := validateDirectID("broadcast item ID", itemID); err != nil {
		return "", "", fmt.Errorf("%w: direct text broadcast returned no usable item ID", ErrUnexpectedResponse)
	}
	return itemID, resp.Status, nil
}

func parseDirectThread(raw json.RawMessage, viewerID string) (*DirectThread, error) {
	var aux struct {
		ThreadID     json.RawMessage   `json:"thread_id"`
		ThreadTitle  string            `json:"thread_title"`
		Users        []json.RawMessage `json:"users"`
		Items        []json.RawMessage `json:"items"`
		LastActivity json.RawMessage   `json:"last_activity_at"`
		IsGroup      bool              `json:"is_group"`
		IsPending    bool              `json:"is_pending"`
		Muted        bool              `json:"muted"`
		ReadState    any               `json:"read_state"`
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse direct thread: %v", ErrUnexpectedResponse, err)
	}
	thread := &DirectThread{
		ID: stringifyID(aux.ThreadID), Title: aux.ThreadTitle,
		LastActivityAt: anyToInt64(aux.LastActivity), IsGroup: aux.IsGroup,
		IsPending: aux.IsPending, Muted: aux.Muted, ReadState: anyToInt(aux.ReadState), Raw: raw,
	}
	if thread.ID == "" {
		return nil, fmt.Errorf("%w: direct thread missing thread_id", ErrUnexpectedResponse)
	}
	for _, userRaw := range aux.Users {
		user, err := parseUser(userRaw)
		if err != nil {
			return nil, err
		}
		thread.Users = append(thread.Users, user)
	}
	for _, itemRaw := range aux.Items {
		item, err := parseDirectItem(itemRaw, thread.ID, viewerID)
		if err != nil {
			return nil, err
		}
		thread.Items = append(thread.Items, item)
	}
	return thread, nil
}

func parseDirectItem(raw json.RawMessage, threadID, viewerID string) (*DirectItem, error) {
	var aux struct {
		ItemID        json.RawMessage `json:"item_id"`
		UserID        json.RawMessage `json:"user_id"`
		ItemType      string          `json:"item_type"`
		Text          string          `json:"text"`
		Timestamp     json.RawMessage `json:"timestamp"`
		ClientContext string          `json:"client_context"`
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse direct item: %v", ErrUnexpectedResponse, err)
	}
	item := &DirectItem{
		ID: stringifyID(aux.ItemID), ThreadID: threadID, UserID: stringifyID(aux.UserID),
		ItemType: aux.ItemType, Text: aux.Text, Timestamp: anyToInt64(aux.Timestamp),
		ClientContext: aux.ClientContext, Raw: raw,
	}
	item.IsSentByViewer = viewerID != "" && item.UserID == viewerID
	if item.ID == "" {
		return nil, fmt.Errorf("%w: direct item missing item_id", ErrUnexpectedResponse)
	}
	return item, nil
}

func anyToInt64(v any) int64 {
	s := stringifyID(v)
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func encodeDirectNextCursor(surface, threadID, cursor string, hasMore bool) (string, error) {
	if !hasMore {
		return "", nil
	}
	if strings.TrimSpace(cursor) == "" {
		return "", fmt.Errorf("%w: direct response has_older without oldest_cursor", ErrUnexpectedResponse)
	}
	raw, err := json.Marshal(directCursor{Version: directCursorVersion, Surface: surface, ThreadID: threadID, Cursor: cursor})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeDirectCursor(value, surface, threadID string) (directCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return directCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	var state directCursor
	if err := json.Unmarshal(raw, &state); err != nil {
		return directCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	if state.Version != directCursorVersion {
		return directCursor{}, fmt.Errorf("unsupported cursor version %d", state.Version)
	}
	if state.Surface != surface || strings.TrimSpace(state.Cursor) == "" {
		return directCursor{}, fmt.Errorf("invalid cursor state")
	}
	if state.ThreadID != threadID {
		return directCursor{}, fmt.Errorf("cursor thread mismatch")
	}
	return state, nil
}

func validateDirectID(name, id string) error {
	if id == "" {
		return fmt.Errorf("%s required", name)
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return fmt.Errorf("%s must be a numeric Instagram ID", name)
		}
	}
	return nil
}

func newDirectClientContext() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(id[:])
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func directOfflineThreadingID(clientContext string) string {
	sum := sha256.Sum256([]byte(clientContext))
	n := binary.BigEndian.Uint64(sum[:8]) & ((1 << 63) - 1)
	return strconv.FormatUint(n, 10)
}

func parseMillis(v string) int64 {
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n / 1000
}
