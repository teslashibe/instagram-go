package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testWWWHost = "https://www.instagram.test"
	testLSD     = "TESTLSDTOKEN00000000000"
	testDTSG    = "TEST_DTSG_TOKEN_0123456789_abcdefghijklmnopqrstuvwxyz"
	testActor   = "17841400000000000"
)

type recordedRequest struct {
	method string
	path   string
	header http.Header
	form   url.Values
	body   string
}

type webTransport struct {
	handler  func(req recordedRequest) (int, string)
	mu       sync.Mutex
	recorded []recordedRequest
}

func (w *webTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var payload []byte
	if req.Body != nil {
		payload, _ = io.ReadAll(req.Body)
	}
	rec := recordedRequest{method: req.Method, path: req.URL.Path, header: req.Header.Clone(), body: string(payload)}
	if strings.HasPrefix(req.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		rec.form, _ = url.ParseQuery(string(payload))
	}
	w.mu.Lock()
	w.recorded = append(w.recorded, rec)
	w.mu.Unlock()
	status, body := 200, "{}"
	if rec.method == http.MethodGet && rec.path == "/" {
		body = testBootstrapHTML()
	} else if w.handler != nil {
		status, body = w.handler(rec)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status) + " ",
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func testBootstrapHTML() string {
	b, err := os.ReadFile("testdata/web/web_bootstrap.html")
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (w *webTransport) requests() []recordedRequest {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]recordedRequest(nil), w.recorded...)
}

func newWebTestClient(t *testing.T, transport *webTransport, opts ...Option) *Client {
	t.Helper()
	options := []Option{
		WithWWWHost(testWWWHost),
		WithHTTPClient(&http.Client{Transport: transport}),
		WithSkipSessionValidation(),
		WithMinRequestGap(0),
		WithMinWriteGap(0),
		WithRetry(1, 0),
	}
	options = append(options, opts...)
	c, err := New(Cookies{SessionID: "session", CSRFToken: "csrf", DSUserID: "123", Mid: "mid"}, options...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func seededClient(t *testing.T, transport *webTransport, opts ...Option) *Client {
	t.Helper()
	c := newWebTestClient(t, transport, opts...)
	w, viewer, err := parseWebBootstrap([]byte(testBootstrapHTML()))
	if err != nil {
		t.Fatalf("parseWebBootstrap: %v", err)
	}
	c.web = w
	c.viewer = viewer
	return c
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/web/" + name)
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return string(b)
}

func graphqlFixture(t *testing.T, name string) func(recordedRequest) (int, string) {
	t.Helper()
	body := fixture(t, name)
	return func(rec recordedRequest) (int, string) {
		if rec.method != http.MethodPost || rec.path != webGraphQLPath {
			t.Errorf("unexpected request %s %s", rec.method, rec.path)
		}
		return 200, body
	}
}

func TestBootstrapParsesTokensAndViewer(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_profile_page_content.json")}
	c := newWebTestClient(t, transport)
	if _, err := c.GetProfileByID(context.Background(), "787132"); err != nil {
		t.Fatalf("GetProfileByID: %v", err)
	}
	w := c.web
	if w == nil {
		t.Fatal("web session not bootstrapped")
	}
	if w.lsd != testLSD || w.dtsg != testDTSG {
		t.Fatalf("lsd/dtsg = %q/%q", w.lsd, w.dtsg)
	}
	sum := 0
	for _, ch := range testDTSG {
		sum += int(ch)
	}
	if want := "2" + strconv.Itoa(sum); w.jazoest != want {
		t.Fatalf("jazoest = %q, want %q", w.jazoest, want)
	}
	if w.revision != "1061251404" || w.spinB != "trunk" || w.spinT != "1798748946" {
		t.Fatalf("spin values = %q/%q/%q", w.revision, w.spinB, w.spinT)
	}
	if w.actorID != testActor {
		t.Fatalf("actor id = %q", w.actorID)
	}
	if w.deviceID != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("device id = %q", w.deviceID)
	}
	if w.sessionID == "" {
		t.Fatal("web session id not generated")
	}
	if c.viewer == nil || c.viewer.ID != "123" || c.viewer.Username != "viewer" {
		t.Fatalf("viewer = %#v", c.viewer)
	}
	if len(transport.requests()) != 2 {
		t.Fatalf("requests = %d, want bootstrap + graphql", len(transport.requests()))
	}
}

func TestGraphQLRequestCarriesWebClientFields(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_profile_page_content.json")}
	c := seededClient(t, transport)
	if _, err := c.GetProfileByID(context.Background(), "787132"); err != nil {
		t.Fatalf("GetProfileByID: %v", err)
	}
	reqs := transport.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1 (seeded session must not bootstrap)", len(reqs))
	}
	req := reqs[0]
	if req.method != http.MethodPost || req.path != "/api/graphql" {
		t.Fatalf("request = %s %s", req.method, req.path)
	}
	form := req.form
	if form.Get("doc_id") != opProfilePageContent.DocID || form.Get("fb_api_req_friendly_name") != opProfilePageContent.FriendlyName {
		t.Fatalf("doc_id/friendly = %q/%q", form.Get("doc_id"), form.Get("fb_api_req_friendly_name"))
	}
	if !strings.Contains(form.Get("variables"), "\"id\":\"787132\"") {
		t.Fatalf("variables = %q", form.Get("variables"))
	}
	if form.Get("lsd") != testLSD || form.Get("fb_dtsg") != testDTSG {
		t.Fatalf("lsd/fb_dtsg = %q/%q", form.Get("lsd"), form.Get("fb_dtsg"))
	}
	if form.Get("jazoest") != c.web.jazoest || form.Get("av") != testActor || form.Get("__rev") != "1061251404" {
		t.Fatalf("jazoest/av/__rev = %q/%q/%q", form.Get("jazoest"), form.Get("av"), form.Get("__rev"))
	}
	if form.Get("__d") != "www" || form.Get("__a") != "1" || form.Get("__user") != "0" || form.Get("fb_api_caller_class") != "RelayModern" {
		t.Fatalf("comet fields = %q/%q/%q/%q", form.Get("__d"), form.Get("__a"), form.Get("__user"), form.Get("fb_api_caller_class"))
	}
	if form.Get("__crn") != routeProfile {
		t.Fatalf("__crn = %q", form.Get("__crn"))
	}
	assertHeader(t, req.header, "User-Agent", defaultUserAgent)
	assertHeader(t, req.header, "X-IG-App-ID", defaultAppID)
	assertHeader(t, req.header, "X-ASBD-ID", defaultASBDID)
	assertHeader(t, req.header, "X-CSRFToken", "csrf")
	assertHeader(t, req.header, "X-FB-LSD", testLSD)
	assertHeader(t, req.header, "X-FB-Friendly-Name", opProfilePageContent.FriendlyName)
	assertHeader(t, req.header, "Origin", testWWWHost)
	assertHeader(t, req.header, "Referer", testWWWHost+"/")
	if got := req.header.Get("X-FB-Entry-Nonce"); len(got) != 8 {
		t.Fatalf("X-FB-Entry-Nonce = %q, want 8 characters", got)
	}
	if !strings.Contains(req.header.Get("Sec-CH-UA"), "v=\"159\"") {
		t.Fatalf("Sec-CH-UA = %q", req.header.Get("Sec-CH-UA"))
	}
	if got := req.header.Get("X-IG-WWW-Claim"); got != "" {
		t.Fatalf("GraphQL request carried X-IG-WWW-Claim %q", got)
	}
	if got := req.header.Get("Cookie"); !strings.Contains(got, "sessionid=session") || !strings.Contains(got, "csrftoken=csrf") {
		t.Fatalf("Cookie = %q", got)
	}
}

func TestDocumentRequestUsesNavigationHeaders(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch {
		case rec.method == http.MethodGet && rec.path == "/":
			return 200, testBootstrapHTML()
		case rec.method == http.MethodGet && rec.path == "/natgeo/":
			return 200, "<html><body>x\"profile_id\":\"787132\"x</body></html>"
		case rec.path == "/api/graphql":
			return 200, fixture(t, "web_profile_page_content.json")
		}
		return 404, ""
	}}
	c := newWebTestClient(t, transport)
	u, err := c.GetProfile(context.Background(), "natgeo")
	if err != nil {
		t.Fatalf("GetProfile: %v", err)
	}
	if u.Username != "natgeo" || u.ID != "787132" || u.FollowerCount == 0 {
		t.Fatalf("profile = %#v", u)
	}
	reqs := transport.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want bootstrap, profile document and profile query", len(reqs))
	}
	doc := reqs[1]
	if doc.header.Get("Sec-Fetch-Dest") != "document" || doc.header.Get("Sec-Fetch-Mode") != "navigate" {
		t.Fatalf("document fetch headers = %q/%q", doc.header.Get("Sec-Fetch-Dest"), doc.header.Get("Sec-Fetch-Mode"))
	}
	if !strings.HasPrefix(doc.header.Get("Accept"), "text/html") {
		t.Fatalf("document Accept = %q", doc.header.Get("Accept"))
	}
	if doc.header.Get("X-CSRFToken") != "" {
		t.Fatal("document request carried X-CSRFToken")
	}
	if !strings.Contains(reqs[2].form.Get("variables"), "\"id\":\"787132\"") {
		t.Fatalf("profile query variables = %q", reqs[2].form.Get("variables"))
	}
	cached, err := c.GetProfile(context.Background(), "natgeo")
	if err != nil || cached.ID != "787132" {
		t.Fatalf("cached GetProfile: %v", err)
	}
	if len(transport.requests()) != 4 {
		t.Fatalf("cached GetProfile made %d requests, want 1 (profile query only)", len(transport.requests())-3)
	}
}

func TestGetProfileMissingUserIsNotFound(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.method == http.MethodGet && rec.path == "/" {
			return 200, testBootstrapHTML()
		}
		if rec.method == http.MethodGet && rec.path == "/nobody/" {
			return 404, "<html><title>Page Not Found</title></html>"
		}
		return 200, "{}"
	}}
	c := newWebTestClient(t, transport)
	if _, err := c.GetProfile(context.Background(), "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetProfile(nobody) = %v, want ErrNotFound", err)
	}
}

func TestWebRESTRequestCarriesXHRHeaders(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.method == http.MethodGet && rec.path == "/" {
			return 200, testBootstrapHTML()
		}
		if rec.path != webExplorePath {
			t.Errorf("path = %q", rec.path)
		}
		return 200, fixture(t, "web_explore.json")
	}}
	c := newWebTestClient(t, transport)
	n, _, err := countIterator(context.Background(), c.GetExplore().WithMaxPages(1))
	if err != nil || n != 2 {
		t.Fatalf("GetExplore = %d, %v", n, err)
	}
	reqs := transport.requests()
	req := reqs[len(reqs)-1]
	assertHeader(t, req.header, "X-Requested-With", "XMLHttpRequest")
	assertHeader(t, req.header, "X-IG-WWW-Claim", "0")
	assertHeader(t, req.header, "X-Web-Session-ID", c.web.sessionID)
	if req.header.Get("X-FB-LSD") != "" {
		t.Fatalf("REST request carried X-FB-LSD")
	}
}

func TestClientHintsFollowUserAgent(t *testing.T) {
	if got := clientHints("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/160.0.0.0 Safari/537.36"); !strings.Contains(got["sec-ch-ua"], "v=\"160\"") {
		t.Fatalf("hints = %v", got)
	}
	if got := clientHints("Instagram 321.0.0.0.70 Android (33/13)"); got != nil {
		t.Fatalf("non-Chrome UA produced hints %v", got)
	}
	transport := &webTransport{handler: graphqlFixture(t, "web_profile_page_content.json")}
	c := newWebTestClient(t, transport, WithUserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/161.0.0.0 Safari/537.36"))
	if _, err := c.GetProfileByID(context.Background(), "787132"); err != nil {
		t.Fatalf("GetProfileByID: %v", err)
	}
	reqs := transport.requests()
	req := reqs[len(reqs)-1]
	assertHeader(t, req.header, "User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/161.0.0.0 Safari/537.36")
	if !strings.Contains(req.header.Get("Sec-CH-UA"), "v=\"161\"") {
		t.Fatalf("Sec-CH-UA = %q", req.header.Get("Sec-CH-UA"))
	}
}

func TestMediaIDShortcodeRoundTrip(t *testing.T) {
	code, err := mediaIDToShortcode("4032379434794749057")
	if err != nil {
		t.Fatal(err)
	}
	if code != "Df147tCiAyB" {
		t.Fatalf("shortcode = %q, want Df147tCiAyB", code)
	}
	back, err := shortcodeToMediaID(code)
	if err != nil || back != "4032379434794749057" {
		t.Fatalf("round trip = %q, %v", back, err)
	}
	if _, err := mediaIDToShortcode("not-a-number"); err == nil {
		t.Fatal("expected error for non-numeric media id")
	}
}

func TestKeywordSearchCursorRejectsOtherQuery(t *testing.T) {
	encoded, err := encodeKeywordSearchCursor(keywordSearchCursor{Query: "coffee", After: "A"})
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodeKeywordSearchCursor(encoded)
	if err != nil || state.Query != "coffee" || state.After != "A" {
		t.Fatalf("cursor = %#v, %v", state, err)
	}
	transport := &webTransport{handler: graphqlFixture(t, "web_keyword_serp.json")}
	c := seededClient(t, transport)
	it := c.SearchPosts("tea").WithCursor(encoded)
	n, _, err := countIterator(context.Background(), it.WithMaxPages(1))
	if !errors.Is(err, ErrUnexpectedResponse) || n != 0 {
		t.Fatalf("cross-query cursor = %d items, %v; want ErrUnexpectedResponse", n, err)
	}
	if len(transport.requests()) != 0 {
		t.Fatalf("cross-query cursor made %d requests", len(transport.requests()))
	}
}

func TestBootstrapWithoutTokensIsUnexpectedResponse(t *testing.T) {
	if _, _, err := parseWebBootstrap([]byte("<html><title>Instagram</title></html>")); !errors.Is(err, ErrUnexpectedResponse) {
		t.Fatalf("parseWebBootstrap = %v, want ErrUnexpectedResponse", err)
	}
}

func TestGenericAuthStatusFailUsesAuthenticationSentinels(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "401 without message", status: http.StatusUnauthorized, body: "{\"status\":\"fail\"}"},
		{name: "403 with generic message", status: http.StatusForbidden, body: "{\"message\":\"Something went wrong\",\"status\":\"fail\"}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			transport := &webTransport{handler: func(rec recordedRequest) (int, string) { return tt.status, tt.body }}
			c := seededClient(t, transport)
			_, err := c.graphQLData(context.Background(), opProfilePageContent, profileContentVars("1"), false, routeProfile)
			if !errors.Is(err, ErrInvalidAuth) {
				t.Fatalf("error = %v, want ErrInvalidAuth", err)
			}
		})
	}
}

func TestGenericAuthStatusFailPreservesValidatedSessionRateLimitHandling(t *testing.T) {
	for _, body := range []string{"{\"status\":\"fail\"}", "{\"message\":\"Something went wrong\",\"status\":\"fail\"}"} {
		transport := &webTransport{handler: func(rec recordedRequest) (int, string) { return http.StatusUnauthorized, body }}
		c := seededClient(t, transport)
		c.validated = true
		_, err := c.graphQLData(context.Background(), opProfilePageContent, profileContentVars("1"), false, routeProfile)
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("error = %v, want ErrRateLimited", err)
		}
		if errors.Is(err, ErrInvalidAuth) || errors.Is(err, ErrSessionExpired) {
			t.Fatalf("error = %v, must preserve validated-session rate-limit classification", err)
		}
	}
}

func TestGraphQLErrorsAreClassified(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		return 200, "{\"data\":null,\"errors\":[{\"message\":\"A server error missing_required_variable_value occured. Check server logs for details.\",\"severity\":\"CRITICAL\"}]}"
	}}
	c := seededClient(t, transport)
	_, err := c.graphQLData(context.Background(), opPostRoot, postRootVars("ABC"), false, routeExplore)
	if !errors.Is(err, ErrUnexpectedResponse) || !strings.Contains(err.Error(), "missing_required_variable_value") {
		t.Fatalf("error = %v, want ErrUnexpectedResponse naming the server error", err)
	}
	transport.handler = func(rec recordedRequest) (int, string) {
		return 200, `{"data":{"xdt_api__v1__media__shortcode__web_info":{"items":[]}}}`
	}
	if _, err := c.GetPost(context.Background(), "ABC"); !errors.Is(err, ErrMediaUnavailable) {
		t.Fatalf("GetPost on empty items = %v, want ErrMediaUnavailable", err)
	}
}

func TestFeedbackRequiredTripsReadCooldown(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		return 400, "{\"message\":\"feedback_required\",\"is_spam\":true,\"feedback_title\":\"Try Again Later\",\"status\":\"fail\"}"
	}}
	c := seededClient(t, transport, WithRateLimitCooldown(50*time.Millisecond, 50*time.Millisecond))
	_, err := c.graphQLData(context.Background(), opFeedTimeline, map[string]any{}, false, routeFeed)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("error = %v, want ErrRateLimited", err)
	}
	if !c.RateLimit().CooldownReadUntil.After(time.Now()) {
		t.Fatal("feedback_required did not trip the read cooldown")
	}
}

func TestWritesUseWriteGapAndMutationIDs(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.path != "/api/graphql" {
			t.Errorf("path = %q", rec.path)
		}
		return 200, "{\"data\":{\"xdt_unblock\":{\"id\":\"1\"}}}"
	}}
	c := seededClient(t, transport)
	if _, err := c.Unfollow(context.Background(), "42"); err != nil {
		t.Fatalf("Unfollow: %v", err)
	}
	if err := c.MutePosts(context.Background(), "42"); err != nil {
		t.Fatalf("MutePosts: %v", err)
	}
	reqs := transport.requests()
	if reqs[0].form.Get("fb_api_req_friendly_name") != mutUnfollow.FriendlyName || reqs[1].form.Get("fb_api_req_friendly_name") != mutMutePosts.FriendlyName {
		t.Fatalf("friendly names = %q/%q", reqs[0].form.Get("fb_api_req_friendly_name"), reqs[1].form.Get("fb_api_req_friendly_name"))
	}
	if !strings.Contains(reqs[0].form.Get("variables"), "\"target_user_id\":\"42\"") {
		t.Fatalf("unfollow variables = %q", reqs[0].form.Get("variables"))
	}
}

func countIterator(ctx context.Context, it interface {
	Next(ctx context.Context) bool
	Err() error
}) (int, string, error) {
	n := 0
	for it.Next(ctx) {
		n++
	}
	return n, "", it.Err()
}

func assertHeader(t *testing.T, h http.Header, key, want string) {
	t.Helper()
	if got := h.Get(key); got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func TestRequestCounterAdvances(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_profile_page_content.json")}
	c := seededClient(t, transport)
	_, _ = c.GetProfileByID(context.Background(), "1")
	_, _ = c.GetProfileByID(context.Background(), "1")
	reqs := transport.requests()
	if reqs[0].form.Get("__req") == reqs[1].form.Get("__req") {
		t.Fatalf("__req did not advance: %q", reqs[0].form.Get("__req"))
	}
	if fmt.Sprint(reqs[0].header.Get("X-FB-Entry-Nonce")) == reqs[1].header.Get("X-FB-Entry-Nonce") {
		t.Fatal("entry nonce repeated")
	}
}

func TestGetPostReadsWebInfoItems(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_post_root.json")}
	c := seededClient(t, transport)
	p, err := c.GetPost(context.Background(), "Df147tCiAyB")
	if err != nil || p.PK != "MEDIA_PK" || p.Code != "Df147tCiAyB" {
		t.Fatalf("GetPost = %#v, %v", p, err)
	}
}

func TestReelsMediaGroupsItemsByOwner(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_reels_media.json")}
	c := seededClient(t, transport)
	reels, err := c.GetReelsMedia(context.Background(), []string{"REEL_OWNER"})
	if err != nil || len(reels) != 1 {
		t.Fatalf("GetReelsMedia = %#v, %v", reels, err)
	}
	reel := reels["REEL_OWNER"]
	if reel.User == nil || reel.User.Username != "story_owner" || len(reel.Items) != 2 || reel.Items[0].ID == "" || reel.Items[0].MediaType != MediaTypePhoto {
		t.Fatalf("reel = %#v items=%#v", reel, reel.Items)
	}
	story, err := c.GetUserStories(context.Background(), "REEL_OWNER")
	if err != nil || len(story.Items) != 2 {
		t.Fatalf("GetUserStories = %#v, %v", story, err)
	}
}

func TestPostCommentReadsCreateEnvelope(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_post_comment.json")}
	c := seededClient(t, transport)
	cm, err := c.PostComment(context.Background(), "MEDIA_PK", "Great shot!")
	if err != nil || cm.ID != "COMMENT_PK" || cm.User == nil || cm.User.Username != "viewer" {
		t.Fatalf("PostComment = %#v, %v", cm, err)
	}
	reqs := transport.requests()
	if reqs[0].form.Get("fb_api_req_friendly_name") != mutPostComment.FriendlyName || !strings.Contains(reqs[0].form.Get("variables"), "\"comment_text\":\"Great shot!\"") {
		t.Fatalf("comment request = %s %s", reqs[0].form.Get("fb_api_req_friendly_name"), reqs[0].form.Get("variables"))
	}
}

func TestLikePostSendsTrackingToken(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch rec.form.Get("fb_api_req_friendly_name") {
		case opPostRoot.FriendlyName:
			body := fixture(t, "web_post_root.json")
			return 200, strings.Replace(body, "\"code\": \"Df147tCiAyB\"", "\"code\": \"Df147tCiAyB\", \"organic_tracking_token\": \"TOKEN\"", 1)
		case mutLike.FriendlyName, mutUnlike.FriendlyName:
			return 200, "{\"data\":{\"ok\":true}}"
		}
		t.Errorf("unexpected operation %s", rec.form.Get("fb_api_req_friendly_name"))
		return 404, "{}"
	}}
	c := seededClient(t, transport)
	if err := c.LikePost(context.Background(), "4032379434794749057"); err != nil {
		t.Fatalf("LikePost: %v", err)
	}
	if err := c.UnlikePost(context.Background(), "4032379434794749057"); err != nil {
		t.Fatalf("UnlikePost: %v", err)
	}
	reqs := transport.requests()
	like := reqs[1].form.Get("variables")
	if !strings.Contains(like, "\"tracking_token\":\"TOKEN\"") || !strings.Contains(like, "\"include_hidden_likes_string_variant\":true") {
		t.Fatalf("like variables = %s", like)
	}
	unlike := reqs[3].form.Get("variables")
	if !strings.Contains(unlike, "\"tracking_token\":\"TOKEN\"") {
		t.Fatalf("unlike variables = %s", unlike)
	}
}

func TestPacingStretchesGapsWithJitter(t *testing.T) {
	var times []time.Time
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		times = append(times, time.Now())
		return 200, "{\"data\":{\"user\":{\"pk\":\"1\",\"username\":\"u\"}}}"
	}}
	c := seededClient(t, transport, WithMinRequestGap(40*time.Millisecond))
	for i := 0; i < 6; i++ {
		if _, err := c.GetProfileByID(context.Background(), "1"); err != nil {
			t.Fatalf("GetProfileByID: %v", err)
		}
	}
	if len(times) != 6 {
		t.Fatalf("requests = %d", len(times))
	}
	gaps := map[time.Duration]bool{}
	for i := 1; i < len(times); i++ {
		g := times[i].Sub(times[i-1])
		if g < 40*time.Millisecond {
			t.Fatalf("gap %v under the minimum", g)
		}
		gaps[g/time.Millisecond] = true
	}
	if len(gaps) < 3 {
		t.Fatalf("gaps look fixed: %v", gaps)
	}
}

func TestPacingWithoutJitterKeepsMinimumGap(t *testing.T) {
	var times []time.Time
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		times = append(times, time.Now())
		return 200, "{\"data\":{\"user\":{\"pk\":\"1\",\"username\":\"u\"}}}"
	}}
	c := seededClient(t, transport, WithMinRequestGap(30*time.Millisecond), WithJitter(false))
	for i := 0; i < 4; i++ {
		_, _ = c.GetProfileByID(context.Background(), "1")
	}
	for i := 1; i < len(times); i++ {
		if g := times[i].Sub(times[i-1]); g < 30*time.Millisecond || g > 200*time.Millisecond {
			t.Fatalf("gap %v outside 30ms to 200ms without jitter", g)
		}
	}
}

func TestHumanGapDistribution(t *testing.T) {
	base := 4 * time.Second
	var vals []time.Duration
	for i := 0; i < 500; i++ {
		vals = append(vals, humanGap(base))
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	pct := func(p int) time.Duration { return vals[p*len(vals)/100] }
	if pct(10) < base || pct(50) >= pct(90) {
		t.Fatalf("spread too narrow: p10=%v p50=%v p90=%v", pct(10), pct(50), pct(90))
	}
	if pct(50) <= base+300*time.Millisecond {
		t.Fatalf("median too close to the minimum: %v", pct(50))
	}
	if pct(95) < 2*base {
		t.Fatalf("tail too short: p95=%v", pct(95))
	}
	t.Logf("p10=%v p50=%v p90=%v p99=%v max=%v", pct(10), pct(50), pct(90), pct(99), vals[len(vals)-1])
}

func TestStalePageTokenReloadsSessionOnce(t *testing.T) {
	calls := 0
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch rec.path {
		case "/":
			return 200, testBootstrapHTML()
		case "/api/graphql":
			calls++
			if calls == 1 {
				return 400, "{\"message\":\"csrf token mismatch\",\"status\":\"fail\"}"
			}
			return 200, "{\"data\":{\"user\":{\"pk\":\"1\",\"username\":\"u\"}}}"
		}
		return 404, "{}"
	}}
	c := newWebTestClient(t, transport, WithMinRequestGap(0))
	if _, err := c.GetProfileByID(context.Background(), "1"); err != nil {
		t.Fatalf("GetProfileByID after refresh: %v", err)
	}
	var paths []string
	for _, r := range transport.requests() {
		paths = append(paths, r.path)
	}
	want := []string{"/", "/api/graphql", "/", "/api/graphql"}
	if len(paths) != len(want) {
		t.Fatalf("request sequence = %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("request sequence = %v, want %v", paths, want)
		}
	}
}

func TestRateLimitDoesNotReloadSession(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		return 400, "{\"message\":\"feedback_required\",\"is_spam\":true,\"status\":\"fail\"}"
	}}
	c := seededClient(t, transport)
	_, err := c.graphQLData(context.Background(), opProfilePageContent, profileContentVars("1"), false, routeProfile)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("error = %v, want ErrRateLimited", err)
	}
	if len(transport.requests()) != 1 {
		t.Fatalf("a rate limit must not reload the session; requests = %d", len(transport.requests()))
	}
}

func TestAccountReadsFallBackToProfileQuery(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		switch {
		case rec.method == http.MethodGet && rec.path == "/":
			return 200, testBootstrapHTML()
		case rec.method == http.MethodGet && rec.path == currentAccountPath:
			return 200, "{\"message\":\"We're sorry, but something went wrong. Please try again.\",\"status\":\"fail\"}"
		case rec.path == webGraphQLPath:
			return 200, strings.ReplaceAll(fixture(t, "web_profile_page_content.json"), "787132", "123")
		}
		return 404, "{}"
	}}
	c := newWebTestClient(t, transport, WithMinRequestGap(0))
	account, err := c.GetCurrentAccount(context.Background())
	if err != nil {
		t.Fatalf("GetCurrentAccount: %v", err)
	}
	if account.Username != "natgeo" || account.IsPrivate || account.Profile.FullName == "" || account.Profile.Biography == "" {
		t.Fatalf("account = %#v", account)
	}
	settings, err := c.GetAccountSettings(context.Background())
	if err != nil || settings.AccountID != "123" {
		t.Fatalf("GetAccountSettings = %#v, %v", settings, err)
	}
	professional, err := c.GetProfessionalAccountState(context.Background())
	if err != nil || !professional.IsBusiness {
		t.Fatalf("GetProfessionalAccountState = %#v, %v", professional, err)
	}
}

func TestCollectUsersFromBloksTree(t *testing.T) {
	body := []byte("{\"payload\":[[\"com.bloks.render\",{\"user\":{\"pk\":\"42\",\"username\":\"blocked_one\"}}],[\"opt\",[{\"igid\":\"77\",\"username\":\"friend_two\"},{\"pk\":5,\"full_name\":\"no username\"}]]]}")
	users := collectUsers(body)
	if len(users) != 2 || users[0].ID != "42" || users[0].Username != "blocked_one" || users[1].ID != "77" {
		t.Fatalf("users = %#v", users)
	}
}

func TestBloksUsersUsesWebSessionAndAppID(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if !strings.HasPrefix(rec.path, webBloksPath) {
			t.Errorf("path = %q", rec.path)
		}
		return 200, "{\"payload\":[[{\"pk\":\"42\",\"username\":\"blocked_one\"}]]}"
	}}
	c := seededClient(t, transport)
	users, err := c.GetBlockedAccounts(context.Background())
	if err != nil || len(users) != 1 || users[0].Username != "blocked_one" {
		t.Fatalf("GetBlockedAccounts = %#v, %v", users, err)
	}
	reqs := transport.requests()
	if reqs[0].form.Get("lsd") != testLSD || reqs[0].form.Get("fb_dtsg") != testDTSG {
		t.Fatalf("bloks form lacks the page tokens: %v", reqs[0].form)
	}
	if reqs[0].header.Get("X-FB-LSD") != "" {
		t.Fatal("bloks request carried the GraphQL LSD header")
	}
}

func TestCollectNotificationsFromActivityFeed(t *testing.T) {
	data := json.RawMessage("{\"feed\":{\"edges\":[{\"node\":{\"id\":\"n1\",\"__typename\":\"ActivityStory\",\"user\":{\"pk\":\"9\",\"username\":\"liker\"},\"text\":\"liked your post\",\"timestamp\":1700000000}},{\"node\":{\"id\":\"n2\",\"user\":{\"pk\":\"10\",\"username\":\"other\"},\"timestamp\":1700000001}}]}}")
	ns := collectNotifications(data)
	if len(ns) != 2 || ns[0].ID != "n1" || ns[0].User.Username != "liker" || ns[0].Text != "liked your post" || ns[0].Timestamp != 1700000000 {
		t.Fatalf("notifications = %#v", ns)
	}
	if ns[1].User.Username != "other" {
		t.Fatalf("second = %#v", ns[1])
	}
}

func TestCollectPostsFromSavedConnection(t *testing.T) {
	data := json.RawMessage("{\"xdt_api__v1__saved_connection\":{\"edges\":[{\"node\":{\"media\":{\"pk\":\"7\",\"code\":\"ABC\",\"media_type\":1,\"caption\":{\"text\":\"x\"}}}}],\"page_info\":{\"end_cursor\":\"NEXT_SAVED\",\"has_next_page\":true}}}")
	raws, next, more := collectPostNodes(data)
	if len(raws) != 1 || !more || next != "NEXT_SAVED" {
		t.Fatalf("posts=%d next=%q more=%v", len(raws), next, more)
	}
	p, err := parsePost(raws[0])
	if err != nil || p.PK != "7" || p.Code != "ABC" {
		t.Fatalf("post = %#v, %v", p, err)
	}
}

func TestSavedPostsQueryAndCursor(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.form.Get("fb_api_req_friendly_name") != opSavedPosts.FriendlyName {
			t.Errorf("friendly = %q", rec.form.Get("fb_api_req_friendly_name"))
		}
		requests++
		if requests == 1 {
			return 200, "{\"data\":{\"edges\":[{\"node\":{\"media\":{\"pk\":\"7\",\"code\":\"ABC\",\"media_type\":1}}}],\"page_info\":{\"end_cursor\":\"NEXT_SAVED\",\"has_next_page\":true}}}"
		}
		if !strings.Contains(rec.form.Get("variables"), "\"after\":\"NEXT_SAVED\"") {
			t.Errorf("second page variables = %s", rec.form.Get("variables"))
		}
		return 200, "{\"data\":{\"edges\":[],\"page_info\":{\"end_cursor\":null,\"has_next_page\":false}}}"
	}}
	c := seededClient(t, transport)
	posts, cursor, err := collectPosts(context.Background(), c.GetSavedPosts().WithMaxPages(1))
	if err != nil || len(posts) != 1 || cursor == "" {
		t.Fatalf("first page = %d posts cursor=%q err=%v", len(posts), cursor, err)
	}
	second, _, err := collectPosts(context.Background(), c.GetSavedPosts().WithCursor(cursor).WithMaxPages(1))
	if err != nil || len(second) != 0 || requests != 2 {
		t.Fatalf("second page = %d err=%v requests=%d", len(second), err, requests)
	}
}
