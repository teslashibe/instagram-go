package instagram

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *Client) GetPost(ctx context.Context, shortcode string) (*Post, error) {
	shortcode = strings.TrimSpace(shortcode)
	if shortcode == "" {
		return nil, fmt.Errorf("instagram: GetPost: shortcode required")
	}
	var resp struct {
		Info *struct {
			Items []json.RawMessage "json:\"items\""
		} "json:\"xdt_api__v1__media__shortcode__web_info\""
	}
	if err := c.graphQL(ctx, opPostRoot, postRootVars(shortcode), &resp, false, routeExplore); err != nil {
		return nil, err
	}
	if resp.Info == nil || len(resp.Info.Items) == 0 {
		return nil, fmt.Errorf("%w: shortcode %q", ErrMediaUnavailable, shortcode)
	}
	return parsePost(resp.Info.Items[0])
}

func (c *Client) GetPostByID(ctx context.Context, mediaID string) (*Post, error) {
	if mediaID == "" {
		return nil, fmt.Errorf("instagram: GetPostByID: mediaID required")
	}
	if i := strings.IndexByte(mediaID, '_'); i > 0 {
		mediaID = mediaID[:i]
	}
	code, err := mediaIDToShortcode(mediaID)
	if err != nil {
		return nil, fmt.Errorf("instagram: GetPostByID: %w", err)
	}
	return c.GetPost(ctx, code)
}

func shortcodeToMediaID(code string) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	idx := make(map[byte]uint64, len(alphabet))
	for i := 0; i < len(alphabet); i++ {
		idx[alphabet[i]] = uint64(i)
	}
	var n uint64
	for i := 0; i < len(code); i++ {
		v, ok := idx[code[i]]
		if !ok {
			return "", fmt.Errorf("invalid shortcode character %q in %q", code[i], code)
		}
		n = n*64 + v
	}
	return strconv.FormatUint(n, 10), nil
}

func mediaIDToShortcode(mediaID string) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	n, ok := new(big.Int).SetString(mediaID, 10)
	if !ok {
		return "", fmt.Errorf("invalid media id %q", mediaID)
	}
	if n.Sign() == 0 {
		return "", fmt.Errorf("invalid media id %q", mediaID)
	}
	base := big.NewInt(64)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

func postRootVars(shortcode string) map[string]any {
	return mergeVars(map[string]any{"include_longform_landscape_cover": false, "shortcode": shortcode},
		pv("PolarisLegalReportEnabled", false),
		pv("PolarisAdDebugToolEnabled", false),
		pv("PolarisShortDramaEnabled", true),
		pv("PolarisProductTagIndicatorEnabled", true),
		pv("PolarisLinksInMediaEnabled", true),
		pv("PolarisFeaturesViewCountEnabled", true),
		pv("PolarisThreadsStyleCommentsEnabled", false),
		pv("PolarisMultiCaptionCarouselEnabled", true),
	)
}

func (c *Client) GetPosts(userID string) *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		username, err := c.usernameFor(ctx, userID)
		if err != nil {
			return Page[*Post]{}, err
		}
		vars := mergeVarsList(map[string]any{
			"after":    nullableString(cursor),
			"before":   nil,
			"first":    12,
			"last":     nil,
			"data":     map[string]any{"count": 12, "include_reel_media_seen_timestamp": true, "include_relationship_info": true, "latest_besties_reel_media": true, "latest_reel_media": true},
			"username": username,
		}, postsVars())
		var resp struct {
			Conn pageConnection "json:\"xdt_api__v1__feed__user_timeline_graphql_connection\""
		}
		if err := c.graphQL(ctx, opProfilePosts, vars, &resp, false, routeProfile); err != nil {
			return Page[*Post]{}, err
		}
		return connectionMediaPage(resp.Conn, false)
	})
}

func postsVars() []map[string]any {
	return []map[string]any{
		pv("PolarisProductTagIndicatorEnabled", true),
		pv("PolarisLinksInMediaEnabled", true),
		pv("PolarisMultiCaptionCarouselEnabled", true),
		pv("PolarisShortDramaEnabled", true),
		pv("PolarisFeaturesViewCountEnabled", true),
		pv("PolarisSEOIsCrawler", false),
		pv("PolarisThreadsStyleCommentsEnabled", false),
		pv("PolarisReelsRecoDebugOverlayEnabled", false),
		pv("PolarisIsMobileWeb", false),
	}
}

func (c *Client) GetReels(userID string) *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		vars := mergeVars(map[string]any{
			"after":   nullableString(cursor),
			"before":  nil,
			"first":   12,
			"last":    nil,
			"data":    map[string]any{"include_feed_video": true, "page_size": 12, "target_user_id": userID},
			"user_id": userID,
		}, pv("PolarisProductTagIndicatorEnabled", true), pv("PolarisFeaturesViewCountEnabled", true), pv("PolarisShortDramaEnabled", true))
		var resp struct {
			User *struct {
				Clips pageConnection "json:\"clips_connection\""
			} "json:\"fetch__XDTUserDict\""
		}
		if err := c.graphQL(ctx, opProfileReelsTab, vars, &resp, false, routeProfile); err != nil {
			return Page[*Post]{}, err
		}
		if resp.User == nil {
			return Page[*Post]{}, nil
		}
		return connectionWrappedMediaPage(resp.User.Clips)
	})
}

func (c *Client) GetTaggedPosts(userID string) *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		vars := mergeVars(map[string]any{
			"after":   nullableString(cursor),
			"before":  nil,
			"first":   12,
			"last":    nil,
			"count":   12,
			"user_id": userID,
		}, pv("PolarisShortDramaEnabled", true), pv("PolarisFeaturesViewCountEnabled", true), pv("PolarisSEOIsCrawler", false))
		var resp struct {
			Conn pageConnection "json:\"xdt_api__v1__usertags__user_id__feed_connection\""
		}
		if err := c.graphQL(ctx, opProfileTaggedTab, vars, &resp, false, routeProfile); err != nil {
			return Page[*Post]{}, err
		}
		return connectionMediaPage(resp.Conn, false)
	})
}

func (c *Client) GetTimeline() *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		if err := c.bootstrapWebSession(ctx); err != nil {
			return Page[*Post]{}, err
		}
		c.webMu.Lock()
		device := c.web.deviceID
		c.webMu.Unlock()
		vars := mergeVars(map[string]any{
			"after":  nullableString(cursor),
			"before": nil,
			"data": map[string]any{
				"device_id":                        device,
				"is_async_ads_double_request":      "0",
				"is_async_ads_in_headload_enabled": "0",
				"is_async_ads_rti":                 "0",
				"rti_delivery_backend":             "0",
			},
			"first":   3,
			"last":    nil,
			"variant": "home",
		},
			pv("PolarisShortDramaEnabled", true),
			pv("PolarisProductTagIndicatorEnabled", true),
			pv("PolarisLinksInMediaEnabled", true),
			pv("PolarisMultiCaptionCarouselEnabled", true),
			pv("PolarisFeaturesViewCountEnabled", true),
			pv("PolarisReelsRecoDebugOverlayEnabled", false),
			pv("PolarisIsMobileWeb", false),
			pv("PolarisLegalReportEnabled", false),
			pv("PolarisAdDebugToolEnabled", false),
			pv("PolarisSuggestedUserFeedUnitCardsEnabled", true),
			pv("PolarisThreadsStyleCommentsEnabled", false),
		)
		var resp struct {
			Conn pageConnection "json:\"xdt_api__v1__feed__timeline__connection\""
		}
		if err := c.graphQL(ctx, opFeedTimeline, vars, &resp, false, routeFeed); err != nil {
			return Page[*Post]{}, err
		}
		return connectionMediaPage(resp.Conn, true)
	})
}

func (c *Client) GetExplore() *Iterator[*Post] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Post], error) {
		if err := c.bootstrapWebSession(ctx); err != nil {
			return Page[*Post]{}, err
		}
		state, err := decodeExploreCursor(cursor)
		if err != nil {
			return Page[*Post]{}, fmt.Errorf("instagram: GetExplore: %w", err)
		}
		q := url.Values{}
		q.Set("is_nonpersonalized_explore", "false")
		q.Set("is_prefetch", "false")
		q.Set("module", "explore_popular")
		if state.MaxID != "" {
			q.Set("max_id", state.MaxID)
		}
		if state.PagingToken != "" {
			q.Set("session_paging_token", state.PagingToken)
		}
		var resp struct {
			SectionalItems []struct {
				LayoutContent struct {
					Medias []struct {
						Media json.RawMessage "json:\"media\""
					} "json:\"medias\""
				} "json:\"layout_content\""
			} "json:\"sectional_items\""
			NextMaxID          string "json:\"next_max_id\""
			MaxID              string "json:\"max_id\""
			MoreAvailable      bool   "json:\"more_available\""
			SessionPagingToken string "json:\"session_paging_token\""
		}
		if err := c.doJSON(ctx, http.MethodGet, webExplorePath, q, &requestOptions{WebREST: true, Referer: c.wwwHost + "/explore/"}, &resp); err != nil {
			return Page[*Post]{}, err
		}
		var raws []json.RawMessage
		for _, sec := range resp.SectionalItems {
			for _, m := range sec.LayoutContent.Medias {
				if len(m.Media) > 0 && string(m.Media) != "null" {
					raws = append(raws, m.Media)
				}
			}
		}
		page, err := parsePostList(raws, "", false)
		if err != nil {
			return Page[*Post]{}, err
		}
		if resp.MoreAvailable {
			next := resp.NextMaxID
			if next == "" {
				next = resp.MaxID
			}
			page.NextCursor, err = encodeExploreCursor(exploreCursor{MaxID: next, PagingToken: resp.SessionPagingToken})
			if err != nil {
				return Page[*Post]{}, err
			}
			page.HasMore = true
		}
		return page, nil
	})
}

type exploreCursor struct {
	MaxID       string "json:\"max_id\""
	PagingToken string "json:\"session_paging_token,omitempty\""
}

func encodeExploreCursor(c exploreCursor) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func decodeExploreCursor(cursor string) (exploreCursor, error) {
	var c exploreCursor
	if cursor == "" {
		return c, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return c, fmt.Errorf("%w: explore cursor: %v", ErrUnexpectedResponse, err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%w: explore cursor: %v", ErrUnexpectedResponse, err)
	}
	return c, nil
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func connectionMediaPage(conn pageConnection, skipNil bool) (Page[*Post], error) {
	var raws []json.RawMessage
	for _, e := range conn.Edges {
		var edge struct {
			Node json.RawMessage "json:\"node\""
		}
		if err := json.Unmarshal(e, &edge); err != nil || len(edge.Node) == 0 || string(edge.Node) == "null" {
			continue
		}
		raws = append(raws, edge.Node)
	}
	page, err := parsePostList(raws, "", false)
	if err != nil {
		return Page[*Post]{}, err
	}
	page.NextCursor, page.HasMore = conn.cursor()
	return page, nil
}

func connectionWrappedMediaPage(conn pageConnection) (Page[*Post], error) {
	var raws []json.RawMessage
	for _, e := range conn.Edges {
		var edge struct {
			Node *struct {
				Media json.RawMessage "json:\"media\""
			} "json:\"node\""
		}
		if err := json.Unmarshal(e, &edge); err != nil || edge.Node == nil || len(edge.Node.Media) == 0 || string(edge.Node.Media) == "null" {
			continue
		}
		raws = append(raws, edge.Node.Media)
	}
	page, err := parsePostList(raws, "", false)
	if err != nil {
		return Page[*Post]{}, err
	}
	page.NextCursor, page.HasMore = conn.cursor()
	return page, nil
}

func parsePostList(raws []json.RawMessage, cursor string, more bool) (Page[*Post], error) {
	out := make([]*Post, 0, len(raws))
	for _, r := range raws {
		p, err := parsePost(r)
		if err != nil {
			return Page[*Post]{}, err
		}
		out = append(out, p)
	}
	return Page[*Post]{Items: out, NextCursor: cursor, HasMore: more}, nil
}

func parsePost(raw json.RawMessage) (*Post, error) {
	var aux struct {
		ID          json.RawMessage `json:"id"`
		PK          json.RawMessage `json:"pk"`
		PKID        json.RawMessage `json:"pk_id"`
		Code        string          `json:"code"`
		MediaType   int             `json:"media_type"`
		ProductType string          `json:"product_type"`
		TakenAt     int64           `json:"taken_at"`

		Caption *struct {
			Text   string          `json:"text"`
			UserID json.RawMessage `json:"user_id"`
		} `json:"caption"`

		User json.RawMessage `json:"user"`

		LikeCount      any `json:"like_count"`
		CommentCount   any `json:"comment_count"`
		ViewCount      any `json:"view_count"`
		PlayCount      any `json:"play_count"`
		IGTVViewCount  any `json:"igtv_view_count"`
		ReshareCount   any `json:"reshare_count"`
		SaveCount      any `json:"save_count"`
		OriginalWidth  any `json:"original_width"`
		OriginalHeight any `json:"original_height"`
		VideoDuration  any `json:"video_duration"`

		HasLiked             bool   `json:"has_liked"`
		OrganicTrackingToken string `json:"organic_tracking_token"`
		IsPinned             bool   `json:"is_pinned"`
		IsPaidPartner        bool   `json:"is_paid_partnership"`

		ImageVersions2 *struct {
			Candidates []ImageVersion `json:"candidates"`
		} `json:"image_versions2"`
		VideoVersions []VideoVersion `json:"video_versions"`

		CarouselMedia []json.RawMessage `json:"carousel_media"`

		Location json.RawMessage `json:"location"`

		ClipsMetadata json.RawMessage `json:"clips_metadata"`
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse post: %v", ErrUnexpectedResponse, err)
	}

	id := stringifyID(aux.ID)
	pk := stringifyID(aux.PKID, aux.PK)
	if pk == "" && id != "" {
		if idx := strings.IndexByte(id, '_'); idx > 0 {
			pk = id[:idx]
		} else {
			pk = id
		}
	}

	p := &Post{
		ID:                   id,
		PK:                   pk,
		Code:                 aux.Code,
		MediaType:            MediaType(aux.MediaType),
		ProductType:          aux.ProductType,
		TakenAt:              aux.TakenAt,
		LikeCount:            anyToInt(aux.LikeCount),
		CommentCount:         anyToInt(aux.CommentCount),
		ViewCount:            anyToInt(aux.ViewCount),
		PlayCount:            anyToInt(aux.PlayCount),
		IGTVViewCount:        anyToInt(aux.IGTVViewCount),
		ReshareCount:         anyToInt(aux.ReshareCount),
		SaveCount:            anyToInt(aux.SaveCount),
		OriginalWidth:        anyToInt(aux.OriginalWidth),
		OriginalHeight:       anyToInt(aux.OriginalHeight),
		VideoDurationS:       anyToFloat(aux.VideoDuration),
		HasLiked:             aux.HasLiked,
		OrganicTrackingToken: aux.OrganicTrackingToken,
		IsPinned:             aux.IsPinned,
		IsPaidPartner:        aux.IsPaidPartner,
		Raw:                  raw,
	}
	if aux.Caption != nil {
		p.Caption = aux.Caption.Text
		p.CaptionUserID = stringifyID(aux.Caption.UserID)
	}
	if aux.ImageVersions2 != nil {
		p.ImageVersions = aux.ImageVersions2.Candidates
	}
	p.VideoVersions = aux.VideoVersions

	if len(aux.User) > 0 && string(aux.User) != "null" {
		if u, err := parseUser(aux.User); err == nil {
			p.Owner = u
		}
	}
	if len(aux.Location) > 0 && string(aux.Location) != "null" {
		var loc Location
		if err := json.Unmarshal(aux.Location, &loc); err == nil {
			loc.Raw = aux.Location
			p.Location = &loc
		}
	}
	if len(aux.ClipsMetadata) > 0 && string(aux.ClipsMetadata) != "null" {
		var cm ClipsMetadata
		if err := json.Unmarshal(aux.ClipsMetadata, &cm); err == nil {
			p.ClipsMetadata = &cm
		}
	}
	for _, child := range aux.CarouselMedia {
		cp, err := parsePost(child)
		if err != nil {
			continue
		}
		p.CarouselMedia = append(p.CarouselMedia, cp)
	}

	if p.Code != "" {
		path := "p"
		if p.ProductType == "clips" {
			path = "reel"
		}
		p.PermalinkURL = baseURL + "/" + path + "/" + p.Code + "/"
	}
	if p.Caption != "" {
		p.Hashtags = extractTokens(p.Caption, '#')
		p.Mentions = extractTokens(p.Caption, '@')
	}
	return p, nil
}

func anyToFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(t, 64)
		return f
	}
	return 0
}

func extractTokens(text string, prefix byte) []string {
	if !strings.ContainsRune(text, rune(prefix)) {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for i := 0; i < len(text); i++ {
		if text[i] != prefix {
			continue
		}
		j := i + 1
		for j < len(text) && isTokenChar(text[j]) {
			j++
		}
		if j == i+1 {
			continue
		}
		tok := strings.ToLower(text[i+1 : j])
		if _, ok := seen[tok]; ok {
			continue
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
		i = j - 1
	}
	return out
}

func isTokenChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z':
		return true
	case b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return true
	case b == '_' || b == '.':
		return true
	}
	return false
}
