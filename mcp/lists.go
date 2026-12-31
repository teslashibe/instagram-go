package mcp

import (
	"context"

	instagram "github.com/teslashibe/instagram-go"
	"github.com/teslashibe/mcptool"
)

type SavedPostsInput struct {
	Limit  int    "json:\"limit,omitempty\"  jsonschema:\"description=maximum saved posts to return,minimum=1,maximum=50,default=12\""
	Cursor string "json:\"cursor,omitempty\" jsonschema:\"description=opaque next_cursor from a previous response\""
}

type ListInput struct {
	Limit int "json:\"limit,omitempty\" jsonschema:\"description=maximum items to return,minimum=1,maximum=100,default=50\""
}

func savedPosts(ctx context.Context, c *instagram.Client, in SavedPostsInput) (any, error) {
	return collectSearchPage(ctx, c.GetSavedPosts(), in.Cursor, in.Limit, "saved")
}

func notifications(ctx context.Context, c *instagram.Client, in ListInput) (any, error) {
	items, err := c.GetNotifications(ctx)
	if err != nil {
		return nil, err
	}
	limit := effectiveLimit(in.Limit)
	if len(items) > limit {
		items = items[:limit]
	}
	return mcptool.Page[*instagram.Notification]{Items: items}, nil
}

func blockedAccounts(ctx context.Context, c *instagram.Client, in ListInput) (any, error) {
	items, err := c.GetBlockedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	limit := effectiveLimit(in.Limit)
	if len(items) > limit {
		items = items[:limit]
	}
	return mcptool.Page[*instagram.User]{Items: items}, nil
}

func closeFriends(ctx context.Context, c *instagram.Client, in ListInput) (any, error) {
	items, err := c.GetCloseFriends(ctx)
	if err != nil {
		return nil, err
	}
	limit := effectiveLimit(in.Limit)
	if len(items) > limit {
		items = items[:limit]
	}
	return mcptool.Page[*instagram.User]{Items: items}, nil
}

var listTools = []mcptool.Tool{
	mcptool.Define[*instagram.Client, SavedPostsInput](
		"instagram_saved_posts",
		"List the authenticated user's saved posts with opaque pagination",
		"GetSavedPosts",
		savedPosts,
	),
	mcptool.Define[*instagram.Client, ListInput](
		"instagram_notifications",
		"List the authenticated user's recent notifications",
		"GetNotifications",
		notifications,
	),
	mcptool.Define[*instagram.Client, ListInput](
		"instagram_blocked_accounts",
		"List the accounts the authenticated user has blocked",
		"GetBlockedAccounts",
		blockedAccounts,
	),
	mcptool.Define[*instagram.Client, ListInput](
		"instagram_close_friends",
		"List the authenticated user's close friends",
		"GetCloseFriends",
		closeFriends,
	),
}
