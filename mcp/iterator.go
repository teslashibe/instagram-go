package mcp

import (
	"context"

	instagram "github.com/teslashibe/instagram-go"
)

const defaultLimit = 12

const maxLimit = 50

const maxPagesBackstop = 5

func collectUpTo[T any](ctx context.Context, it *instagram.Iterator[T], limit int) ([]T, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	it.WithMaxPages(maxPagesBackstop)
	out := make([]T, 0, limit)
	for it.Next(ctx) {
		out = append(out, it.Item())
		if len(out) >= limit {
			break
		}
	}
	if err := it.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func effectiveLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}
