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

type SavedCollection struct {
	ID         string          "json:\"id\""
	Name       string          "json:\"name,omitempty\""
	MediaCount int             "json:\"media_count\""
	Cover      *Post           "json:\"cover,omitempty\""
	Raw        json.RawMessage "json:\"-\""
}

type Notification struct {
	ID        string          "json:\"id,omitempty\""
	Type      string          "json:\"type,omitempty\""
	User      *User           "json:\"user,omitempty\""
	Text      string          "json:\"text,omitempty\""
	Timestamp int64           "json:\"timestamp,omitempty\""
	Raw       json.RawMessage "json:\"-\""
}

func (c *Client) GetSavedCollections(ctx context.Context) ([]*SavedCollection, error) {
	vars := map[string]any{
		"collection_types": []string{"ALL_MEDIA_AUTO_COLLECTION", "PLAYLIST_AUTO_COLLECTION", "MEDIA", "AUDIO_AUTO_COLLECTION"},
		"first":            12,
	}
	data, err := c.graphQLData(ctx, opSavedPosts, vars, false, routeProfile)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Viewer *struct {
			Collections *struct {
				Edges []struct {
					Node json.RawMessage "json:\"node\""
				} "json:\"edges\""
			} "json:\"collections_unified_with_auto_collections\""
		} "json:\"viewer\""
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("%w: saved collections: %v", ErrUnexpectedResponse, err)
	}
	out := make([]*SavedCollection, 0)
	if resp.Viewer == nil || resp.Viewer.Collections == nil {
		return out, nil
	}
	for _, e := range resp.Viewer.Collections.Edges {
		var node struct {
			ID     string "json:\"collection_id\""
			Name   string "json:\"collection_name\""
			Count  int    "json:\"collection_media_count\""
			Covers []struct {
				Media json.RawMessage "json:\"media\""
			} "json:\"cover_media_list\""
		}
		if err := json.Unmarshal(e.Node, &node); err != nil || node.ID == "" {
			continue
		}
		col := &SavedCollection{ID: node.ID, Name: node.Name, MediaCount: node.Count, Raw: e.Node}
		for _, cover := range node.Covers {
			if len(cover.Media) > 0 && string(cover.Media) != "null" {
				if p, err := parsePost(cover.Media); err == nil {
					col.Cover = p
					break
				}
			}
		}
		out = append(out, col)
	}
	return out, nil
}

func (c *Client) GetNotifications(ctx context.Context) ([]*Notification, error) {
	data, err := c.graphQLData(ctx, opActivityFeed, map[string]any{"inbox_request_data": map[string]any{}, "pending_request_data": map[string]any{}}, false, routeFeed)
	if err != nil {
		return nil, err
	}
	return collectNotifications(data), nil
}

func (c *Client) GetBlockedAccounts(ctx context.Context) ([]*User, error) {
	return c.bloksUsers(ctx, bloksBlockedAccountsApp, "action", bloksBlockedParams, "comet.igweb.PolarisBlockedAccountsSettingsRoute")
}

func (c *Client) GetCloseFriends(ctx context.Context) ([]*User, error) {
	return c.bloksUsers(ctx, bloksCloseFriendsApp, "app", "", "comet.igweb.PolarisCloseFriendsSettingsRoute")
}

func (c *Client) bloksUsers(ctx context.Context, app, kind, params, route string) ([]*User, error) {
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
	form := w.baseForm(reqID, route)
	form.Set("params", params)
	body, _, err := c.doRaw(ctx, http.MethodPost, webBloksPath+"?"+q.Encode(), nil, &requestOptions{FormBody: form, Referer: c.wwwHost + "/accounts/edit/"})
	if err != nil {
		return nil, err
	}
	return collectUsers(body), nil
}

const webBloksVersion = "267deda8f69a9cc0fb28979c97e7be0752d19fff71f75baaa40176a08ac05b56"

const bloksBlockedParams = "{\"container_id_of_list\":1109319538,\"container_id_of_rows\":1109319539}"

func hasCodeAndPK(t map[string]any) bool {
	code, _ := t["code"].(string)
	_, hasPK := t["pk"]
	_, hasType := t["media_type"]
	return code != "" && hasPK && hasType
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
	var resp struct {
		Inbox *struct {
			OldStories []struct {
				ID   string "json:\"pk\""
				Name string "json:\"notif_name\""
				Args *struct {
					Text        string          "json:\"text\""
					Timestamp   float64         "json:\"timestamp\""
					ProfileID   json.RawMessage "json:\"profile_id\""
					ProfileName string          "json:\"profile_name\""
				} "json:\"args\""
			} "json:\"old_stories\""
		} "json:\"xdt_activity_inbox\""
	}
	if err := json.Unmarshal(data, &resp); err != nil || resp.Inbox == nil {
		return nil
	}
	out := make([]*Notification, 0, len(resp.Inbox.OldStories))
	for _, story := range resp.Inbox.OldStories {
		n := &Notification{ID: story.ID, Type: story.Name}
		if story.Args != nil {
			n.Text = story.Args.Text
			n.Timestamp = int64(story.Args.Timestamp)
			user := &User{Username: story.Args.ProfileName}
			if len(story.Args.ProfileID) > 0 {
				var id string
				var numeric float64
				if json.Unmarshal(story.Args.ProfileID, &id) == nil {
					user.ID = id
				} else if json.Unmarshal(story.Args.ProfileID, &numeric) == nil {
					user.ID = strconv.FormatInt(int64(numeric), 10)
				}
			}
			n.User = user
		}
		out = append(out, n)
	}
	return out
}
