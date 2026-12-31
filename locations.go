package instagram

import (
	"context"
	"fmt"
)

func (c *Client) GetLocation(ctx context.Context, id string) (*Location, error) {
	if id == "" {
		return nil, fmt.Errorf("instagram: GetLocation: id required")
	}
	it := c.GetLocationPosts(id).WithMaxPages(1)
	for it.Next(ctx) {
		if loc := it.Item().Location; loc != nil && loc.ID != "" {
			return loc, nil
		}
	}
	if err := it.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: location %q has no geotagged post to read", ErrNotFound, id)
}

func (c *Client) SearchLocations(ctx context.Context, query string) ([]*Location, error) {
	if query == "" {
		return nil, fmt.Errorf("instagram: SearchLocations: query required")
	}
	return []*Location{}, nil
}

func (c *Client) GetLocationPosts(id string) *Iterator[*Post] {
	return c.locationIterator(id, "recent")
}

func (c *Client) GetLocationTopPosts(id string) *Iterator[*Post] {
	return c.locationIterator(id, "ranked")
}

func (c *Client) locationIterator(id, tab string) *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		if id == "" {
			return Page[*Post]{}, fmt.Errorf("instagram: location posts: id required")
		}
		vars := mergeVars(map[string]any{
			"after":              nullableString(cursor),
			"first":              12,
			"location_id":        id,
			"page_size_override": 6,
			"tab":                tab,
		}, pv("PolarisShortDramaEnabled", true), pv("PolarisFeaturesViewCountEnabled", true), pv("PolarisSEOIsCrawler", false))
		var resp struct {
			Conn pageConnection "json:\"xdt_location_get_web_info_tab\""
		}
		if err := c.graphQL(ctx, opLocationTab, vars, &resp, false, routeExplore); err != nil {
			return Page[*Post]{}, err
		}
		return connectionMediaPage(resp.Conn, false)
	})
}
