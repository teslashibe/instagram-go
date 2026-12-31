package instagram

import (
	"context"
	"fmt"
	"strings"
)

func (c *Client) GetHashtag(ctx context.Context, name string) (*Hashtag, error) {
	name = normalizeTag(name)
	if name == "" {
		return nil, fmt.Errorf("instagram: GetHashtag: name required")
	}
	var resp struct {
		Tag *struct {
			ID string "json:\"id\""
		} "json:\"fetch__XDTTagInfo\""
	}
	if err := c.graphQL(ctx, opHashtagHeader, map[string]any{"tag_name": name}, &resp, false, routeExplore); err != nil {
		return nil, err
	}
	if resp.Tag == nil || resp.Tag.ID == "" {
		return nil, fmt.Errorf("%w: hashtag %q", ErrNotFound, name)
	}
	return &Hashtag{ID: resp.Tag.ID, Name: name}, nil
}

func (c *Client) GetHashtagPosts(name string) *Iterator[*Post] {
	return c.hashtagIterator(name, false)
}

func (c *Client) GetHashtagTopPosts(name string) *Iterator[*Post] {
	return c.hashtagIterator(name, false)
}

func (c *Client) GetHashtagClips(name string) *Iterator[*Post] {
	return c.hashtagIterator(name, true)
}

func (c *Client) hashtagIterator(name string, clipsOnly bool) *Iterator[*Post] {
	name = normalizeTag(name)
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		if name == "" {
			return Page[*Post]{}, fmt.Errorf("instagram: hashtag: name required")
		}
		state, err := decodeKeywordSearchCursor(cursor)
		if err != nil {
			return Page[*Post]{}, fmt.Errorf("instagram: hashtag: %w", err)
		}
		if cursor != "" && state.Query != "#"+name {
			return Page[*Post]{}, fmt.Errorf("%w: cursor bound to %q, hashtag %q", ErrUnexpectedResponse, state.Query, "#"+name)
		}
		page, err := c.keywordSearchPage(ctx, "#"+name, state.After, clipsOnly)
		if err != nil {
			return Page[*Post]{}, err
		}
		if page.HasMore {
			encoded, err := encodeKeywordSearchCursor(keywordSearchCursor{Query: "#" + name, After: page.NextCursor})
			if err != nil {
				return Page[*Post]{}, err
			}
			page.NextCursor = encoded
		}
		return page, nil
	})
}

func (c *Client) FollowHashtag(ctx context.Context, name string) error {
	return fmt.Errorf("%w: following hashtags is not exposed by the current web client", ErrUnexpectedResponse)
}

func (c *Client) UnfollowHashtag(ctx context.Context, name string) error {
	return fmt.Errorf("%w: unfollowing hashtags is not exposed by the current web client", ErrUnexpectedResponse)
}

func normalizeTag(name string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "#")
}
