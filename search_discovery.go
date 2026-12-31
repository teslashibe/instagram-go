package instagram

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

type AccountSearchResult struct {
	Users      []*User "json:\"users\""
	NumResults int     "json:\"num_results\""
	HasMore    bool    "json:\"has_more\""
	PageToken  string  "json:\"page_token,omitempty\""
	RankToken  string  "json:\"rank_token,omitempty\""
}

type TypeaheadSearchResult struct {
	Users     []*User "json:\"users\""
	RankToken string  "json:\"rank_token,omitempty\""
}

func (c *Client) SearchPosts(query string) *Iterator[*Post] {
	return c.keywordIterator(query, false)
}

func (c *Client) SearchKeywordPosts(query string) *Iterator[*Post] {
	return c.keywordIterator(query, false)
}

func (c *Client) SearchReels(query string) *Iterator[*Post] {
	return c.keywordIterator(query, true)
}

func (c *Client) keywordIterator(query string, clipsOnly bool) *Iterator[*Post] {
	query = strings.TrimSpace(query)
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		if query == "" {
			return Page[*Post]{}, fmt.Errorf("instagram: keyword search: query required")
		}
		state, err := decodeKeywordSearchCursor(cursor)
		if err != nil {
			return Page[*Post]{}, fmt.Errorf("instagram: keyword search: %w", err)
		}
		if cursor != "" && state.Query != query {
			return Page[*Post]{}, fmt.Errorf("%w: cursor bound to %q, query %q", ErrUnexpectedResponse, state.Query, query)
		}
		page, err := c.keywordSearchPage(ctx, query, state.After, clipsOnly)
		if err != nil {
			return Page[*Post]{}, err
		}
		if clipsOnly || !page.HasMore {
			page.NextCursor = ""
			page.HasMore = false
			return page, nil
		}
		encoded, err := encodeKeywordSearchCursor(keywordSearchCursor{Query: query, After: page.NextCursor})
		if err != nil {
			return Page[*Post]{}, fmt.Errorf("instagram: keyword search: encode cursor: %w", err)
		}
		page.NextCursor = encoded
		return page, nil
	})
}

func (c *Client) keywordSearchPage(ctx context.Context, query, after string, clipsOnly bool) (Page[*Post], error) {
	vars := map[string]any{"query": query, "search_session_id": newSearchSessionID(), "serp_session_id": newSearchSessionID()}
	if after != "" {
		vars["after"] = after
	}
	var resp struct {
		SERP struct {
			Edges []struct {
				Node struct {
					Type  string            "json:\"__typename\""
					Items []json.RawMessage "json:\"items\""
				} "json:\"node\""
			} "json:\"edges\""
			PageInfo struct {
				EndCursor   string "json:\"end_cursor\""
				HasNextPage bool   "json:\"has_next_page\""
			} "json:\"page_info\""
		} "json:\"xdt_fbsearch__top_serp_graphql\""
	}
	if err := c.graphQL(ctx, opKeywordSearch, vars, &resp, false, routeExplore); err != nil {
		return Page[*Post]{}, err
	}
	var raws []json.RawMessage
	for _, e := range resp.SERP.Edges {
		for _, item := range e.Node.Items {
			if len(item) > 0 && string(item) != "null" {
				raws = append(raws, item)
			}
		}
	}
	posts := make([]*Post, 0, len(raws))
	for _, raw := range raws {
		p, err := parsePost(raw)
		if err != nil {
			return Page[*Post]{}, err
		}
		if clipsOnly && p.ProductType != "clips" {
			continue
		}
		posts = append(posts, p)
	}
	page := Page[*Post]{Items: posts}
	if resp.SERP.PageInfo.HasNextPage {
		page.NextCursor = resp.SERP.PageInfo.EndCursor
		page.HasMore = true
	}
	return page, nil
}

type keywordSearchCursor struct {
	Query string "json:\"q\""
	After string "json:\"after,omitempty\""
}

func encodeKeywordSearchCursor(cursor keywordSearchCursor) (string, error) {
	b, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func decodeKeywordSearchCursor(encoded string) (keywordSearchCursor, error) {
	var cursor keywordSearchCursor
	if encoded == "" {
		return cursor, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return cursor, fmt.Errorf("%w: keyword search cursor: %v", ErrUnexpectedResponse, err)
	}
	if err := json.Unmarshal(b, &cursor); err != nil {
		return cursor, fmt.Errorf("%w: keyword search cursor: %v", ErrUnexpectedResponse, err)
	}
	return cursor, nil
}

func (c *Client) SearchAccounts(ctx context.Context, query string) (*AccountSearchResult, error) {
	box, err := c.searchBox(ctx, query)
	if err != nil {
		return nil, err
	}
	return &AccountSearchResult{Users: box.users, NumResults: len(box.users), RankToken: box.rankToken}, nil
}

func (c *Client) SearchTypeaheadUsers(ctx context.Context, query string, count int) (*TypeaheadSearchResult, error) {
	box, err := c.searchBox(ctx, query)
	if err != nil {
		return nil, err
	}
	users := box.users
	if count > 0 && len(users) > count {
		users = users[:count]
	}
	return &TypeaheadSearchResult{Users: users, RankToken: box.rankToken}, nil
}

func (c *Client) KeywordTypeahead(ctx context.Context, query string) ([]string, error) {
	box, err := c.searchBox(ctx, query)
	if err != nil {
		return nil, err
	}
	return box.keywords, nil
}

type searchBoxResult struct {
	users     []*User
	keywords  []string
	rankToken string
}

func (c *Client) searchBox(ctx context.Context, query string) (*searchBoxResult, error) {
	query, err := normalizeQuery(query)
	if err != nil {
		return nil, err
	}
	session := newSearchSessionID()
	vars := map[string]any{
		"hasQuery": true,
		"data": map[string]any{
			"context":           "blended",
			"include_reel":      "true",
			"query":             query,
			"rank_token":        "",
			"search_session_id": session,
			"search_surface":    "web_top_search",
		},
	}
	var resp struct {
		Conn struct {
			Users []struct {
				User json.RawMessage "json:\"user\""
			} "json:\"users\""
			SeeMore *struct {
				List []struct {
					Keyword struct {
						Name string "json:\"name\""
					} "json:\"keyword\""
				} "json:\"list\""
			} "json:\"see_more\""
			RankToken string "json:\"rank_token\""
		} "json:\"xdt_api__v1__fbsearch__topsearch_connection\""
	}
	if err := c.graphQL(ctx, opSearchBox, vars, &resp, false, routeExplore); err != nil {
		return nil, err
	}
	out := &searchBoxResult{rankToken: resp.Conn.RankToken}
	for _, u := range resp.Conn.Users {
		if user, err := parseUser(u.User); err == nil {
			out.users = append(out.users, user)
		}
	}
	if resp.Conn.SeeMore != nil {
		for _, item := range resp.Conn.SeeMore.List {
			if item.Keyword.Name != "" {
				out.keywords = append(out.keywords, item.Keyword.Name)
			}
		}
	}
	return out, nil
}

func newSearchSessionID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return hex.EncodeToString(raw[0:4]) + "-" +
		hex.EncodeToString(raw[4:6]) + "-" +
		hex.EncodeToString(raw[6:8]) + "-" +
		hex.EncodeToString(raw[8:10]) + "-" +
		hex.EncodeToString(raw[10:16])
}
