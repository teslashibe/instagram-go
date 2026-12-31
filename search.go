package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type SearchResult struct {
	Users    []*User    "json:\"users,omitempty\""
	Hashtags []*Hashtag "json:\"hashtags,omitempty\""
	Places   []*Place   "json:\"places,omitempty\""
}

type Place struct {
	Title    string    "json:\"title,omitempty\""
	Subtitle string    "json:\"subtitle,omitempty\""
	Location *Location "json:\"location,omitempty\""
}

func (c *Client) Search(ctx context.Context, query string) (*SearchResult, error) {
	box, err := c.searchBox(ctx, query)
	if err != nil {
		return nil, err
	}
	return &SearchResult{Users: box.users}, nil
}

func (c *Client) SearchUsers(ctx context.Context, query string, count int) ([]*User, error) {
	box, err := c.searchBox(ctx, query)
	if err != nil {
		return nil, err
	}
	if count > 0 && len(box.users) > count {
		return box.users[:count], nil
	}
	return box.users, nil
}

func (c *Client) GetSuggestedUsers(ctx context.Context, targetID string) ([]*User, error) {
	if targetID == "" {
		return nil, fmt.Errorf("instagram: GetSuggestedUsers: targetID required")
	}
	var resp struct {
		Chaining *struct {
			Users []json.RawMessage "json:\"users\""
		} "json:\"xdt_api__v1__discover__chaining\""
	}
	if err := c.graphQL(ctx, opProfileSuggestedUsers, map[string]any{"module": "profile", "target_id": targetID}, &resp, false, routeProfile); err != nil {
		return nil, err
	}
	out := make([]*User, 0)
	if resp.Chaining == nil {
		return out, nil
	}
	for _, raw := range resp.Chaining.Users {
		if u, err := parseUser(raw); err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func normalizeQuery(query string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("instagram: search: query required")
	}
	return query, nil
}
