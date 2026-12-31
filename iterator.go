package instagram

import (
	"context"
	"fmt"
)

const maxConsecutiveEmptyPages = 100

type Iterator[T any] struct {
	fetch     func(ctx context.Context, cursor string) (Page[T], error)
	page      Page[T]
	pageIdx   int
	cursor    string
	pagesSeen int
	err       error
	maxPages  int
}

func newIterator[T any](fetch func(ctx context.Context, cursor string) (Page[T], error)) *Iterator[T] {
	return &Iterator[T]{fetch: fetch}
}

func newIteratorWithCursor[T any](fetch func(ctx context.Context, cursor string) (Page[T], error), cursor string) *Iterator[T] {
	return &Iterator[T]{fetch: fetch, cursor: cursor}
}

func (it *Iterator[T]) WithMaxPages(n int) *Iterator[T] {
	it.maxPages = n
	return it
}

func (it *Iterator[T]) WithCursor(cursor string) *Iterator[T] {
	if it.pagesSeen == 0 && it.pageIdx == 0 {
		it.cursor = cursor
	}
	return it
}

func (it *Iterator[T]) Next(ctx context.Context) bool {
	if it.err != nil {
		return false
	}
	if it.pageIdx < len(it.page.Items) {
		it.pageIdx++
		return true
	}

	emptyCursors := make(map[string]struct{})
	for emptyPages := 0; ; emptyPages++ {
		if it.pagesSeen > 0 && !it.page.HasMore {
			return false
		}
		if it.maxPages > 0 && it.pagesSeen >= it.maxPages {
			return false
		}
		if emptyPages >= maxConsecutiveEmptyPages {
			it.err = fmt.Errorf("%w: pagination exceeded %d consecutive empty pages", ErrUnexpectedResponse, maxConsecutiveEmptyPages)
			return false
		}

		previousCursor := it.cursor
		page, err := it.fetch(ctx, previousCursor)
		if err != nil {
			it.err = err
			return false
		}
		it.pagesSeen++
		it.page = page
		it.cursor = page.NextCursor
		it.pageIdx = 0
		if len(page.Items) > 0 {
			it.pageIdx = 1
			return true
		}
		if !page.HasMore {
			return false
		}
		if page.NextCursor == "" || page.NextCursor == previousCursor {
			it.err = fmt.Errorf("%w: pagination cursor did not advance after an empty page", ErrUnexpectedResponse)
			return false
		}
		if _, seen := emptyCursors[page.NextCursor]; seen {
			it.err = fmt.Errorf("%w: pagination cursor repeated after an empty page", ErrUnexpectedResponse)
			return false
		}
		emptyCursors[page.NextCursor] = struct{}{}
	}
}

func (it *Iterator[T]) Item() T {
	if it.pageIdx < 1 || it.pageIdx > len(it.page.Items) {
		var zero T
		return zero
	}
	return it.page.Items[it.pageIdx-1]
}

func (it *Iterator[T]) Err() error { return it.err }

func (it *Iterator[T]) Cursor() string { return it.cursor }

func (it *Iterator[T]) Collect(ctx context.Context) ([]T, error) {
	var out []T
	for it.Next(ctx) {
		out = append(out, it.Item())
	}
	return out, it.Err()
}
