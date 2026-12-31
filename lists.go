package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const (
	webBloksPath            = "/async/wbloks/fetch/"
	bloksBlockedAccountsApp = "com.instagram.portable_settings.blocked_accounts.blocked_accounts_reloader"
	bloksCloseFriendsApp    = "com.instagram.portable_settings.privacy.close_friends_screen_v2"
)

type Notification struct {
	ID        string          "json:\"id,omitempty\""
	Type      string          "json:\"type,omitempty\""
	User      *User           "json:\"user,omitempty\""
	Text      string          "json:\"text,omitempty\""
	Timestamp int64           "json:\"timestamp,omitempty\""
	Raw       json.RawMessage "json:\"-\""
}

func (c *Client) GetSavedPosts() *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		vars := map[string]any{
			"collection_types": []string{"ALL_MEDIA_AUTO_COLLECTION", "PLAYLIST_AUTO_COLLECTION", "MEDIA", "AUDIO_AUTO_COLLECTION"},
			"first":            12,
		}
		if cursor != "" {
			vars["after"] = cursor
		}
		data, err := c.graphQLData(ctx, opSavedPosts, vars, false, routeProfile)
		if err != nil {
			return Page[*Post]{}, err
		}
		raws, next, more := collectPostNodes(data)
		page, err := parsePostList(raws, next, more)
		if err != nil {
			return Page[*Post]{}, err
		}
		if !more {
			page.NextCursor = ""
		}
		return page, nil
	})
}

func (c *Client) GetNotifications(ctx context.Context) ([]*Notification, error) {
	data, err := c.graphQLData(ctx, opActivityFeed, map[string]any{"inbox_request_data": map[string]any{}, "pending_request_data": map[string]any{}}, false, routeFeed)
	if err != nil {
		return nil, err
	}
	return collectNotifications(data), nil
}

func (c *Client) GetBlockedAccounts(ctx context.Context) ([]*User, error) {
	return c.bloksUsers(ctx, bloksBlockedAccountsApp, "action")
}

func (c *Client) GetCloseFriends(ctx context.Context) ([]*User, error) {
	return c.bloksUsers(ctx, bloksCloseFriendsApp, "app")
}

func (c *Client) bloksUsers(ctx context.Context, app, kind string) ([]*User, error) {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return nil, fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	reqID, _ := w.nextRequest(false)
	q := url.Values{}
	q.Set("appid", app)
	q.Set("type", kind)
	q.Set("__bkv", webBloksVersion)
	form := w.baseForm(reqID, routeProfile)
	form.Del("__crn")
	body, _, err := c.doRaw(ctx, http.MethodPost, webBloksPath+"?"+q.Encode(), nil, &requestOptions{FormBody: form, Referer: c.wwwHost + "/accounts/edit/"})
	if err != nil {
		return nil, err
	}
	return collectUsers(body), nil
}

const webBloksVersion = "267deda8f69a9cc0fb28979c97e7be0752d19fff71f75baaa40176a08ac05b56"

func collectPostNodes(data json.RawMessage) ([]json.RawMessage, string, bool) {
	var generic any
	if json.Unmarshal(data, &generic) != nil {
		return nil, "", false
	}
	var raws []json.RawMessage
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if media, ok := t["media"].(map[string]any); ok {
				walk(media)
				return
			}
			if hasCodeAndPK(t) {
				if b, err := json.Marshal(t); err == nil {
					raws = append(raws, b)
				}
				return
			}
			for _, val := range t {
				walk(val)
			}
		case []any:
			for _, val := range t {
				walk(val)
			}
		}
	}
	walk(generic)
	next, more := connectionCursor(generic)
	return raws, next, more
}

func hasCodeAndPK(t map[string]any) bool {
	code, _ := t["code"].(string)
	_, hasPK := t["pk"]
	_, hasType := t["media_type"]
	return code != "" && hasPK && hasType
}

func connectionCursor(generic any) (string, bool) {
	var end string
	var more bool
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if pi, ok := t["page_info"].(map[string]any); ok {
				if s, ok := pi["end_cursor"].(string); ok && s != "" {
					end = s
				}
				if b, ok := pi["has_next_page"].(bool); ok {
					more = more || b
				}
			}
			for _, val := range t {
				walk(val)
			}
		case []any:
			for _, val := range t {
				walk(val)
			}
		}
	}
	walk(generic)
	if !more {
		return "", false
	}
	return end, true
}

func collectUsers(body []byte) []*User {
	var generic any
	if json.Unmarshal(body, &generic) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []*User
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			id := stringifyAny(t["pk"], t["pk_id"], t["igid"], t["id"])
			username, _ := t["username"].(string)
			if id != "" && username != "" && !seen[id] {
				seen[id] = true
				out = append(out, &User{ID: id, Username: username})
			}
			for _, val := range t {
				walk(val)
			}
		case []any:
			for _, val := range t {
				walk(val)
			}
		}
	}
	walk(generic)
	return out
}

func stringifyAny(vals ...any) string {
	for _, v := range vals {
		switch t := v.(type) {
		case string:
			if t != "" {
				return t
			}
		case float64:
			if t != 0 {
				return strconv.FormatInt(int64(t), 10)
			}
		}
	}
	return ""
}

func collectNotifications(data json.RawMessage) []*Notification {
	var generic any
	if json.Unmarshal(data, &generic) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []*Notification
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if user, ok := t["user"].(map[string]any); ok {
				if _, hasTS := t["timestamp"].(float64); hasTS {
					id := stringifyAny(t["id"], t["node_id"])
					if id != "" && !seen[id] {
						seen[id] = true
						raw, _ := json.Marshal(t)
						n := &Notification{ID: id, Raw: raw, Timestamp: int64(t["timestamp"].(float64))}
						n.Type, _ = t["__typename"].(string)
						n.Text, _ = t["text"].(string)
						if b, err := json.Marshal(user); err == nil {
							n.User, _ = parseUser(b)
						}
						out = append(out, n)
					}
				}
			}
			for _, val := range t {
				walk(val)
			}
		case []any:
			for _, val := range t {
				walk(val)
			}
		}
	}
	walk(generic)
	return out
}
