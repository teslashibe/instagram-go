package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (c *Client) GetFollowers(userID string) *Iterator[*User] {
	return c.friendshipListIterator(userID, "followers")
}

func (c *Client) GetFollowing(userID string) *Iterator[*User] {
	return c.friendshipListIterator(userID, "following")
}

func (c *Client) friendshipListIterator(userID, kind string) *Iterator[*User] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*User], error) {
		if userID == "" {
			return Page[*User]{}, fmt.Errorf("instagram: Get%s: userID required", kind)
		}
		if err := c.bootstrapWebSession(ctx); err != nil {
			return Page[*User]{}, err
		}
		q := url.Values{}
		q.Set("count", "12")
		q.Set("search_surface", "follow_list_page")
		if cursor != "" {
			q.Set("max_id", cursor)
		}
		var resp struct {
			Users         []json.RawMessage "json:\"users\""
			NextMaxID     string            "json:\"next_max_id\""
			MoreAvailable bool              "json:\"more_available\""
		}
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/friendships/"+url.PathEscape(userID)+"/"+kind+"/", q, &requestOptions{
			WebREST: true,
			Referer: c.wwwHost + "/",
		}, &resp); err != nil {
			return Page[*User]{}, err
		}
		return parseUserList(resp.Users, resp.NextMaxID, resp.MoreAvailable && resp.NextMaxID != "")
	})
}

func parseUserList(raws []json.RawMessage, cursor string, more bool) (Page[*User], error) {
	out := make([]*User, 0, len(raws))
	for _, r := range raws {
		u, err := parseUser(r)
		if err != nil {
			return Page[*User]{}, err
		}
		out = append(out, u)
	}
	return Page[*User]{Items: out, NextCursor: cursor, HasMore: more}, nil
}

func (c *Client) GetFriendship(ctx context.Context, userID string) (*FriendshipStatus, error) {
	if userID == "" {
		return nil, fmt.Errorf("instagram: GetFriendship: userID required")
	}
	u, err := c.GetProfileByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.FriendshipStatus == nil {
		return &FriendshipStatus{}, nil
	}
	return u.FriendshipStatus, nil
}

func (c *Client) GetFriendships(ctx context.Context, userIDs []string) (map[string]*FriendshipStatus, error) {
	if len(userIDs) == 0 {
		return map[string]*FriendshipStatus{}, nil
	}
	out := make(map[string]*FriendshipStatus, len(userIDs))
	for _, id := range userIDs {
		fs, err := c.GetFriendship(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = fs
	}
	return out, nil
}

func (c *Client) Follow(ctx context.Context, userID string) (*FriendshipStatus, error) {
	return c.friendshipMutation(ctx, mutFollow, map[string]any{
		"target_user_id":   userID,
		"container_module": "profile",
		"nav_chain":        "PolarisProfilePostsTabRoot:profilePage:1:via_cold_start",
	}, &FriendshipStatus{Following: true})
}

func (c *Client) Unfollow(ctx context.Context, userID string) (*FriendshipStatus, error) {
	return c.friendshipMutation(ctx, mutUnfollow, map[string]any{
		"target_user_id":   userID,
		"container_module": "profile",
		"nav_chain":        "PolarisProfilePostsTabRoot:profilePage:1:via_cold_start",
	}, &FriendshipStatus{})
}

func (c *Client) Block(ctx context.Context, userID string) (*FriendshipStatus, error) {
	return c.friendshipMutation(ctx, mutBlock, map[string]any{
		"is_auto_block_enabled": nil,
		"surface":               nil,
		"target_user_ids":       []string{userID},
	}, &FriendshipStatus{Blocking: true})
}

func (c *Client) Unblock(ctx context.Context, userID string) (*FriendshipStatus, error) {
	return c.friendshipMutation(ctx, mutUnblock, map[string]any{"target_user_id": userID}, &FriendshipStatus{})
}

func (c *Client) friendshipMutation(ctx context.Context, op graphqlOperation, vars map[string]any, expected *FriendshipStatus) (*FriendshipStatus, error) {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	data, err := c.graphQLData(ctx, op, vars, true, routeProfile)
	if err != nil {
		return nil, err
	}
	if fs := findFriendshipStatus(data); fs != nil {
		return fs, nil
	}
	return expected, nil
}

func findFriendshipStatus(data json.RawMessage) *FriendshipStatus {
	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return nil
	}
	var walk func(v any) *FriendshipStatus
	walk = func(v any) *FriendshipStatus {
		switch t := v.(type) {
		case map[string]any:
			if raw, ok := t["friendship_status"]; ok {
				b, _ := json.Marshal(raw)
				var fs FriendshipStatus
				if json.Unmarshal(b, &fs) == nil {
					return &fs
				}
			}
			for _, val := range t {
				if fs := walk(val); fs != nil {
					return fs
				}
			}
		case []any:
			for _, val := range t {
				if fs := walk(val); fs != nil {
					return fs
				}
			}
		}
		return nil
	}
	return walk(generic)
}

func (c *Client) MutePosts(ctx context.Context, userID string) error {
	if userID == "" {
		return fmt.Errorf("instagram: MutePosts: userID required")
	}
	return c.graphQL(ctx, mutMutePosts, map[string]any{"target_posts_author_id": userID}, nil, true, routeProfile)
}

func (c *Client) UnmutePosts(ctx context.Context, userID string) error {
	if userID == "" {
		return fmt.Errorf("instagram: UnmutePosts: userID required")
	}
	return c.graphQL(ctx, mutUnmutePosts, map[string]any{"target_posts_author_id": userID}, nil, true, routeProfile)
}

func joinStrings(ss []string, sep string) string {
	return strings.Join(ss, sep)
}
