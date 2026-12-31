package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

func (c *Client) GetStoryTray(ctx context.Context) ([]*StoryReel, error) {
	var resp struct {
		Tray struct {
			Tray []json.RawMessage "json:\"tray\""
		} "json:\"xdt_api__v1__feed__reels_tray\""
	}
	if err := c.graphQL(ctx, opStoryTray, map[string]any{"data": map[string]any{"is_following_feed": false, "reason": "web_home"}}, &resp, false, routeFeed); err != nil {
		return nil, err
	}
	out := make([]*StoryReel, 0, len(resp.Tray.Tray))
	for _, raw := range resp.Tray.Tray {
		r, err := parseStoryReel(raw)
		if err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (c *Client) GetUserStories(ctx context.Context, userID string) (*StoryReel, error) {
	if userID == "" {
		return nil, fmt.Errorf("instagram: GetUserStories: userID required")
	}
	reels, err := c.reelsMedia(ctx, []string{userID}, userID)
	if err != nil {
		return nil, err
	}
	if r, ok := reels[userID]; ok && len(r.Items) > 0 {
		return r, nil
	}
	return &StoryReel{ID: userID}, nil
}

func (c *Client) GetReelsMedia(ctx context.Context, reelIDs []string) (map[string]*StoryReel, error) {
	if len(reelIDs) == 0 {
		return map[string]*StoryReel{}, nil
	}
	if len(reelIDs) > 50 {
		reelIDs = reelIDs[:50]
	}
	return c.reelsMedia(ctx, reelIDs, reelIDs[0])
}

func (c *Client) reelsMedia(ctx context.Context, reelIDs []string, initial string) (map[string]*StoryReel, error) {
	ids := make([]any, 0, len(reelIDs))
	for _, id := range reelIDs {
		ids = append(ids, id)
	}
	vars := mergeVars(map[string]any{
		"initial_reel_id": initial,
		"reel_ids":        ids,
		"first":           3,
		"last":            2,
	}, pv("PolarisCommunityNoteStoriesLabelEnabled", true), pv("PolarisLegalReportEnabled", false))
	data, err := c.graphQLData(ctx, opStoryGallery, vars, false, routeFeed)
	if err != nil {
		return nil, err
	}
	return parseReelsMedia(data)
}

func parseReelsMedia(data json.RawMessage) (map[string]*StoryReel, error) {
	var resp struct {
		Conn *struct {
			Edges []struct {
				Node json.RawMessage "json:\"node\""
			} "json:\"edges\""
		} "json:\"xdt_api__v1__feed__reels_media__connection\""
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("%w: reels media: %v", ErrUnexpectedResponse, err)
	}
	out := map[string]*StoryReel{}
	if resp.Conn == nil {
		return out, nil
	}
	for _, e := range resp.Conn.Edges {
		if len(e.Node) == 0 || string(e.Node) == "null" {
			continue
		}
		reel, err := parseStoryReel(e.Node)
		if err != nil || reel.ID == "" {
			continue
		}
		out[reel.ID] = reel
	}
	return out, nil
}

func (c *Client) GetHighlights(ctx context.Context, userID string) ([]*StoryReel, error) {
	if userID == "" {
		return nil, fmt.Errorf("instagram: GetHighlights: userID required")
	}
	var resp struct {
		Highlights struct {
			Edges []struct {
				Node json.RawMessage "json:\"node\""
			} "json:\"edges\""
		} "json:\"highlights\""
	}
	if err := c.graphQL(ctx, opProfileHighlightsTray, map[string]any{"first": "12", "user_id": userID}, &resp, false, routeProfile); err != nil {
		return nil, err
	}
	out := make([]*StoryReel, 0, len(resp.Highlights.Edges))
	for _, e := range resp.Highlights.Edges {
		r, err := parseStoryReel(e.Node)
		if err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (c *Client) MarkStorySeen(ctx context.Context, reelID, mediaPK string, takenAt int64) error {
	if reelID == "" || mediaPK == "" {
		return fmt.Errorf("instagram: MarkStorySeen: reelID and mediaPK required")
	}
	return c.graphQL(ctx, mutStorySeen, map[string]any{
		"reelId":           reelID,
		"reelMediaId":      mediaPK,
		"reelMediaOwnerId": reelID,
		"reelMediaTakenAt": takenAt,
		"viewSeenAt":       time.Now().Unix(),
	}, nil, true, routeFeed)
}

func parseStoryReel(raw json.RawMessage) (*StoryReel, error) {
	var aux struct {
		ID              json.RawMessage   "json:\"id\""
		Title           string            "json:\"title\""
		User            json.RawMessage   "json:\"user\""
		Items           []json.RawMessage "json:\"items\""
		LatestReelMedia int64             "json:\"latest_reel_media\""
		HasBesties      bool              "json:\"has_besties_media\""
		Cover           json.RawMessage   "json:\"cover_media\""
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse story reel: %v", ErrUnexpectedResponse, err)
	}
	r := &StoryReel{
		ID:              stringifyID(aux.ID),
		Title:           aux.Title,
		LatestReelMedia: aux.LatestReelMedia,
		Raw:             raw,
	}
	if len(aux.User) > 0 && string(aux.User) != "null" {
		if u, err := parseUser(aux.User); err == nil {
			r.User = u
			if r.ID == "" {
				r.ID = u.ID
			}
		}
	}
	for _, item := range aux.Items {
		s, err := parseStory(item)
		if err != nil {
			continue
		}
		r.Items = append(r.Items, s)
	}
	return r, nil
}

func parseStory(raw json.RawMessage) (*Story, error) {
	var aux struct {
		PK             json.RawMessage "json:\"pk\""
		ID             json.RawMessage "json:\"id\""
		MediaType      int             "json:\"media_type\""
		TakenAt        int64           "json:\"taken_at\""
		ExpiringAt     int64           "json:\"expiring_at\""
		User           json.RawMessage "json:\"user\""
		ImageVersions2 *struct {
			Candidates []ImageVersion "json:\"candidates\""
		} "json:\"image_versions2\""
		VideoVersions []VideoVersion "json:\"video_versions\""
		Audience      string         "json:\"audience\""
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, err
	}
	s := &Story{
		ID:         stringifyID(aux.PK, aux.ID),
		MediaType:  MediaType(aux.MediaType),
		TakenAt:    aux.TakenAt,
		ExpiringAt: aux.ExpiringAt,
		Audience:   aux.Audience,
		Raw:        raw,
	}
	if s.ID == "" || aux.MediaType == 0 {
		return nil, fmt.Errorf("%w: story item without media", ErrUnexpectedResponse)
	}
	if aux.ImageVersions2 != nil {
		s.ImageVersions = aux.ImageVersions2.Candidates
	}
	s.VideoVersions = aux.VideoVersions
	if len(aux.User) > 0 && string(aux.User) != "null" {
		if u, err := parseUser(aux.User); err == nil {
			s.User = u
		}
	}
	return s, nil
}

func intToString(n int64) string {
	return fmt.Sprintf("%d", n)
}
