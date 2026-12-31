package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const webProvenance = "{\"origin\":[\"EXTERNAL\"]}"

func (c *Client) newUploadID() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}

func (c *Client) webUpload(ctx context.Context, kind, uploadID string, body []byte, params map[string]any, contentType, entityType string) error {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	raw, _ := json.Marshal(params)
	extra := map[string]string{
		"X-Entity-Length":            strconv.Itoa(len(body)),
		"X-Entity-Name":              "fb_uploader_" + uploadID,
		"X-Instagram-Ajax":           w.revision,
		"X-Instagram-Rupload-Params": string(raw),
		"Offset":                     "0",
		"Content-Type":               contentType,
	}
	if entityType != "" {
		extra["X-Entity-Type"] = entityType
	}
	_, _, err := c.doRaw(ctx, http.MethodPost, "/rupload_"+kind+"/fb_uploader_"+uploadID, nil, &requestOptions{
		IsWrite:      true,
		RawBody:      body,
		ExtraHeaders: extra,
		RouteName:    routeFeed,
	})
	return err
}

type webConfigureOptions struct {
	Signed    map[string]any
	PageForm  bool
	EmptyIsOK bool
}

func (c *Client) webConfigure(ctx context.Context, path string, fields map[string]string, opts webConfigureOptions) (*PublishResult, error) {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return nil, fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	var form url.Values
	extra := map[string]string{}
	if opts.PageForm {
		reqID, _ := w.nextRequest(true)
		form = w.baseForm(reqID, routeFeed)
		extra["X-FB-LSD"] = w.lsd
	} else {
		form = url.Values{}
		form.Set("jazoest", w.jazoest)
		form.Set("fb_dtsg", w.dtsg)
	}
	for k, v := range fields {
		form.Set(k, v)
	}
	if opts.Signed != nil {
		raw, _ := json.Marshal(opts.Signed)
		form.Set("signed_body", "SIGNATURE."+string(raw))
	}
	body, httpResp, err := c.doRaw(ctx, http.MethodPost, path, nil, &requestOptions{
		IsWrite:      true,
		FormBody:     form,
		ExtraHeaders: extra,
		WebREST:      true,
		RouteName:    routeFeed,
	})
	if err != nil {
		return nil, err
	}
	uploadID := fields["upload_id"]
	if strings.EqualFold(findJSONString(body, "status"), "fail") {
		return nil, fmt.Errorf("%w: configure: %s", ErrUnexpectedResponse, strings.TrimSpace(string(body))[:200])
	}
	var resp struct {
		Media *struct {
			PK   json.RawMessage `json:"pk"`
			Code string          `json:"code"`
		} `json:"media"`
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || (opts.EmptyIsOK && bytes.HasPrefix(trimmed, []byte("for (;;);"))) {
		if opts.EmptyIsOK {
			return &PublishResult{UploadID: uploadID, ClientID: uploadID}, nil
		}
		return nil, fmt.Errorf("%w: configure returned an empty body (HTTP %d); the post may have been published", ErrUnexpectedResponse, httpResp.StatusCode)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("%w: configure response: %v", ErrUnexpectedResponse, err)
	}
	if resp.Media == nil || len(resp.Media.PK) == 0 || string(resp.Media.PK) == "null" {
		return nil, fmt.Errorf("%w: configure response has no media", ErrUnexpectedResponse)
	}
	var mediaID string
	if json.Unmarshal(resp.Media.PK, &mediaID) != nil {
		mediaID = strings.Trim(string(resp.Media.PK), `"`)
	}
	return &PublishResult{
		MediaID:  mediaID,
		Code:     resp.Media.Code,
		UploadID: uploadID,
		ClientID: uploadID,
	}, nil
}

func (c *Client) publishWebPhoto(ctx context.Context, media UploadSource, caption string) (*PublishResult, error) {
	if err := validateSourceMetadata(media, false); err != nil {
		return nil, fmt.Errorf("%w: photo: %v", ErrInvalidPublishInput, err)
	}
	raw, err := readBoundedUpload(media.Reader, media.Size, c.maxPhotoUploadBytes)
	if err != nil {
		return nil, fmt.Errorf("instagram: photo: %w", err)
	}
	uploadID := c.newUploadID()
	params := map[string]any{
		"share_type": "feed", "media_type": 1, "upload_id": uploadID,
		"upload_media_height": media.Height, "upload_media_width": media.Width,
		"provenance_metadata": webProvenance,
	}
	mime := normalizedMIME(media.MIMEType)
	if err := c.webUpload(ctx, "igphoto", uploadID, raw, params, mime, mime); err != nil {
		return nil, publishStageError("photo_upload", preparedUpload{uploadID: uploadID}, uploadFailureMayBePartial(err), err)
	}
	fields := map[string]string{
		"archive_only": "false", "caption": caption,
		"clips_share_preview_to_feed": "1", "disable_comments": "0", "disable_oa_reuse": "false",
		"like_and_view_counts_disabled": "0", "media_share_flow": "creation_flow",
		"source_type": "library", "upload_id": uploadID, "video_subtitles_enabled": "0",
	}
	result, err := c.webConfigure(ctx, "/api/v1/media/configure/", fields, webConfigureOptions{})
	if err != nil {
		return nil, publishStageError("photo_configure", preparedUpload{uploadID: uploadID}, true, err)
	}
	result.Kind = PublishedMediaPhoto
	return result, nil
}

func (c *Client) publishWebReel(ctx context.Context, media, thumbnail UploadSource, caption string) (*PublishResult, error) {
	if err := validateSourceMetadata(media, true); err != nil {
		return nil, fmt.Errorf("%w: reel: %v", ErrInvalidPublishInput, err)
	}
	raw, err := readBoundedUpload(media.Reader, media.Size, c.maxVideoUploadBytes)
	if err != nil {
		return nil, fmt.Errorf("instagram: reel: %w", err)
	}
	thumb, err := readBoundedUpload(thumbnail.Reader, thumbnail.Size, c.maxPhotoUploadBytes)
	if err != nil {
		return nil, fmt.Errorf("instagram: reel thumbnail: %w", err)
	}
	uploadID := c.newUploadID()
	durationS := int(media.Duration.Seconds())
	params := map[string]any{
		"client-passthrough": "1", "is_clips_video": "1", "for_album": false, "is_sidecar": "0",
		"media_type": 2, "upload_id": uploadID,
		"upload_media_duration_ms": media.Duration.Milliseconds(),
		"upload_media_height":      media.Height, "upload_media_width": media.Width,
		"video_edit_params": map[string]any{
			"crop_height": media.Height, "crop_width": media.Width, "crop_x1": 0, "crop_y1": 0,
			"mute": false, "trim_end": durationS, "trim_start": 0,
		},
		"video_format": "", "video_transform": nil, "provenance_metadata": webProvenance,
	}
	if err := c.webUpload(ctx, "igvideo", uploadID, raw, params, "application/octet-stream", ""); err != nil {
		return nil, publishStageError("reel_upload", preparedUpload{uploadID: uploadID}, uploadFailureMayBePartial(err), err)
	}
	thumbParams := map[string]any{
		"media_type": 2, "upload_id": uploadID,
		"upload_media_height": media.Height, "upload_media_width": media.Width,
		"provenance_metadata": webProvenance,
	}
	if err := c.webUpload(ctx, "igphoto", uploadID, thumb, thumbParams, "image/jpeg", "image/jpeg"); err != nil {
		return nil, publishStageError("reel_thumbnail", preparedUpload{uploadID: uploadID}, true, err)
	}
	fields := map[string]string{
		"archive_only": "false", "caption": caption,
		"clips_share_preview_to_feed": "1", "disable_comments": "0", "disable_oa_reuse": "false",
		"like_and_view_counts_disabled": "0", "media_share_flow": "creation_flow",
		"source_type": "library", "upload_id": uploadID, "video_subtitles_enabled": "0",
	}
	signed := map[string]any{
		"archive_only": false, "caption": caption, "clips_share_preview_to_feed": "1",
		"cross_app_share_type": "2", "disable_comments": "0", "disable_oa_reuse": false,
		"like_and_view_counts_disabled": "0", "media_share_flow": "creation_flow",
		"source_type": "library", "upload_id": uploadID, "video_subtitles_enabled": "0",
	}
	result, err := c.webConfigure(ctx, "/api/v1/media/configure_to_clips/", fields, webConfigureOptions{Signed: signed, PageForm: true, EmptyIsOK: true})
	if err != nil {
		return nil, publishStageError("reel_configure", preparedUpload{uploadID: uploadID}, true, err)
	}
	result.Kind = PublishedMediaReel
	if result.MediaID == "" {
		resolved, err := c.resolveNewestMediaWithRetry(ctx, caption)
		if err != nil {
			return result, fmt.Errorf("%w: the reel was submitted but its media id could not be confirmed: %v", ErrPartialUpload, err)
		}
		result.MediaID, result.Code = resolved.PK, resolved.Code
	}
	return result, nil
}

func (c *Client) resolveNewestMedia(ctx context.Context, caption string) (*Post, error) {
	recent, err := c.GetPosts(c.cookies.DSUserID).WithMaxPages(1).Collect(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range recent {
		if p.Caption == caption && time.Since(time.Unix(p.TakenAt, 0)) < 30*time.Minute {
			return p, nil
		}
	}
	return nil, fmt.Errorf("%w: newest media not found", ErrUnexpectedResponse)
}

func (c *Client) resolveNewestMediaWithRetry(ctx context.Context, caption string) (*Post, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(6+rand.Intn(6)) * time.Second)
		}
		p, err := c.resolveNewestMedia(ctx, caption)
		if err == nil {
			return p, nil
		}
		if errors.Is(err, ErrRateLimited) || ctx.Err() != nil {
			return nil, err
		}
		last = err
	}
	return nil, last
}

func (c *Client) deleteWebMedia(ctx context.Context, mediaID string) error {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	reqID, _ := w.nextRequest(true)
	form := w.baseForm(reqID, routeProfile)
	path := "/api/v1/web/create/" + mediaID + "_" + c.cookies.DSUserID + "/delete/"
	_, _, err := c.doRaw(ctx, http.MethodPost, path, nil, &requestOptions{IsWrite: true, FormBody: form, WebREST: true, RouteName: routeProfile})
	return err
}

func (c *Client) publishWebStory(ctx context.Context, media UploadSource, caption string) (*PublishResult, error) {
	if err := validateSourceMetadata(media, false); err != nil {
		return nil, fmt.Errorf("%w: story: %v", ErrInvalidPublishInput, err)
	}
	raw, err := readBoundedUpload(media.Reader, media.Size, c.maxPhotoUploadBytes)
	if err != nil {
		return nil, fmt.Errorf("instagram: story: %w", err)
	}
	uploadID := c.newUploadID()
	params := map[string]any{
		"share_type": "story", "media_type": 1, "upload_id": uploadID,
		"upload_media_height": media.Height, "upload_media_width": media.Width,
		"provenance_metadata": webProvenance,
	}
	mime := normalizedMIME(media.MIMEType)
	if err := c.webUpload(ctx, "igphoto", uploadID, raw, params, mime, mime); err != nil {
		return nil, publishStageError("story_upload", preparedUpload{uploadID: uploadID}, uploadFailureMayBePartial(err), err)
	}
	fields := map[string]string{
		"upload_id": uploadID, "caption": caption, "configure_mode": "1",
		"story_media_creation_date": strconv.FormatInt(time.Now().Unix(), 10),
	}
	result, err := c.webConfigure(ctx, "/api/v1/media/configure_to_story/", fields, webConfigureOptions{})
	if err != nil {
		return nil, publishStageError("story_configure", preparedUpload{uploadID: uploadID}, true, err)
	}
	result.Kind = PublishedMediaStory
	return result, nil
}

func (c *Client) EditCaption(ctx context.Context, mediaID, caption string) error {
	if err := c.ensurePublishingCapture(); err != nil {
		return err
	}
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" || strings.Trim(mediaID, "0123456789") != "" {
		return fmt.Errorf("%w: numeric media_id required", ErrInvalidPublishInput)
	}
	if err := c.bootstrapWebSession(ctx); err != nil {
		return err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	_, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/media/"+mediaID+"/edit_media/", nil, &requestOptions{
		IsWrite: true,
		JSONBody: map[string]string{
			"caption_text":     caption,
			"coauthor_invites": "{\"added\":[],\"in\":[],\"removed\":[]}",
			"usertags":         "{\"added\":[],\"in\":[],\"removed\":[]}",
			"jazoest":          w.jazoest,
			"fb_dtsg":          w.dtsg,
		},
		WebREST:   true,
		RouteName: routeProfile,
	})
	return err
}
