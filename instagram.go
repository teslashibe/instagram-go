package instagram

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	baseURL          = "https://www.instagram.com"
	defaultAPIHost   = "https://i.instagram.com"
	defaultAppID     = "936619743392459"
	defaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36"
	defaultASBDID    = "359341"

	routeFeed                  = "comet.igweb.PolarisFeedRoute"
	routeProfile               = "comet.igweb.PolarisProfileRoute"
	routeExplore               = "comet.igweb.PolarisExploreRoute"
	defaultAPIAppID            = "567067343352427"
	defaultAPIUserAgent        = "Instagram 321.0.0.0.70 Android (33/13; 420dpi; 1080x2400; Google/google; Pixel 7; panther; panther; en_US; 502001959)"
	defaultMinGap              = 4 * time.Second
	defaultMinWriteGap         = 12 * time.Second
	defaultMaxRetries          = 3
	defaultRetryBase           = 750 * time.Millisecond
	defaultTimeout             = 30 * time.Second
	defaultMaxPhotoUploadBytes = 25 << 20
	defaultMaxVideoUploadBytes = 100 << 20
	defaultUploadTimeout       = 2 * time.Minute
	defaultProcessingTimeout   = 2 * time.Minute

	defaultReadCooldown  = 5 * time.Minute
	defaultWriteCooldown = 15 * time.Minute
)

type Cookies struct {
	SessionID string `json:"sessionid"`
	CSRFToken string `json:"csrftoken"`
	DSUserID  string `json:"ds_user_id"`
	Datr      string `json:"datr"`
	Mid       string `json:"mid"`
	IgDid     string `json:"ig_did"`
	Rur       string `json:"rur"`
	IgNrcb    string `json:"ig_nrcb"`
	PsL       string `json:"ps_l"`
	PsN       string `json:"ps_n"`
	Wd        string `json:"wd"`
}

type Client struct {
	cookies                   Cookies
	httpClient                *http.Client
	wwwHost                   string
	apiHost                   string
	userAgent                 string
	appID                     string
	asbdID                    string
	apiUserAgent              string
	apiAppID                  string
	maxRetries                int
	retryBase                 time.Duration
	minGap                    time.Duration
	writeGap                  time.Duration
	readCooldown              time.Duration
	writeCooldown             time.Duration
	skipValidation            bool
	jitter                    bool
	maxPhotoUploadBytes       int64
	maxVideoUploadBytes       int64
	uploadTimeout             time.Duration
	processingTimeout         time.Duration
	allowUnverifiedPublishing bool

	gapMu             sync.Mutex
	lastReqAt         time.Time
	writeMu           sync.Mutex
	lastWriteAt       time.Time
	accountMutationMu sync.Mutex

	rateMu       sync.Mutex
	rateState    RateLimitState
	cooldownRead time.Time
	cooldownWrt  time.Time

	validatedMu sync.Mutex
	validated   bool
	viewer      *User

	webMu sync.Mutex
	web   *webSession

	usernamesMu sync.Mutex
	usernames   map[string]string
}

type RateLimitState struct {
	LastBlockedAt       time.Time
	LastReadAt          time.Time
	LastWriteAt         time.Time
	CooldownReadUntil   time.Time
	CooldownWriteUntil  time.Time
	WriteBlocked        bool
	BlockedReason       string
	CapacityLevel       int
	PeakTime            bool
	PeakV2              bool
	ConnectionQuality   string
	OriginRegion        string
	ServerRegion        string
	LastServerElapsedMs int
}

type Option func(*Client)

func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if ua != "" {
			c.userAgent = ua
		}
	}
}

func WithAppID(id string) Option {
	return func(c *Client) {
		if id != "" {
			c.appID = id
		}
	}
}

func WithWWWHost(host string) Option {
	return func(c *Client) {
		if normalized := normalizeHost(host); normalized != "" {
			c.wwwHost = normalized
		}
	}
}

func WithAPIHost(host string) Option {
	return func(c *Client) {
		if normalized := normalizeHost(host); normalized != "" {
			c.apiHost = normalized
		}
	}
}

func WithAPIUserAgent(ua string) Option {
	return func(c *Client) {
		if ua != "" {
			c.apiUserAgent = ua
		}
	}
}

func WithAPIAppID(id string) Option {
	return func(c *Client) {
		if id != "" {
			c.apiAppID = id
		}
	}
}

func WithRetry(maxAttempts int, base time.Duration) Option {
	return func(c *Client) {
		c.maxRetries = maxAttempts
		c.retryBase = base
	}
}

func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

func WithProxy(proxyURL string) Option {
	return func(c *Client) {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = http.ProxyURL(parsed)
		c.httpClient = &http.Client{
			Timeout:       c.httpClient.Timeout,
			Transport:     transport,
			CheckRedirect: noFollowRedirect,
		}
	}
}

func WithMinRequestGap(d time.Duration) Option {
	return func(c *Client) { c.minGap = d }
}

// WithJitter turns random pacing on or off. On by default: each minimum gap is
// scaled by a heavy-tailed random factor, most requests land near the minimum,
// some run quicker and about one in eleven is followed by a long pause, so the
// request rhythm never repeats a fixed pattern.
func WithJitter(enabled bool) Option {
	return func(c *Client) { c.jitter = enabled }
}

func WithMinWriteGap(d time.Duration) Option {
	return func(c *Client) { c.writeGap = d }
}

func WithRateLimitCooldown(read, write time.Duration) Option {
	return func(c *Client) {
		if read > 0 {
			c.readCooldown = read
		}
		if write > 0 {
			c.writeCooldown = write
		}
	}
}

func WithPublishingLimits(photoBytes, videoBytes int64) Option {
	return func(c *Client) {
		if photoBytes > 0 {
			c.maxPhotoUploadBytes = photoBytes
		}
		if videoBytes > 0 {
			c.maxVideoUploadBytes = videoBytes
		}
	}
}

func WithPublishingTimeouts(upload, processing time.Duration) Option {
	return func(c *Client) {
		if upload > 0 {
			c.uploadTimeout = upload
		}
		if processing > 0 {
			c.processingTimeout = processing
		}
	}
}

func WithSkipSessionValidation() Option {
	return func(c *Client) { c.skipValidation = true }
}

func New(cookies Cookies, opts ...Option) (*Client, error) {
	if cookies.SessionID == "" {
		return nil, fmt.Errorf("%w: SessionID must not be empty", ErrInvalidAuth)
	}
	if cookies.CSRFToken == "" {
		return nil, fmt.Errorf("%w: CSRFToken must not be empty", ErrInvalidAuth)
	}
	if cookies.DSUserID == "" {
		return nil, fmt.Errorf("%w: DSUserID must not be empty", ErrInvalidAuth)
	}

	c := &Client{
		cookies: cookies,
		httpClient: &http.Client{
			Timeout:       defaultTimeout,
			CheckRedirect: noFollowRedirect,
		},
		wwwHost:             baseURL,
		apiHost:             defaultAPIHost,
		userAgent:           defaultUserAgent,
		appID:               defaultAppID,
		asbdID:              defaultASBDID,
		apiUserAgent:        defaultAPIUserAgent,
		apiAppID:            defaultAPIAppID,
		maxRetries:          defaultMaxRetries,
		retryBase:           defaultRetryBase,
		minGap:              defaultMinGap,
		writeGap:            defaultMinWriteGap,
		readCooldown:        defaultReadCooldown,
		writeCooldown:       defaultWriteCooldown,
		maxPhotoUploadBytes: defaultMaxPhotoUploadBytes,
		maxVideoUploadBytes: defaultMaxVideoUploadBytes,
		uploadTimeout:       defaultUploadTimeout,
		processingTimeout:   defaultProcessingTimeout,
		rateState:           RateLimitState{CapacityLevel: -1},
		jitter:              true,
		usernames:           map[string]string{},
	}

	for _, o := range opts {
		o(c)
	}

	if c.httpClient.CheckRedirect == nil {
		c.httpClient.CheckRedirect = noFollowRedirect
	}

	if !c.skipValidation {
		if err := c.validateSession(context.Background()); err != nil {
			return nil, err
		}
	}

	return c, nil
}

func normalizeHost(host string) string {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	u, err := url.Parse(host)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return host
}

func (c *Client) validateSession(ctx context.Context) error {
	if c.cookies.DSUserID == "" {
		return fmt.Errorf("%w: DSUserID required for session validation", ErrInvalidAuth)
	}
	if err := c.bootstrapWebSession(ctx); err != nil {
		return err
	}
	c.webMu.Lock()
	viewer := c.viewer
	c.webMu.Unlock()
	if viewer == nil {
		return fmt.Errorf("%w: session is not logged in", ErrInvalidAuth)
	}
	if viewer.ID != c.cookies.DSUserID {
		return &AccountMismatchError{ExpectedAccountID: c.cookies.DSUserID, ActualAccountID: viewer.ID}
	}
	u, err := c.GetProfileByID(ctx, viewer.ID)
	if err != nil {
		return err
	}
	c.validatedMu.Lock()
	c.validated = true
	c.viewer = u
	c.validatedMu.Unlock()
	return nil
}

func (c *Client) WaitForCooldown(ctx context.Context) error {
	for {
		c.rateMu.Lock()
		read := c.cooldownRead
		write := c.cooldownWrt
		c.rateMu.Unlock()
		now := time.Now()
		var until time.Time
		if read.After(now) {
			until = read
		}
		if write.After(now) && (until.IsZero() || write.After(until)) {
			until = write
		}
		if until.IsZero() {
			return nil
		}
		select {
		case <-time.After(time.Until(until)):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) Me(ctx context.Context) (*User, error) {
	c.webMu.Lock()
	viewer := c.viewer
	c.webMu.Unlock()
	if viewer != nil && (viewer.FollowerCount != 0 || viewer.MediaCount != 0) {
		return viewer, nil
	}
	u, err := c.currentUser(ctx)
	if err != nil {
		return nil, err
	}
	c.validatedMu.Lock()
	c.viewer = u
	c.validatedMu.Unlock()
	return u, nil
}

func (c *Client) RateLimit() RateLimitState {
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	return c.rateState
}

func noFollowRedirect(req *http.Request, via []*http.Request) error {
	return http.ErrUseLastResponse
}
