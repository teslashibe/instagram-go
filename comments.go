package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
)

func (c *Client) GetComments(mediaPK string) *Iterator[*Comment] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Comment], error) {
		vars := mergeVarsList(map[string]any{
			"after":    nullableString(cursor),
			"before":   nil,
			"first":    12,
			"last":     nil,
			"media_id": mediaPK,
		}, commentVars())
		var resp struct {
			Media *struct {
				Comments pageConnection "json:\"comments_connection\""
			} "json:\"comments_media\""
		}
		if err := c.graphQL(ctx, opPostComments, vars, &resp, false, routeExplore); err != nil {
			return Page[*Comment]{}, err
		}
		if resp.Media == nil {
			return Page[*Comment]{}, nil
		}
		return connectionCommentPage(resp.Media.Comments)
	})
}

func commentVars() []map[string]any {
	return []map[string]any{
		pv("PolarisIsMobileWeb", false),
		pv("PolarisLikedByAuthorBadgeEnabled", true),
		pv("PolarisIsLoggedIn", true),
		pv("PolarisThreadsStyleCommentsEnabled", false),
		pv("PolarisPinnedCommentsEnabled", true),
	}
}

func (c *Client) GetCommentReplies(mediaPK, parentID string) *Iterator[*Comment] {
	return newIterator(func(ctx context.Context, cursor string) (Page[*Comment], error) {
		vars := mergeVarsList(map[string]any{
			"after":             nullableString(cursor),
			"before":            nil,
			"parent_comment_id": parentID,
			"first":             12,
			"last":              nil,
			"with_story_ring":   false,
		}, commentVars())
		var resp struct {
			Comment *struct {
				Children pageConnection "json:\"child_comments_connection\""
			} "json:\"fetch__XIGComment\""
		}
		if err := c.graphQL(ctx, opPostChildComments, vars, &resp, false, routeExplore); err != nil {
			return Page[*Comment]{}, err
		}
		if resp.Comment == nil {
			return Page[*Comment]{}, nil
		}
		return connectionCommentPage(resp.Comment.Children)
	})
}

func (c *Client) GetLikers(ctx context.Context, mediaPK string) ([]*User, error) {
	if mediaPK == "" {
		return nil, fmt.Errorf("instagram: GetLikers: mediaPK required")
	}
	var resp struct {
		Media *struct {
			Likers struct {
				Edges []struct {
					Node json.RawMessage "json:\"node\""
				} "json:\"edges\""
			} "json:\"likers_connection\""
		} "json:\"fetch__XDTMediaDict\""
	}
	if err := c.graphQL(ctx, opPostLikedBy, map[string]any{"media_id": mediaPK, "show_story_rings": false}, &resp, false, routeExplore); err != nil {
		return nil, err
	}
	out := make([]*User, 0)
	if resp.Media == nil {
		return out, nil
	}
	for _, e := range resp.Media.Likers.Edges {
		if u, err := parseUser(e.Node); err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func (c *Client) GetCommentLikers(ctx context.Context, mediaPK, commentID string) ([]*User, error) {
	if commentID == "" {
		return nil, fmt.Errorf("instagram: GetCommentLikers: commentID required")
	}
	var resp struct {
		Comment *struct {
			Likers struct {
				Edges []struct {
					Node json.RawMessage "json:\"node\""
				} "json:\"edges\""
			} "json:\"likers\""
		} "json:\"fetch__XIGComment\""
	}
	if err := c.graphQL(ctx, opCommentLikers, map[string]any{"after": nil, "comment_id": commentID, "first": 48}, &resp, false, routeExplore); err != nil {
		return nil, err
	}
	out := make([]*User, 0)
	if resp.Comment == nil {
		return out, nil
	}
	for _, e := range resp.Comment.Likers.Edges {
		if u, err := parseUser(e.Node); err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func (c *Client) PostComment(ctx context.Context, mediaPK, text string) (*Comment, error) {
	if mediaPK == "" || text == "" {
		return nil, fmt.Errorf("instagram: PostComment: mediaPK and text required")
	}
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	var resp struct {
		Create *struct {
			Comment json.RawMessage "json:\"comment\""
		} "json:\"xig_comment_create\""
	}
	if err := c.graphQL(ctx, mutPostComment, map[string]any{
		"data":             map[string]any{"comment_text": text, "media_id": mediaPK},
		"root_connections": []string{"client:POLARIS_" + mediaPK + ":__PolarisPostComments__comments_connection_connection(input:{\"sort_order\":\"popular\"})"},
	}, &resp, true, routeExplore); err != nil {
		return nil, err
	}
	if resp.Create == nil || len(resp.Create.Comment) == 0 || string(resp.Create.Comment) == "null" {
		return nil, fmt.Errorf("%w: comment endpoint returned no comment body", ErrUnexpectedResponse)
	}
	return parseComment(resp.Create.Comment)
}

func (c *Client) LikeComment(ctx context.Context, commentID string) error {
	return c.commentLikeMutation(ctx, commentID)
}

func (c *Client) UnlikeComment(ctx context.Context, commentID string) error {
	return c.commentLikeMutation(ctx, commentID)
}

func (c *Client) commentLikeMutation(ctx context.Context, commentID string) error {
	if commentID == "" {
		return fmt.Errorf("instagram: comment like: commentID required")
	}
	mutID, err := c.nextMutationID()
	if err != nil {
		return err
	}
	return c.graphQL(ctx, mutCommentLike, map[string]any{
		"input": map[string]any{"actor_id": c.actorID(), "client_mutation_id": strconv.FormatInt(mutID, 10), "comment_id": commentID},
	}, nil, true, routeExplore)
}

func (c *Client) DeleteComment(ctx context.Context, mediaPK, commentID string) error {
	if mediaPK == "" || commentID == "" {
		return fmt.Errorf("instagram: DeleteComment: mediaPK and commentID required")
	}
	mutID, err := c.nextMutationID()
	if err != nil {
		return err
	}
	return c.graphQL(ctx, mutDeleteComment, map[string]any{
		"input": map[string]any{"actor_id": c.actorID(), "client_mutation_id": strconv.FormatInt(mutID, 10), "comment_id": commentID, "media_id": mediaPK},
	}, nil, true, routeExplore)
}

func (c *Client) LikePost(ctx context.Context, mediaPK string) error {
	token, err := c.mediaTrackingToken(ctx, mediaPK)
	if err != nil {
		return err
	}
	return c.mediaWrite(ctx, mutLike, mediaPK, map[string]any{"container_module": "single_post", "tracking_token": token}, map[string]any{"include_hidden_likes_string_variant": true})
}

func (c *Client) UnlikePost(ctx context.Context, mediaPK string) error {
	token, err := c.mediaTrackingToken(ctx, mediaPK)
	if err != nil {
		return err
	}
	return c.mediaWrite(ctx, mutUnlike, mediaPK, map[string]any{"tracking_token": token}, map[string]any{"include_hidden_likes_string_variant": true})
}

func (c *Client) mediaTrackingToken(ctx context.Context, mediaPK string) (any, error) {
	code, err := mediaIDToShortcode(mediaPK)
	if err != nil {
		return nil, nil
	}
	p, err := c.GetPost(ctx, code)
	if err != nil {
		return nil, nil
	}
	if p.OrganicTrackingToken == "" {
		return nil, nil
	}
	return p.OrganicTrackingToken, nil
}

func (c *Client) SavePost(ctx context.Context, mediaPK string) error {
	return c.mediaWrite(ctx, mutSave, mediaPK, map[string]any{
		"container_module":   "single_post",
		"inventory_source":   nil,
		"logging_info_token": nil,
		"nav_chain":          "PolarisDesktopPostRoot:postPage:1:via_cold_start",
	})
}

func (c *Client) UnsavePost(ctx context.Context, mediaPK string) error {
	return c.mediaWrite(ctx, mutUnsave, mediaPK, nil)
}

func (c *Client) mediaWrite(ctx context.Context, op graphqlOperation, mediaPK string, extra map[string]any, extraVars ...map[string]any) error {
	if mediaPK == "" {
		return fmt.Errorf("instagram: %s: mediaPK required", op.FriendlyName)
	}
	mutID, err := c.nextMutationID()
	if err != nil {
		return err
	}
	input := map[string]any{"actor_id": c.actorID(), "client_mutation_id": strconv.FormatInt(mutID, 10), "media_id": mediaPK}
	for k, v := range extra {
		input[k] = v
	}
	vars := map[string]any{"input": input}
	for _, m := range extraVars {
		for k, v := range m {
			vars[k] = v
		}
	}
	return c.graphQL(ctx, op, vars, nil, true, routeExplore)
}

func (c *Client) nextMutationID() (int64, error) {
	if err := c.bootstrapWebSession(context.Background()); err != nil {
		return 0, err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return 0, fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	_, mutID := w.nextRequest(true)
	return mutID, nil
}

func (c *Client) actorID() string {
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return ""
	}
	return w.actorID
}

func connectionCommentPage(conn pageConnection) (Page[*Comment], error) {
	out := make([]*Comment, 0, len(conn.Edges))
	for _, e := range conn.Edges {
		var edge struct {
			Node json.RawMessage "json:\"node\""
		}
		if err := json.Unmarshal(e, &edge); err != nil || len(edge.Node) == 0 || string(edge.Node) == "null" {
			continue
		}
		cm, err := parseComment(edge.Node)
		if err != nil {
			continue
		}
		out = append(out, cm)
	}
	page := Page[*Comment]{Items: out}
	page.NextCursor, page.HasMore = conn.cursor()
	return page, nil
}

func parseCommentList(raws []json.RawMessage) ([]*Comment, error) {
	out := make([]*Comment, 0, len(raws))
	for _, r := range raws {
		c, err := parseComment(r)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func parseComment(raw json.RawMessage) (*Comment, error) {
	var aux struct {
		PK              any               "json:\"pk\""
		ID              any               "json:\"id\""
		UserID          any               "json:\"user_id\""
		User            json.RawMessage   "json:\"user\""
		Text            string            "json:\"text\""
		CreatedAt       int64             "json:\"created_at\""
		LikeCount       any               "json:\"comment_like_count\""
		HasLiked        bool              "json:\"has_liked_comment\""
		ChildCount      any               "json:\"child_comment_count\""
		ParentCommentID any               "json:\"parent_comment_id\""
		ChildComments   []json.RawMessage "json:\"preview_child_comments\""
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse comment: %v", ErrUnexpectedResponse, err)
	}
	c := &Comment{
		ID:                stringifyID(aux.PK, aux.ID),
		UserID:            stringifyID(aux.UserID),
		Text:              aux.Text,
		CreatedAt:         aux.CreatedAt,
		LikeCount:         anyToInt(aux.LikeCount),
		HasLikedComment:   aux.HasLiked,
		ChildCommentCount: anyToInt(aux.ChildCount),
		ParentCommentID:   stringifyID(aux.ParentCommentID),
		Raw:               raw,
	}
	if len(aux.User) > 0 && string(aux.User) != "null" {
		if u, err := parseUser(aux.User); err == nil {
			c.User = u
			if c.UserID == "" {
				c.UserID = u.ID
			}
		}
	}
	for _, child := range aux.ChildComments {
		cc, err := parseComment(child)
		if err == nil {
			c.Replies = append(c.Replies, cc)
		}
	}
	return c, nil
}
