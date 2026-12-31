package instagram

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

type webSession struct {
	lsd          string
	dtsg         string
	jazoest      string
	revision     string
	spinT        string
	spinB        string
	hasteSession string
	cavalryLID   string
	actorID      string
	deviceID     string
	sessionID    string

	mu    sync.Mutex
	reqID int64
	mutID int64
}

type graphqlRequest struct {
	Op         graphqlOperation
	MutationID int64
}

const (
	webGraphQLPath = "/api/graphql"
	webExplorePath = "/api/v1/discover/topical_explore/"
)

var (
	reLSD          = regexp.MustCompile("\\[\"LSD\",\\[\\],\\{\"token\":\"([^\"]+)\"\\}")
	reDTSG         = regexp.MustCompile("\\[\"DTSGInitialData\",\\[\\],\\{\"token\":\"([^\"]+)\"\\}")
	reRevision     = regexp.MustCompile("\"server_revision\":(\\d+)")
	reSpinT        = regexp.MustCompile("\"__spin_t\":(\\d+)")
	reSpinB        = regexp.MustCompile("\"__spin_b\":\"([^\"]+)\"")
	reHasteSession = regexp.MustCompile("\"haste_session\":\"([^\"]+)\"")
	reCavalryLID   = regexp.MustCompile("\"cavalry_get_lid\":\"([^\"]+)\"")
	reProfileID    = regexp.MustCompile("\"profile_id\":\"(\\d+)\"")
)

var reDeviceID = regexp.MustCompile("\"PolarisSiteData\",\\[\\],\\{[^\\n]{0,600}?\"device_id\":\"([0-9A-Fa-f-]{36})\"")

func (c *Client) bootstrapWebSession(ctx context.Context) error {
	c.webMu.Lock()
	web := c.web
	c.webMu.Unlock()
	if web != nil {
		return nil
	}
	c.waitForGap(ctx, false)
	body, err := c.fetchDocument(ctx, "/")
	if err != nil {
		return err
	}
	web, viewer, err := parseWebBootstrap(body)
	if err != nil {
		return err
	}
	c.webMu.Lock()
	if c.web == nil {
		c.web = web
	}
	if c.viewer == nil && viewer != nil {
		c.viewer = viewer
	}
	c.webMu.Unlock()
	return nil
}

func parseWebBootstrap(body []byte) (*webSession, *User, error) {
	html := string(body)
	find := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(html); m != nil {
			return m[1]
		}
		return ""
	}
	ws := &webSession{
		lsd:          find(reLSD),
		dtsg:         find(reDTSG),
		revision:     find(reRevision),
		spinT:        find(reSpinT),
		spinB:        find(reSpinB),
		hasteSession: find(reHasteSession),
		cavalryLID:   find(reCavalryLID),
		deviceID:     find(reDeviceID),
		sessionID:    newWebSessionID(),
	}
	if ws.lsd == "" && strings.Contains(html, "/accounts/login") {
		return nil, nil, fmt.Errorf("%w: bootstrap returned the login page", ErrSessionExpired)
	}
	if ws.lsd == "" || ws.dtsg == "" {
		return nil, nil, fmt.Errorf("%w: bootstrap document missing LSD/DTSG tokens", ErrUnexpectedResponse)
	}
	sum := 0
	for _, ch := range ws.dtsg {
		sum += int(ch)
	}
	ws.jazoest = "2" + strconv.Itoa(sum)
	if ws.spinB == "" {
		ws.spinB = "trunk"
	}
	var viewer *User
	if raw := moduleObject(html, "PolarisViewer"); len(raw) > 0 {
		var v struct {
			Data *struct {
				ID             string "json:\"id\""
				Username       string "json:\"username\""
				FullName       string "json:\"full_name\""
				Biography      string "json:\"biography\""
				IsPrivate      bool   "json:\"is_private\""
				ProfilePicURL  string "json:\"profile_pic_url\""
				ProfilePicHD   string "json:\"profile_pic_url_hd\""
				FBID           string "json:\"fbid\""
				IsBusiness     bool   "json:\"is_business_account\""
				IsProfessional bool   "json:\"is_professional_account\""
			} "json:\"data\""
		}
		if err := json.Unmarshal(raw, &v); err == nil && v.Data != nil && v.Data.ID != "" {
			d := v.Data
			ws.actorID = d.FBID
			viewer = &User{
				ID:              d.ID,
				Username:        d.Username,
				FullName:        d.FullName,
				Biography:       d.Biography,
				IsPrivate:       d.IsPrivate,
				ProfilePicURL:   d.ProfilePicURL,
				ProfilePicURLHD: d.ProfilePicHD,
				IsBusiness:      d.IsBusiness,
				IsProfessional:  d.IsProfessional,
				Raw:             raw,
			}
		}
	}
	return ws, viewer, nil
}

func moduleObject(html, module string) json.RawMessage {
	marker := "[\"" + module + "\",[],{"
	start := strings.Index(html, marker)
	if start < 0 {
		return nil
	}
	objStart := strings.Index(html[start:], "{") + start
	depth, inStr, esc := 0, false, false
	for i := objStart; i < len(html); i++ {
		ch := html[i]
		switch {
		case esc:
			esc = false
		case inStr && ch == '\\':
			esc = true
		case ch == '"':
			inStr = !inStr
		case inStr:
		case ch == '{':
			depth++
		case ch == '}':
			depth--
			if depth == 0 {
				return json.RawMessage(html[objStart : i+1])
			}
		}
	}
	return nil
}

func newWebSessionID() string {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func webNonce() string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 8)
	for i := range b {
		b[i] = chars[rand.IntN(len(chars))]
	}
	return string(b)
}

func (w *webSession) baseForm(reqID int64, route string) url.Values {
	form := url.Values{}
	set := func(k, v string) {
		if v != "" {
			form.Set(k, v)
		}
	}
	set("av", w.actorID)
	set("__d", "www")
	set("__user", "0")
	set("__a", "1")
	set("__req", strconv.FormatInt(reqID+2, 36))
	set("__hs", w.hasteSession)
	set("dpr", "2")
	set("__ccg", "EXCELLENT")
	set("__rev", w.revision)
	set("__hsi", w.cavalryLID)
	set("__comet_req", "7")
	set("fb_dtsg", w.dtsg)
	set("jazoest", w.jazoest)
	set("lsd", w.lsd)
	set("__spin_r", w.revision)
	set("__spin_b", w.spinB)
	set("__spin_t", w.spinT)
	set("__crn", route)
	set("fb_api_caller_class", "RelayModern")
	return form
}

func (w *webSession) nextRequest(isWrite bool) (int64, int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reqID++
	if isWrite {
		w.mutID++
		return w.reqID, w.mutID
	}
	return w.reqID, 0
}

func (c *Client) graphQLData(ctx context.Context, op graphqlOperation, vars map[string]any, isWrite bool, route string) (json.RawMessage, error) {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	varsJSON, err := json.Marshal(vars)
	if err != nil {
		return nil, fmt.Errorf("%w: encode variables: %v", ErrUnexpectedResponse, err)
	}
	data, err := c.graphQLOnce(ctx, op, varsJSON, isWrite, route)
	if err != nil && !isWrite && isStaleWebSession(err) {
		c.refreshWebSession()
		data, err = c.graphQLOnce(ctx, op, varsJSON, isWrite, route)
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (c *Client) graphQLOnce(ctx context.Context, op graphqlOperation, varsJSON []byte, isWrite bool, route string) (json.RawMessage, error) {
	if err := c.bootstrapWebSession(ctx); err != nil {
		return nil, err
	}
	c.webMu.Lock()
	w := c.web
	c.webMu.Unlock()
	if w == nil {
		return nil, fmt.Errorf("%w: web session unavailable", ErrUnexpectedResponse)
	}
	reqID, mutID := w.nextRequest(isWrite)
	form := w.baseForm(reqID, route)
	form.Set("fb_api_req_friendly_name", op.FriendlyName)
	form.Set("server_timestamps", "true")
	form.Set("variables", string(varsJSON))
	form.Set("doc_id", op.DocID)
	body, _, err := c.doRaw(ctx, http.MethodPost, webGraphQLPath, nil, &requestOptions{
		IsWrite:   isWrite,
		FormBody:  form,
		GraphQL:   &graphqlRequest{Op: op, MutationID: mutID},
		RouteName: route,
	})
	if err != nil {
		return nil, err
	}
	return extractGraphQLData(body)
}

func (c *Client) refreshWebSession() {
	c.webMu.Lock()
	c.web = nil
	c.webMu.Unlock()
}

func isStaleWebSession(err error) bool {
	if errors.Is(err, ErrCSRF) {
		return true
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	body := strings.ToLower(apiErr.Body)
	for _, word := range []string{"csrf", "dtsg", "lsd", "jazoest"} {
		if strings.Contains(body, word) {
			return true
		}
	}
	return false
}

func (c *Client) graphQL(ctx context.Context, op graphqlOperation, vars map[string]any, out any, isWrite bool, route string) error {
	data, err := c.graphQLData(ctx, op, vars, isWrite, route)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: decoding %s: %v", ErrUnexpectedResponse, op.FriendlyName, err)
	}
	return nil
}

func extractGraphQLData(body []byte) (json.RawMessage, error) {
	var env struct {
		Data json.RawMessage "json:\"data\""
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("%w: graphql envelope: %v", ErrUnexpectedResponse, err)
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		snippet := string(body)
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, fmt.Errorf("%w: graphql response without data: %s", ErrUnexpectedResponse, snippet)
	}
	return env.Data, nil
}

func (c *Client) fetchDocument(ctx context.Context, path string) ([]byte, error) {
	body, _, err := c.doRaw(ctx, http.MethodGet, path, nil, &requestOptions{Document: true, Referer: c.wwwHost + "/"})
	return body, err
}

type pageConnection struct {
	Edges    []json.RawMessage "json:\"edges\""
	PageInfo struct {
		EndCursor       string "json:\"end_cursor\""
		HasNextPage     bool   "json:\"has_next_page\""
		HasPreviousPage bool   "json:\"has_previous_page\""
	} "json:\"page_info\""
}

func (p pageConnection) cursor() (string, bool) {
	if !p.PageInfo.HasNextPage {
		return "", false
	}
	return p.PageInfo.EndCursor, true
}
