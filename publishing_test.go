package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func photoSource(raw []byte) UploadSource {
	return UploadSource{
		Reader: bytes.NewReader(raw), Filename: "burner.jpg", MIMEType: "image/jpeg",
		Size: int64(len(raw)), Width: 1080, Height: 1350,
	}
}

func videoSource(raw []byte) UploadSource {
	return UploadSource{
		Reader: bytes.NewReader(raw), Filename: "burner.mp4", MIMEType: "video/mp4",
		Size: int64(len(raw)), Width: 1080, Height: 1920, Duration: 3 * time.Second,
	}
}

func webPublishHandler(t *testing.T, requests *int) func(recordedRequest) (int, string) {
	return func(rec recordedRequest) (int, string) {
		*requests++
		if rec.header.Get("X-FB-LSD") != "" && !strings.HasSuffix(rec.path, "configure_to_clips/") {
			t.Errorf("%s carried the x-fb-lsd header", rec.path)
		}
		switch {
		case strings.HasPrefix(rec.path, "/rupload_igphoto/"):
			return 200, `{"status":"ok"}`
		case strings.HasPrefix(rec.path, "/rupload_igvideo/"):
			return 200, `{"status":"ok"}`
		case strings.HasPrefix(rec.path, "/api/v1/media/configure"):
			return 200, `{"status":"ok","media":{"pk":"999","code":"BURNER"}}`
		case strings.HasSuffix(rec.path, "/delete/"):
			return 200, `{"status":"ok"}`
		}
		return 404, `{}`
	}
}

func TestPublishPhotoUploadsThenConfiguresOnWebRoutes(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: webPublishHandler(t, &requests)}
	client := seededClient(t, transport)
	result, err := client.PublishPhoto(context.Background(), PublishPhotoInput{
		Media: photoSource([]byte("photo-bytes")), Caption: "hello",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.MediaID != "999" || result.Code != "BURNER" || result.Kind != PublishedMediaPhoto || result.UploadID == "" {
		t.Fatalf("result = %#v", result)
	}
	reqs := transport.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want upload and configure", len(reqs))
	}
	upload := reqs[0]
	if !strings.HasPrefix(upload.path, "/rupload_igphoto/fb_uploader_"+result.UploadID) {
		t.Fatalf("upload path = %q", upload.path)
	}
	if upload.body != "photo-bytes" || upload.header.Get("Content-Type") != "image/jpeg" || upload.header.Get("X-Entity-Length") != "11" {
		t.Fatalf("upload body/type/length = %q %q %q", upload.body, upload.header.Get("Content-Type"), upload.header.Get("X-Entity-Length"))
	}
	var params struct {
		ShareType  string `json:"share_type"`
		MediaType  int    `json:"media_type"`
		UploadID   string `json:"upload_id"`
		Width      int    `json:"upload_media_width"`
		Height     int    `json:"upload_media_height"`
		Provenance string `json:"provenance_metadata"`
	}
	if err := json.Unmarshal([]byte(upload.header.Get("X-Instagram-Rupload-Params")), &params); err != nil {
		t.Fatal(err)
	}
	if params.ShareType != "feed" || params.MediaType != 1 || params.UploadID != result.UploadID || params.Width != 1080 || params.Height != 1350 || params.Provenance != webProvenance {
		t.Fatalf("rupload params = %#v", params)
	}
	configure := reqs[1]
	if configure.path != "/api/v1/media/configure/" {
		t.Fatalf("configure path = %q", configure.path)
	}
	if configure.form.Get("jazoest") == "" || configure.form.Get("fb_dtsg") != testDTSG || configure.form.Get("lsd") != "" || len(configure.form) != 12 {
		t.Fatalf("configure form = %v, want the publish fields plus jazoest and fb_dtsg only", configure.form)
	}
	if configure.form.Get("upload_id") != result.UploadID || configure.form.Get("caption") != "hello" || configure.form.Get("source_type") != "library" || configure.form.Get("media_share_flow") != "creation_flow" {
		t.Fatalf("configure fields = %v", configure.form)
	}
}

func TestPublishReelUploadsVideoCoverThenConfiguresClips(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: webPublishHandler(t, &requests)}
	client := seededClient(t, transport)
	result, err := client.PublishReel(context.Background(), PublishReelInput{
		Media: videoSource([]byte("video-bytes")), Thumbnail: photoSource([]byte("cover-bytes")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != PublishedMediaReel || result.MediaID != "999" {
		t.Fatalf("result = %#v", result)
	}
	reqs := transport.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	video := reqs[0]
	if !strings.HasPrefix(video.path, "/rupload_igvideo/") || video.body != "video-bytes" || video.header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("video upload = %q %q %q", video.path, video.body, video.header.Get("Content-Type"))
	}
	var params struct {
		IsClips    string         `json:"is_clips_video"`
		MediaType  int            `json:"media_type"`
		DurationMS int64          `json:"upload_media_duration_ms"`
		Edit       map[string]any `json:"video_edit_params"`
	}
	if err := json.Unmarshal([]byte(video.header.Get("X-Instagram-Rupload-Params")), &params); err != nil {
		t.Fatal(err)
	}
	if params.IsClips != "1" || params.MediaType != 2 || params.DurationMS != 3000 || params.Edit["trim_end"] != float64(3) {
		t.Fatalf("video rupload params = %#v", params)
	}
	cover := reqs[1]
	if !strings.HasPrefix(cover.path, "/rupload_igphoto/") || cover.body != "cover-bytes" {
		t.Fatalf("cover upload = %q %q", cover.path, cover.body)
	}
	configure := reqs[2]
	if configure.path != "/api/v1/media/configure_to_clips/" || configure.form.Get("upload_id") != result.UploadID {
		t.Fatalf("configure = %q %q", configure.path, configure.form.Get("upload_id"))
	}
	signed := configure.form.Get("signed_body")
	if !strings.HasPrefix(signed, "SIGNATURE.") || !strings.Contains(signed, `"upload_id":"`+result.UploadID+`"`) || !strings.Contains(signed, `"source_type":"library"`) {
		t.Fatalf("signed_body = %q", signed)
	}
	if configure.form.Get("lsd") != testLSD || configure.header.Get("X-FB-LSD") != testLSD {
		t.Fatal("reel configure must carry the page tokens and the x-fb-lsd header")
	}
}

func TestPublishReelResolvesMediaWhenConfigureAnswersEmpty(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch {
		case strings.HasPrefix(rec.path, "/rupload_"):
			return 200, `{"status":"ok"}`
		case rec.path == "/api/v1/media/configure_to_clips/":
			return 200, "for (;;);{\"__ar\":1,\"error\":1357001}"
		case rec.path == "/api/graphql":
			if rec.form.Get("fb_api_req_friendly_name") == opProfilePageContent.FriendlyName {
				return 200, `{"data":{"user":{"pk":"123","username":"self"}}}`
			}
			return 200, `{"data":{"xdt_api__v1__feed__user_timeline_graphql_connection":{"edges":[{"node":{"pk":"777","code":"REEL","media_type":2,"taken_at":` + strconv.FormatInt(time.Now().Unix(), 10) + `,"caption":{"text":"clip"}}}],"page_info":{"end_cursor":null,"has_next_page":false}}}}`
		}
		return 404, `{}`
	}}
	client := seededClient(t, transport)
	result, err := client.PublishReel(context.Background(), PublishReelInput{
		Media: videoSource([]byte("v")), Thumbnail: photoSource([]byte("c")), Caption: "clip",
	})
	if err != nil || result.MediaID != "777" || result.Code != "REEL" {
		t.Fatalf("result = %#v, %v", result, err)
	}
}

func TestPublishReelReportsUnconfirmedMedia(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch {
		case strings.HasPrefix(rec.path, "/rupload_"):
			return 200, `{"status":"ok"}`
		case rec.path == "/api/v1/media/configure_to_clips/":
			return 200, ""
		case rec.path == "/api/graphql":
			if rec.form.Get("fb_api_req_friendly_name") == opProfilePageContent.FriendlyName {
				return 200, `{"data":{"user":{"pk":"123","username":"self"}}}`
			}
			return 200, `{"data":{"xdt_api__v1__feed__user_timeline_graphql_connection":{"clips_connection":{"edges":[],"page_info":{"end_cursor":null,"has_next_page":false}}}}`
		}
		return 404, `{}`
	}}
	client := seededClient(t, transport)
	_, err := client.PublishReel(context.Background(), PublishReelInput{
		Media: videoSource([]byte("v")), Thumbnail: photoSource([]byte("c")), Caption: "clip",
	})
	if !errors.Is(err, ErrPartialUpload) {
		t.Fatalf("error = %v, want ErrPartialUpload", err)
	}
}

func TestPublishStoryUploadsPhotoAndConfiguresStory(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: webPublishHandler(t, &requests)}
	client := seededClient(t, transport)
	result, err := client.PublishStory(context.Background(), PublishStoryInput{Media: photoSource([]byte("story-bytes"))})
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != PublishedMediaStory || result.MediaID != "999" {
		t.Fatalf("result = %#v", result)
	}
	reqs := transport.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	var params struct {
		ShareType string `json:"share_type"`
	}
	if err := json.Unmarshal([]byte(reqs[0].header.Get("X-Instagram-Rupload-Params")), &params); err != nil || params.ShareType != "story" {
		t.Fatalf("story rupload params = %s", reqs[0].header.Get("X-Instagram-Rupload-Params"))
	}
	if reqs[1].path != "/api/v1/media/configure_to_story/" || reqs[1].form.Get("upload_id") != result.UploadID {
		t.Fatalf("story configure = %q", reqs[1].path)
	}
}

func TestPublishingRejectsOversizeAndMismatchedStreamsBeforeHTTP(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: webPublishHandler(t, &requests)}
	client := seededClient(t, transport, WithPublishingLimits(4, 8))
	source := photoSource([]byte("12345"))
	_, err := client.PublishPhoto(context.Background(), PublishPhotoInput{Media: source})
	if !errors.Is(err, ErrUploadTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	source = photoSource([]byte("123"))
	source.Size = 4
	_, err = client.PublishPhoto(context.Background(), PublishPhotoInput{Media: source})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatch error = %v", err)
	}
	_, err = client.PublishStory(context.Background(), PublishStoryInput{Media: videoSource([]byte("v"))})
	if !errors.Is(err, ErrInvalidPublishInput) {
		t.Fatalf("video story error = %v", err)
	}
	if requests != 0 {
		t.Fatalf("invalid uploads made %d requests", requests)
	}
}

func TestPublishingClassifiesFeedbackFromConfigure(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if strings.HasPrefix(rec.path, "/api/v1/media/configure") {
			return 200, `{"status":"fail","message":"feedback_required"}`
		}
		return 200, `{"status":"ok"}`
	}}
	client := seededClient(t, transport, WithRateLimitCooldown(time.Millisecond, time.Minute))
	_, err := client.PublishPhoto(context.Background(), PublishPhotoInput{Media: photoSource([]byte("photo"))})
	for _, want := range []error{ErrFeedbackRequired, ErrWriteSoftBlock, ErrPartialUpload} {
		if !errors.Is(err, want) {
			t.Fatalf("error = %v, want errors.Is(%v)", err, want)
		}
	}
	var publishErr *PublishError
	if !errors.As(err, &publishErr) || publishErr.Stage != "photo_configure" || publishErr.UploadID == "" {
		t.Fatalf("publish error = %#v", err)
	}
	if !client.RateLimit().CooldownWriteUntil.After(time.Now()) {
		t.Fatal("feedback did not apply write cooldown")
	}
}

func TestDeleteMediaPostsExactIDOnWebRoute(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: webPublishHandler(t, &requests)}
	client := seededClient(t, transport)
	for _, kind := range []PublishedMediaKind{PublishedMediaPhoto, PublishedMediaReel, PublishedMediaStory} {
		if err := client.DeleteMedia(context.Background(), "999", kind); err != nil {
			t.Fatal(err)
		}
	}
	reqs := transport.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for _, req := range reqs {
		if req.path != "/api/v1/web/create/999_123/delete/" || req.form.Get("lsd") != testLSD || req.form.Get("fb_dtsg") != testDTSG {
			t.Fatalf("delete request = %q %v", req.path, req.form)
		}
	}
	if err := client.DeleteMedia(context.Background(), "../all", PublishedMediaPhoto); !errors.Is(err, ErrInvalidPublishInput) {
		t.Fatalf("unsafe media ID error = %v", err)
	}
	if err := client.DeleteMedia(context.Background(), "999", "unknown"); !errors.Is(err, ErrInvalidPublishInput) {
		t.Fatalf("unknown kind error = %v", err)
	}
	if len(transport.requests()) != 3 {
		t.Fatal("invalid delete made an HTTP request")
	}
}

func TestWebRESTFormsEncodeSpacesLikeTheBrowser(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if strings.HasPrefix(rec.path, "/rupload_") {
			return 200, `{"status":"ok"}`
		}
		if !strings.Contains(rec.body, "caption=a%20b") || strings.Contains(rec.body, "a+b") {
			t.Errorf("form body = %q, want %%20 for spaces", rec.body)
		}
		return 200, `{"status":"ok","media":{"pk":"999","code":"B"}}`
	}}
	client := seededClient(t, transport)
	if _, err := client.PublishPhoto(context.Background(), PublishPhotoInput{Media: photoSource([]byte("p")), Caption: "a b"}); err != nil {
		t.Fatal(err)
	}
}

func TestEditCaptionSendsCaptionAsJSON(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.path != "/api/v1/media/999/edit_media/" {
			t.Errorf("path = %q", rec.path)
		}
		return 200, `{"media":{"id":"999_1"}}`
	}}
	client := seededClient(t, transport)
	if err := client.EditCaption(context.Background(), "999", "new caption"); err != nil {
		t.Fatal(err)
	}
	req := transport.requests()[0]
	if req.header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q, want application/json", req.header.Get("Content-Type"))
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(req.body), &payload); err != nil {
		t.Fatalf("payload = %q: %v", req.body, err)
	}
	if payload["caption_text"] != "new caption" || payload["jazoest"] == "" || payload["fb_dtsg"] != testDTSG {
		t.Fatalf("payload = %v", payload)
	}
	if err := client.EditCaption(context.Background(), "../x", "c"); !errors.Is(err, ErrInvalidPublishInput) {
		t.Fatalf("unsafe id error = %v", err)
	}
	if len(transport.requests()) != 1 {
		t.Fatal("invalid id made a request")
	}
}
