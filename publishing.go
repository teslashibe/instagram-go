package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"path/filepath"
	"strings"
	"time"
)

const PublishingCaptureVersion = "2026-12-31-web"

const publishingDraftVersion = "2026-08-01-draft-v1"

type PublishedMediaKind string

const (
	PublishedMediaPhoto PublishedMediaKind = "photo"
	PublishedMediaReel  PublishedMediaKind = "reel"
	PublishedMediaStory PublishedMediaKind = "story"
)

type UploadSource struct {
	Reader   io.Reader
	Filename string
	MIMEType string
	Size     int64
	Width    int
	Height   int
	Duration time.Duration
}

type PublishPhotoInput struct {
	Media          UploadSource
	Caption        string
	IdempotencyKey string
}

type PublishReelInput struct {
	Media          UploadSource
	Thumbnail      UploadSource
	Caption        string
	IdempotencyKey string
}

type PublishStoryInput struct {
	Media          UploadSource
	Thumbnail      *UploadSource
	Caption        string
	IdempotencyKey string
}

type PublishResult struct {
	MediaID  string             `json:"media_id"`
	Code     string             `json:"code,omitempty"`
	UploadID string             `json:"upload_id"`
	ClientID string             `json:"client_id"`
	Kind     PublishedMediaKind `json:"kind"`
}

type PublishError struct {
	Stage      string
	UploadID   string
	ClientID   string
	Partial    bool
	Underlying error
}

func (e *PublishError) Error() string {
	if e == nil {
		return "instagram: publish failed"
	}
	return fmt.Sprintf("instagram: publish stage %s failed (upload_id=%s client_id=%s): %v",
		e.Stage, e.UploadID, e.ClientID, e.Underlying)
}

func (e *PublishError) Unwrap() []error {
	if e == nil {
		return nil
	}
	out := []error{e.Underlying}
	if e.Partial {
		out = append(out, ErrPartialUpload)
	}
	return out
}

type preparedUpload struct {
	bytes      []byte
	filename   string
	mimeType   string
	width      int
	height     int
	durationMS int64
	uploadID   string
	clientID   string
}

func (c *Client) PublishPhoto(ctx context.Context, in PublishPhotoInput) (*PublishResult, error) {
	if err := c.ensurePublishingCapture(); err != nil {
		return nil, err
	}
	return c.publishWebPhoto(ctx, in.Media, in.Caption)
}

func (c *Client) PublishReel(ctx context.Context, in PublishReelInput) (*PublishResult, error) {
	if err := c.ensurePublishingCapture(); err != nil {
		return nil, err
	}
	return c.publishWebReel(ctx, in.Media, in.Thumbnail, in.Caption)
}

func (c *Client) PublishStory(ctx context.Context, in PublishStoryInput) (*PublishResult, error) {
	if err := c.ensurePublishingCapture(); err != nil {
		return nil, err
	}
	return c.publishWebStory(ctx, in.Media, in.Caption)
}

func (c *Client) DeleteMedia(ctx context.Context, mediaID string, kind PublishedMediaKind) error {
	if err := c.ensurePublishingCapture(); err != nil {
		return err
	}
	if _, err := deleteMediaType(kind); err != nil {
		return err
	}
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" || strings.Trim(mediaID, "0123456789") != "" {
		return fmt.Errorf("%w: numeric media_id required", ErrInvalidPublishInput)
	}
	return c.deleteWebMedia(ctx, mediaID)
}

func deleteMediaType(kind PublishedMediaKind) (string, error) {
	switch kind {
	case PublishedMediaPhoto:
		return "PHOTO", nil
	case PublishedMediaReel:
		return "VIDEO", nil
	case PublishedMediaStory:
		return "STORY", nil
	default:
		return "", fmt.Errorf("%w: unknown published media kind %q", ErrInvalidPublishInput, kind)
	}
}

func (c *Client) ensurePublishingCapture() error {
	if PublishingCaptureVersion != "" || c.allowUnverifiedPublishing {
		return nil
	}
	return fmt.Errorf("%w: commit a reviewed date-stamped burner capture before enabling mutations",
		ErrPublishingCaptureRequired)
}

func publishingProtocolVersion() string {
	if PublishingCaptureVersion != "" {
		return PublishingCaptureVersion
	}
	return publishingDraftVersion
}

func validateSourceMetadata(source UploadSource, video bool) error {
	if source.Reader == nil {
		return errors.New("media reader required")
	}
	if strings.TrimSpace(source.Filename) == "" || filepath.Base(source.Filename) != source.Filename {
		return errors.New("filename must be a basename")
	}
	if source.Size <= 0 {
		return errors.New("exact positive byte size required")
	}
	if source.Width <= 0 || source.Height <= 0 {
		return errors.New("positive width and height required")
	}
	got := normalizedMIME(source.MIMEType)
	if video {
		if got != "video/mp4" {
			return fmt.Errorf("video MIME type must be video/mp4, got %q", got)
		}
		if source.Duration <= 0 {
			return errors.New("positive video duration required")
		}
		return nil
	}
	if got != "image/jpeg" {
		return fmt.Errorf("photo MIME type must be image/jpeg, got %q", got)
	}
	if source.Duration != 0 {
		return errors.New("photo duration must be zero")
	}
	return nil
}

func normalizedMIME(value string) string {
	parsed, _, err := mime.ParseMediaType(strings.TrimSpace(value))
	if err != nil {
		return strings.ToLower(strings.TrimSpace(value))
	}
	return strings.ToLower(parsed)
}

func readBoundedUpload(reader io.Reader, declared, limit int64) ([]byte, error) {
	if declared > limit {
		return nil, fmt.Errorf("%w: declared %d bytes exceeds %d-byte limit", ErrUploadTooLarge, declared, limit)
	}
	raw, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read media: %w", err)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: stream exceeds %d-byte limit", ErrUploadTooLarge, limit)
	}
	if int64(len(raw)) != declared {
		return nil, fmt.Errorf("%w: declared media size %d does not match stream size %d",
			ErrInvalidPublishInput, declared, len(raw))
	}
	return raw, nil
}

func publishStageError(stage string, media preparedUpload, partial bool, err error) error {
	return &PublishError{
		Stage: stage, UploadID: media.uploadID, ClientID: media.clientID, Partial: partial, Underlying: err,
	}
}

func uploadFailureMayBePartial(err error) bool {
	return !errors.Is(err, ErrChallengeRequired) &&
		!errors.Is(err, ErrFeedbackRequired) &&
		!errors.Is(err, ErrWriteSoftBlock) &&
		!errors.Is(err, ErrRateLimited) &&
		!errors.Is(err, ErrInvalidAuth) &&
		!errors.Is(err, ErrSessionExpired) &&
		!errors.Is(err, ErrCSRF)
}
