package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type requestOptions struct {
	Host                   requestHost
	IsWrite                bool
	NoRetry                bool
	MaxAttempts            int
	Referer                string
	ExtraHeaders           map[string]string
	FormBody               url.Values
	JSONBody               any
	RawBody                []byte
	ContentLength          int64
	ContextControlsTimeout bool
	Document               bool
	GraphQL                *graphqlRequest
	WebREST                bool
	RouteName              string
}

type requestHost uint8

const (
	requestHostWWW requestHost = iota
	requestHostAPI
)

func (c *Client) doJSON(ctx context.Context, method, path string, q url.Values, opts *requestOptions, out any) error {
	body, _, err := c.doRaw(ctx, method, path, q, opts)
	if err != nil {
		return err
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: decoding %s: %v", ErrUnexpectedResponse, path, err)
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, method, path string, q url.Values, opts *requestOptions) ([]byte, *http.Response, error) {
	if opts == nil {
		opts = &requestOptions{}
	}
	if method == "" {
		method = http.MethodGet
	}
	if opts.FormBody != nil && (method == http.MethodGet) {
		method = http.MethodPost
	}

	requestBaseURL := c.requestBaseURL(opts)
	u := requestBaseURL + path
	if len(q) > 0 {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + q.Encode()
	}

	maxAttempts := c.maxRetries
	if opts.MaxAttempts > 0 {
		maxAttempts = opts.MaxAttempts
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if opts.NoRetry {
		maxAttempts = 1
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := c.waitForCooldownInternal(ctx, opts.IsWrite); err != nil {
			return nil, nil, err
		}
		if err := c.waitForGap(ctx, opts.IsWrite); err != nil {
			return nil, nil, err
		}

		req, err := c.buildRequest(ctx, method, u, opts)
		if err != nil {
			return nil, nil, err
		}

		httpClient := c.httpClient
		if opts.ContextControlsTimeout && c.httpClient.Timeout != 0 {
			clone := *c.httpClient
			clone.Timeout = 0
			httpClient = &clone
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("instagram: http %s %s: %w", method, u, err)
			if !shouldRetryNetErr(err) || attempt == maxAttempts {
				return nil, nil, lastErr
			}
			c.sleepBackoff(ctx, attempt)
			continue
		}

		c.recordSignals(resp, opts.IsWrite)
		body, classifyErr := c.classifyResponse(resp, opts.IsWrite, method, u)
		_ = resp.Body.Close()

		if classifyErr == nil {
			return body, resp, nil
		}

		lastErr = classifyErr
		if !shouldRetryStatus(resp.StatusCode, classifyErr) || attempt == maxAttempts {
			return body, resp, classifyErr
		}
		c.sleepBackoff(ctx, attempt)
	}
	return nil, nil, lastErr
}

func (c *Client) requestBaseURL(opts *requestOptions) string {
	if opts != nil && opts.Host == requestHostAPI {
		return c.apiHost
	}
	if c.wwwHost != "" {
		return c.wwwHost
	}
	return baseURL
}

func (c *Client) buildRequest(ctx context.Context, method, fullURL string, opts *requestOptions) (*http.Request, error) {
	var bodyReader io.Reader
	contentType := ""

	switch {
	case opts.JSONBody != nil:
		buf, err := json.Marshal(opts.JSONBody)
		if err != nil {
			return nil, fmt.Errorf("instagram: marshal json body: %w", err)
		}
		bodyReader = bytes.NewReader(buf)
		contentType = "application/json"
	case opts.RawBody != nil:
		bodyReader = bytes.NewReader(opts.RawBody)
	case opts.FormBody != nil:
		encoded := opts.FormBody.Encode()
		if opts.WebREST {
			encoded = strings.ReplaceAll(encoded, "+", "%20")
		}
		bodyReader = strings.NewReader(encoded)
		contentType = "application/x-www-form-urlencoded"
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}

	requestBaseURL := c.requestBaseURL(opts)
	useAPIProfile := opts.Host == requestHostAPI

	userAgent := c.userAgent
	appID := c.appID
	acceptLanguage := "en-US,en;q=0.9"
	if useAPIProfile {
		userAgent = c.apiUserAgent
		appID = c.apiAppID
		acceptLanguage = "en-US"
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", acceptLanguage)
	req.Header.Set("X-IG-App-ID", appID)
	if useAPIProfile {
		req.Header.Set("Accept", "*/*")
		req.Header.Set("X-IG-Capabilities", "3brTv10=")
		req.Header.Set("X-IG-Connection-Type", "WIFI")
		if opts.Referer != "" {
			req.Header.Set("Referer", opts.Referer)
		}
	} else {
		for k, v := range clientHints(c.userAgent) {
			req.Header.Set(k, v)
		}
		req.Header.Set("x-asbd-id", c.asbdID)
		req.Header.Set("x-ig-max-touch-points", "0")
		referer := opts.Referer
		if referer == "" {
			referer = requestBaseURL + "/"
		}
		req.Header.Set("Referer", referer)
		if opts.Document {
			req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8")
			req.Header.Set("Sec-Fetch-Dest", "document")
			req.Header.Set("Sec-Fetch-Mode", "navigate")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("Sec-Fetch-User", "?1")
			req.Header.Set("Upgrade-Insecure-Requests", "1")
		} else {
			req.Header.Set("Accept", "*/*")
			req.Header.Set("Origin", requestBaseURL)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("Sec-Fetch-Mode", "cors")
			req.Header.Set("Sec-Fetch-Dest", "empty")
		}
	}
	if !opts.Document {
		req.Header.Set("X-CSRFToken", c.cookies.CSRFToken)
	}
	if opts.IsWrite {
		req.Header.Set("X-Instagram-AJAX", "1")
	}
	c.webMu.Lock()
	web := c.web
	c.webMu.Unlock()
	if opts.GraphQL != nil && web != nil {
		req.Header.Set("x-fb-entry-nonce", webNonce())
		req.Header.Set("x-fb-friendly-name", opts.GraphQL.Op.FriendlyName)
		req.Header.Set("x-fb-lsd", web.lsd)
	}
	if opts.WebREST && web != nil {
		req.Header.Set("x-requested-with", "XMLHttpRequest")
		req.Header.Set("x-ig-www-claim", "0")
		req.Header.Set("x-web-session-id", web.sessionID)
	}

	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if opts.RawBody != nil {
		req.ContentLength = int64(len(opts.RawBody))
	}
	if opts.ContentLength > 0 {
		req.ContentLength = opts.ContentLength
	}

	for k, v := range opts.ExtraHeaders {
		req.Header.Set(k, v)
	}

	req.Header.Set("Cookie", c.buildCookieHeader())

	return req, nil
}

func clientHints(ua string) map[string]string {
	m := regexp.MustCompile(`Chrome/(\d+)\.\d+\.\d+\.\d+`).FindStringSubmatch(ua)
	if m == nil {
		return nil
	}
	v := m[1]
	full := strings.Join([]string{v, "0", "0", "0"}, ".")
	return map[string]string{
		"sec-ch-ua":                   "\"Google Chrome\";v=\"" + v + "\", \"Not/A)Brand\";v=\"8\", \"Chromium\";v=\"" + v + "\"",
		"sec-ch-ua-full-version-list": "\"Google Chrome\";v=\"" + full + "\", \"Not/A)Brand\";v=\"8.0.0.0\", \"Chromium\";v=\"" + full + "\"",
		"sec-ch-ua-mobile":            "?0",
		"sec-ch-ua-model":             "\"\"",
		"sec-ch-ua-platform":          "\"macOS\"",
		"sec-ch-ua-platform-version":  "\"26.6.2\"",
	}
}

func (c *Client) buildCookieHeader() string {
	pairs := []string{}
	add := func(k, v string) {
		if v == "" {
			return
		}
		pairs = append(pairs, k+"="+v)
	}
	add("sessionid", c.cookies.SessionID)
	add("csrftoken", c.cookies.CSRFToken)
	add("ds_user_id", c.cookies.DSUserID)
	add("datr", c.cookies.Datr)
	add("mid", c.cookies.Mid)
	add("ig_did", c.cookies.IgDid)
	add("rur", c.cookies.Rur)
	add("ig_nrcb", c.cookies.IgNrcb)
	add("ps_l", c.cookies.PsL)
	add("ps_n", c.cookies.PsN)
	add("wd", c.cookies.Wd)
	return strings.Join(pairs, "; ")
}

func (c *Client) classifyResponse(resp *http.Response, isWrite bool, method, fullURL string) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("instagram: read body: %w", err)
	}

	loc := resp.Header.Get("Location")
	wiped := isLoginRedirect(resp.StatusCode, loc)
	if wiped {
		c.validatedMu.Lock()
		validated := c.validated
		c.validatedMu.Unlock()

		if !validated {
			c.rateMu.Lock()
			c.rateState.LastBlockedAt = time.Now()
			c.rateState.BlockedReason = "302→login (pre-validation)"
			c.rateMu.Unlock()
			return body, fmt.Errorf("%w: redirect to %s", ErrSessionExpired, loc)
		}
		cd := c.cooldownFor(isWrite)
		c.tripCooldown(isWrite, cd, "302→login")
		if isWrite {
			return body, fmt.Errorf("%w: cooldown for %s (redirect to %s)", ErrWriteSoftBlock, cd, loc)
		}
		return body, fmt.Errorf("%w: cooldown for %s (redirect to %s)", ErrRateLimited, cd, loc)
	}

	sessionCues := decodeExpiredSessionCues(body)
	c.validatedMu.Lock()
	validated := c.validated
	c.validatedMu.Unlock()
	isAuthStatus := resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
	ambiguousValidatedLoginFlag := sessionCues.RequireLogin && validated && !sessionCues.ExplicitMessage
	if sessionCues.ExplicitMessage || (sessionCues.RequireLogin && !ambiguousValidatedLoginFlag) {
		apiErr := &APIError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Method:     method,
			URL:        fullURL,
			Body:       string(body),
		}
		if !validated && isAuthStatus {
			return body, fmt.Errorf("%w: %s", ErrInvalidAuth, apiErr.Error())
		}
		return body, fmt.Errorf("%w: %s", ErrSessionExpired, apiErr.Error())
	}
	if ambiguousValidatedLoginFlag {
		cd := c.cooldownFor(isWrite)
		c.tripCooldown(isWrite, cd, "require_login on validated session")
		if isWrite {
			return body, fmt.Errorf("%w: cooldown for %s (require_login)", ErrWriteSoftBlock, cd)
		}
		return body, fmt.Errorf("%w: cooldown for %s (require_login)", ErrRateLimited, cd)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if graphqlErr := c.classifyGraphQLErrors(body, resp.StatusCode, method, fullURL, isWrite); graphqlErr != nil {
			return body, graphqlErr
		}
		if shaped := decodeStatusFail(body); shaped != nil {
			return body, c.mapMessage(shaped, resp.StatusCode, method, fullURL, body, isWrite)
		}
		c.validatedMu.Lock()
		c.validated = true
		c.validatedMu.Unlock()
		return body, nil
	}

	if shaped := decodeStatusFail(body); shaped != nil {
		mappedErr := c.mapMessage(shaped, resp.StatusCode, method, fullURL, body, isWrite)
		if resp.StatusCode == http.StatusNotFound && !errors.Is(mappedErr, ErrNotFound) {
			var plain *APIError
			if errors.As(mappedErr, &plain) {
				return body, fmt.Errorf("%w: %s", ErrNotFound, plain.Error())
			}
		}
		_, isGenericAPIErr := mappedErr.(*APIError)
		if !isAuthStatus || !isGenericAPIErr {
			return body, mappedErr
		}
	}

	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		Method:     method,
		URL:        fullURL,
		Body:       string(body),
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		if validated {
			cd := c.cooldownFor(isWrite)
			c.tripCooldown(isWrite, cd, fmt.Sprintf("HTTP %d (validated session)", resp.StatusCode))
			return body, fmt.Errorf("%w: cooldown for %s (%s)", ErrRateLimited, cd, apiErr.Error())
		}
		return body, fmt.Errorf("%w: %s", ErrInvalidAuth, apiErr.Error())
	case http.StatusNotFound:
		return body, fmt.Errorf("%w: %s", ErrNotFound, apiErr.Error())
	case http.StatusTooManyRequests:
		retry := parseRetryAfter(resp)
		if retry <= 0 {
			retry = c.cooldownFor(isWrite)
		}
		retry = boundedCooldown(isWrite, retry)
		c.tripCooldown(isWrite, retry, "HTTP 429")
		return body, fmt.Errorf("%w: cooldown for %s (%s)", ErrRateLimited, retry, apiErr.Error())
	}

	return body, apiErr
}

type expiredSessionCues struct {
	ExplicitMessage bool
	RequireLogin    bool
}

func decodeExpiredSessionCues(body []byte) expiredSessionCues {
	var envelope struct {
		Message      string          `json:"message"`
		ErrorMessage string          `json:"error_message"`
		RequireLogin json.RawMessage `json:"require_login"`
		Errors       []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return expiredSessionCues{}
	}
	cues := expiredSessionCues{
		ExplicitMessage: isExpiredSessionMessage(envelope.Message) || isExpiredSessionMessage(envelope.ErrorMessage),
	}
	var requireLogin bool
	if len(envelope.RequireLogin) != 0 && json.Unmarshal(envelope.RequireLogin, &requireLogin) == nil {
		cues.RequireLogin = requireLogin
	}
	for _, graphqlError := range envelope.Errors {
		if isExpiredSessionMessage(graphqlError.Message) {
			cues.ExplicitMessage = true
			break
		}
	}
	return cues
}

func hasExpiredSessionCue(body []byte) bool {
	cues := decodeExpiredSessionCues(body)
	return cues.ExplicitMessage || cues.RequireLogin
}

func isExpiredSessionMessage(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "login_required") || strings.Contains(message, "login required") ||
		strings.Contains(message, "require_login") || strings.Contains(message, "session expired")
}

func (c *Client) classifyGraphQLErrors(body []byte, status int, method, fullURL string, isWrite bool) error {
	var envelope struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Errors) == 0 {
		return nil
	}

	apiErr := &APIError{
		StatusCode: status,
		Status:     http.StatusText(status),
		Method:     method,
		URL:        fullURL,
		Body:       string(body),
	}
	for _, graphqlError := range envelope.Errors {
		if mapped, ok := c.mapKnownMessage(graphqlError.Message, apiErr, isWrite); ok {
			return mapped
		}
	}

	detail := "GraphQL error"
	for _, graphqlError := range envelope.Errors {
		if message := strings.TrimSpace(graphqlError.Message); message != "" {
			detail = message
			break
		}
	}
	return fmt.Errorf("%w: %s (%s)", ErrUnexpectedResponse, detail, apiErr.Error())
}

func (c *Client) mapMessage(shaped *statusFail, status int, method, fullURL string, body []byte, isWrite bool) error {
	apiErr := &APIError{
		StatusCode: status,
		Status:     http.StatusText(status),
		Method:     method,
		URL:        fullURL,
		Body:       string(body),
	}
	if mapped, ok := c.mapKnownMessage(shaped.Message, apiErr, isWrite); ok {
		return mapped
	}
	return apiErr
}

func (c *Client) mapKnownMessage(message string, apiErr *APIError, isWrite bool) (error, bool) {
	msg := strings.ToLower(message)
	switch {
	case strings.Contains(msg, "login_required") || strings.Contains(msg, "login required") ||
		strings.Contains(msg, "require_login") || strings.Contains(msg, "session expired"):
		return fmt.Errorf("%w: %s", ErrSessionExpired, apiErr.Error()), true
	case strings.Contains(msg, "checkpoint") || strings.Contains(msg, "challenge_required"):
		return fmt.Errorf("%w: %s", ErrChallengeRequired, apiErr.Error()), true
	case strings.Contains(msg, "csrf"):
		return fmt.Errorf("%w: %s", ErrCSRF, apiErr.Error()), true
	case strings.Contains(msg, "useragent"):
		return fmt.Errorf("%w: %s", ErrInvalidAuth, apiErr.Error()), true
	case isRateLimitMessage(msg):
		cd := c.cooldownFor(isWrite)
		c.tripCooldown(isWrite, cd, "wait-a-few-minutes")
		return fmt.Errorf("%w: cooldown for %s (%s)", ErrRateLimited, cd, apiErr.Error()), true
	case strings.Contains(msg, "media not found") || strings.Contains(msg, "media_not_found"):
		return fmt.Errorf("%w: %s", ErrMediaUnavailable, apiErr.Error()), true
	case strings.Contains(msg, "user not found") || strings.Contains(msg, "user_not_found"):
		return fmt.Errorf("%w: %s", ErrNotFound, apiErr.Error()), true
	case strings.Contains(msg, "private"):
		return fmt.Errorf("%w: %s", ErrPrivateAccount, apiErr.Error()), true
	case strings.Contains(msg, "feedback_required") || strings.Contains(msg, "feedback required"):
		cd := c.cooldownFor(isWrite)
		if cd < 5*time.Minute {
			cd = 5 * time.Minute
		}
		c.tripCooldown(isWrite, cd, "feedback_required")
		if isWrite {
			return fmt.Errorf("%w: %w: cooldown for %s (%s)", ErrFeedbackRequired, ErrWriteSoftBlock, cd, apiErr.Error()), true
		}
		return fmt.Errorf("%w: %w: cooldown for %s (%s)", ErrFeedbackRequired, ErrRateLimited, cd, apiErr.Error()), true
	case strings.Contains(msg, "transcode") || strings.Contains(msg, "processing_failed") ||
		strings.Contains(msg, "processing failed") || strings.Contains(msg, "media processing error"):
		return fmt.Errorf("%w: %s", ErrProcessingFailed, apiErr.Error()), true
	}
	return nil, false
}

func isRateLimitMessage(message string) bool {
	return strings.Contains(message, "wait a few minutes") || strings.Contains(message, "try again later") ||
		strings.Contains(message, "rate limit") || strings.Contains(message, "rate_limit") ||
		strings.Contains(message, "rate-limit") || strings.Contains(message, "too many requests") ||
		strings.Contains(message, "throttl")
}

type statusFail struct {
	Status   string `json:"status"`
	Message  string `json:"message"`
	ErrorMsg string `json:"error_message"`
}

func decodeStatusFail(body []byte) *statusFail {
	if len(body) == 0 || body[0] != '{' {
		return nil
	}
	var sf statusFail
	if err := json.Unmarshal(body, &sf); err != nil {
		return nil
	}
	if sf.Status == "ok" || sf.Status == "" {
		return nil
	}
	if sf.Message == "" {
		sf.Message = sf.ErrorMsg
	}
	return &sf
}

func isLoginRedirect(status int, loc string) bool {
	if status < 300 || status >= 400 {
		return false
	}
	if loc == "" {
		return false
	}
	low := strings.ToLower(loc)
	return strings.Contains(low, "/accounts/login")
}

func parseRetryAfter(resp *http.Response) time.Duration {
	v := resp.Header.Get("Retry-After")
	if v == "" {
		return 0
	}
	if secs, err := time.ParseDuration(v + "s"); err == nil {
		return secs
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}

func shouldRetryNetErr(err error) bool {
	if err == nil {
		return false
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

func shouldRetryStatus(status int, err error) bool {
	if errors.Is(err, ErrSessionExpired) || errors.Is(err, ErrWriteSoftBlock) ||
		errors.Is(err, ErrChallengeRequired) || errors.Is(err, ErrInvalidAuth) ||
		errors.Is(err, ErrNotFound) || errors.Is(err, ErrPrivateAccount) ||
		errors.Is(err, ErrMediaUnavailable) || errors.Is(err, ErrCSRF) ||
		errors.Is(err, ErrFeedbackRequired) || errors.Is(err, ErrProcessingFailed) ||
		errors.Is(err, ErrPartialUpload) {
		return false
	}
	if errors.Is(err, ErrRateLimited) {
		return false
	}
	if status >= 500 && status < 600 {
		return true
	}
	return false
}

func (c *Client) sleepBackoff(ctx context.Context, attempt int) {
	base := c.retryBase
	if base <= 0 {
		base = defaultRetryBase
	}
	d := time.Duration(math.Pow(2, float64(attempt-1))) * base
	jitter := time.Duration(rand.Int63n(int64(base / 2)))
	d += jitter
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func humanGap(gap time.Duration) time.Duration {
	total := time.Duration(float64(gap) * (1 + rand.ExpFloat64()*0.9))
	if total > gap*5 {
		total = gap * 5
	}
	roll := rand.Float64()
	pauseScale := 1.0
	if gap < 4*time.Second {
		pauseScale = float64(gap) / float64(4*time.Second)
	}
	switch {
	case roll < 0.08:
		total += time.Duration(rand.ExpFloat64() * float64(30*time.Second) * pauseScale)
	case roll < 0.14:
		total += time.Duration(rand.Float64() * float64(6*time.Second) * pauseScale)
	}
	if total < gap {
		total = gap
	}
	return total + time.Duration(rand.Int63n(int64(gap)/4+1))
}

func (c *Client) waitForGap(ctx context.Context, isWrite bool) error {
	gap := c.minGap
	if isWrite {
		gap = c.writeGap
	}
	if c.jitter && gap > 0 {
		gap = humanGap(gap)
	}
	if isWrite {
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		if gap > 0 && !c.lastWriteAt.IsZero() {
			elapsed := time.Since(c.lastWriteAt)
			if elapsed < gap {
				select {
				case <-time.After(gap - elapsed):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		c.lastWriteAt = time.Now()
		return nil
	}
	c.gapMu.Lock()
	defer c.gapMu.Unlock()
	if gap > 0 && !c.lastReqAt.IsZero() {
		elapsed := time.Since(c.lastReqAt)
		if elapsed < gap {
			select {
			case <-time.After(gap - elapsed):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	c.lastReqAt = time.Now()
	return nil
}

func (c *Client) cooldownFor(isWrite bool) time.Duration {
	if isWrite {
		if c.writeCooldown > 0 {
			return boundedCooldown(true, c.writeCooldown)
		}
		return defaultWriteCooldown
	}
	if c.readCooldown > 0 {
		return boundedCooldown(false, c.readCooldown)
	}
	return defaultReadCooldown
}

func boundedCooldown(isWrite bool, d time.Duration) time.Duration {
	if isWrite && d > 30*time.Minute {
		return 30 * time.Minute
	}
	return d
}

func (c *Client) tripCooldown(isWrite bool, d time.Duration, reason string) {
	d = boundedCooldown(isWrite, d)
	if d <= 0 {
		return
	}
	until := time.Now().Add(d)
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	c.rateState.LastBlockedAt = time.Now()
	c.rateState.BlockedReason = reason
	if isWrite {
		c.cooldownWrt = until
		c.rateState.CooldownWriteUntil = until
		c.rateState.WriteBlocked = true
	} else {
		c.cooldownRead = until
		c.rateState.CooldownReadUntil = until
	}
}

func (c *Client) waitForCooldownInternal(ctx context.Context, isWrite bool) error {
	for {
		c.rateMu.Lock()
		var until time.Time
		if isWrite {
			until = c.cooldownWrt
		} else {
			until = c.cooldownRead
		}
		c.rateMu.Unlock()
		if until.IsZero() {
			return nil
		}
		wait := time.Until(until)
		if wait <= 0 {
			return nil
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) recordSignals(resp *http.Response, isWrite bool) {
	cap := -1
	if v := resp.Header.Get("x-ig-capacity-level"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			cap = n
		}
	}
	elapsed := 0
	if v := resp.Header.Get("x-ig-request-elapsed-time-ms"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			elapsed = n
		}
	}
	now := time.Now()
	c.rateMu.Lock()
	defer c.rateMu.Unlock()
	if cap >= 0 {
		c.rateState.CapacityLevel = cap
	}
	c.rateState.PeakTime = strings.TrimSpace(resp.Header.Get("x-ig-peak-time")) == "1"
	c.rateState.PeakV2 = strings.TrimSpace(resp.Header.Get("x-ig-peak-v2")) == "1"
	if v := resp.Header.Get("x-fb-connection-quality"); v != "" {
		c.rateState.ConnectionQuality = v
	}
	if v := resp.Header.Get("x-ig-origin-region"); v != "" {
		c.rateState.OriginRegion = v
	}
	if v := resp.Header.Get("x-ig-server-region"); v != "" {
		c.rateState.ServerRegion = v
	}
	if elapsed > 0 {
		c.rateState.LastServerElapsedMs = elapsed
	}
	if isWrite {
		c.rateState.LastWriteAt = now
	} else {
		c.rateState.LastReadAt = now
	}
}
