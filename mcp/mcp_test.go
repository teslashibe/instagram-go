package mcp_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	instagram "github.com/teslashibe/instagram-go"
	igmcp "github.com/teslashibe/instagram-go/mcp"
	"github.com/teslashibe/mcptool"
)

func TestEveryClientMethodIsWrappedOrExcluded(t *testing.T) {
	rep := mcptool.Coverage(
		reflect.TypeOf(&instagram.Client{}),
		igmcp.Provider{}.Tools(),
		igmcp.Excluded,
	)
	if len(rep.Missing) > 0 {
		t.Fatalf("methods missing MCP exposure (add a tool or list in excluded.go): %v", rep.Missing)
	}
	if len(rep.UnknownExclusions) > 0 {
		t.Fatalf("excluded.go references methods that don't exist on *Client (rename?): %v", rep.UnknownExclusions)
	}
	if len(rep.Wrapped)+len(rep.Excluded) == 0 {
		t.Fatal("no wrapped or excluded methods detected — coverage helper is mis-configured")
	}
}

func TestToolsValidate(t *testing.T) {
	if err := mcptool.ValidateTools(igmcp.Provider{}.Tools()); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformName(t *testing.T) {
	if got := (igmcp.Provider{}).Platform(); got != "instagram" {
		t.Errorf("Platform() = %q, want instagram", got)
	}
}

func TestToolsHaveInstagramPrefix(t *testing.T) {
	for _, tool := range (igmcp.Provider{}).Tools() {
		if !strings.HasPrefix(tool.Name, "instagram_") {
			t.Errorf("tool %q lacks instagram_ prefix", tool.Name)
		}
	}
}

func TestAccountAdministrationToolsAreNarrowAndConfirmed(t *testing.T) {
	readTools := []string{
		"instagram_get_current_account", "instagram_get_account_settings", "instagram_get_professional_account_state",
	}
	for _, name := range readTools {
		if tool := findTool(t, name); tool.WrapsMethod == "" {
			t.Fatalf("%s is not registered", name)
		}
	}
	for _, name := range []string{
		"instagram_update_profile_fields", "instagram_set_privacy", "instagram_update_professional_settings",
	} {
		tool := findTool(t, name)
		properties, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s properties = %#v", name, tool.InputSchema["properties"])
		}
		for _, field := range []string{"expected_account_id", "before", "after", "confirm"} {
			if _, ok := properties[field]; !ok {
				t.Errorf("%s schema lacks %q", name, field)
			}
		}
		raw, _ := json.Marshal(tool.InputSchema)
		for _, forbidden := range []string{"password", "email", "phone", "two_factor", "deactivation", "deletion", "ownership"} {
			if strings.Contains(strings.ToLower(string(raw)), forbidden) {
				t.Errorf("%s schema contains excluded capability %q: %s", name, forbidden, raw)
			}
		}
	}
}

func TestAccountAdministrationMutationSchemasRequireNestedMembers(t *testing.T) {
	tests := []struct {
		tool    string
		members []any
	}{
		{tool: "instagram_update_profile_fields", members: []any{"full_name", "biography", "external_url"}},
		{tool: "instagram_update_professional_settings", members: []any{"category_id", "display_category"}},
	}

	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			properties, ok := findTool(t, tt.tool).InputSchema["properties"].(map[string]any)
			if !ok {
				t.Fatalf("tool properties are missing")
			}
			for _, transition := range []string{"before", "after"} {
				nested, ok := properties[transition].(map[string]any)
				if !ok {
					t.Fatalf("%s schema = %#v", transition, properties[transition])
				}
				if got, ok := nested["required"].([]any); !ok || !reflect.DeepEqual(got, tt.members) {
					t.Fatalf("%s required fields = %#v, want %#v", transition, nested["required"], tt.members)
				}
			}
		})
	}
}

func TestAccountAdministrationToolsReturnStructuredSafetyErrors(t *testing.T) {
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		return mcpJSONResponse(req, http.StatusOK, `{}`), nil
	})
	_, err := findTool(t, "instagram_set_privacy").Invoke(context.Background(), client, json.RawMessage(`{
		"expected_account_id":"viewer","before":true,"after":false,"confirm":false
	}`))
	var toolErr *mcptool.Error
	if !errors.As(err, &toolErr) || toolErr.Code != "precondition_failed" || toolErr.Retryable {
		t.Fatalf("error = %#v", err)
	}
}

func TestAccountAdministrationToolsRejectOmittedTransitionsWithoutHTTP(t *testing.T) {
	tests := []struct {
		name string
		tool string
		body string
		want string
	}{
		{
			name: "profile before", tool: "instagram_update_profile_fields", want: "before",
			body: `{"expected_account_id":"viewer","after":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "profile after", tool: "instagram_update_profile_fields", want: "after",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "privacy before", tool: "instagram_set_privacy", want: "before",
			body: `{"expected_account_id":"viewer","after":false,"confirm":true}`,
		},
		{
			name: "privacy after", tool: "instagram_set_privacy", want: "after",
			body: `{"expected_account_id":"viewer","before":false,"confirm":true}`,
		},
		{
			name: "professional before", tool: "instagram_update_professional_settings", want: "before",
			body: `{"expected_account_id":"viewer","after":{"category_id":"1001","display_category":false},"confirm":true}`,
		},
		{
			name: "professional after", tool: "instagram_update_professional_settings", want: "after",
			body: `{"expected_account_id":"viewer","before":{"category_id":"1001","display_category":false},"confirm":true}`,
		},
		{
			name: "profile null before", tool: "instagram_update_profile_fields", want: "before",
			body: `{"expected_account_id":"viewer","before":null,"after":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "professional null before", tool: "instagram_update_professional_settings", want: "before",
			body: `{"expected_account_id":"viewer","before":null,"after":{"category_id":"1001","display_category":false},"confirm":true}`,
		},
		{
			name: "profile nested before full name", tool: "instagram_update_profile_fields", want: "before.full_name",
			body: `{"expected_account_id":"viewer","before":{"biography":"Bio","external_url":""},"after":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested before biography", tool: "instagram_update_profile_fields", want: "before.biography",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","external_url":""},"after":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested before external URL", tool: "instagram_update_profile_fields", want: "before.external_url",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio"},"after":{"full_name":"Name","biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested after full name", tool: "instagram_update_profile_fields", want: "after.full_name",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio","external_url":""},"after":{"biography":"Bio","external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested after biography", tool: "instagram_update_profile_fields", want: "after.biography",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio","external_url":""},"after":{"full_name":"Name","external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested null after biography", tool: "instagram_update_profile_fields", want: "after.biography",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio","external_url":""},"after":{"full_name":"Name","biography":null,"external_url":""},"confirm":true}`,
		},
		{
			name: "profile nested after external URL", tool: "instagram_update_profile_fields", want: "after.external_url",
			body: `{"expected_account_id":"viewer","before":{"full_name":"Name","biography":"Bio","external_url":""},"after":{"full_name":"Name","biography":"Bio"},"confirm":true}`,
		},
		{
			name: "professional nested before category ID", tool: "instagram_update_professional_settings", want: "before.category_id",
			body: `{"expected_account_id":"viewer","before":{"display_category":false},"after":{"category_id":"1001","display_category":false},"confirm":true}`,
		},
		{
			name: "professional nested before display category", tool: "instagram_update_professional_settings", want: "before.display_category",
			body: `{"expected_account_id":"viewer","before":{"category_id":"1001"},"after":{"category_id":"1001","display_category":false},"confirm":true}`,
		},
		{
			name: "professional nested after category ID", tool: "instagram_update_professional_settings", want: "after.category_id",
			body: `{"expected_account_id":"viewer","before":{"category_id":"1001","display_category":false},"after":{"display_category":false},"confirm":true}`,
		},
		{
			name: "professional nested after display category", tool: "instagram_update_professional_settings", want: "after.display_category",
			body: `{"expected_account_id":"viewer","before":{"category_id":"1001","display_category":false},"after":{"category_id":"1001"},"confirm":true}`,
		},
		{
			name: "professional nested null after display category", tool: "instagram_update_professional_settings", want: "after.display_category",
			body: `{"expected_account_id":"viewer","before":{"category_id":"1001","display_category":false},"after":{"category_id":"1001","display_category":null},"confirm":true}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
				requests++
				return mcpJSONResponse(req, http.StatusOK, `{}`), nil
			})
			_, err := findTool(t, tt.tool).Invoke(context.Background(), client, json.RawMessage(tt.body))
			var toolErr *mcptool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != "precondition_failed" || toolErr.Retryable {
				t.Fatalf("error = %#v", err)
			}
			if got := toolErr.Data["field"]; got != tt.want {
				t.Fatalf("precondition field = %#v, want %q", got, tt.want)
			}
			if requests != 0 {
				t.Fatalf("omitted transition made %d HTTP requests", requests)
			}
		})
	}
}

func TestAccountAdministrationReadToolsReturnStructuredIdentityErrors(t *testing.T) {
	tests := []struct {
		name, body, code string
		status           int
	}{
		{name: "expired credentials", status: http.StatusUnauthorized, body: `{"message":"login_required","status":"fail"}`, code: "credential_expired"},
		{name: "challenge", status: http.StatusOK, body: `{"message":"challenge_required","status":"fail"}`, code: "challenge_required"},
		{name: "account mismatch", status: http.StatusOK, body: `{"user":{"pk":"other","username":"burner","full_name":"","biography":"","external_url":"","is_private":true,"is_professional_account":false,"is_business":false,"account_type":1,"category_id":"0","category_name":"","should_show_category":false},"status":"ok"}`, code: "account_mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
				return mcpJSONResponse(req, tt.status, tt.body), nil
			})
			_, err := findTool(t, "instagram_get_current_account").Invoke(context.Background(), client, json.RawMessage(`{}`))
			var toolErr *mcptool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != tt.code || toolErr.Retryable {
				t.Fatalf("error = %#v", err)
			}
		})
	}
}

type mcpRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn mcpRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func newMCPClient(t *testing.T, fn mcpRoundTripFunc) *instagram.Client {
	t.Helper()
	client, err := instagram.New(
		instagram.Cookies{SessionID: "session", CSRFToken: "csrf", DSUserID: "viewer"},
		instagram.WithHTTPClient(&http.Client{Transport: fn}),
		instagram.WithSkipSessionValidation(),
		instagram.WithMinRequestGap(0),
		instagram.WithMinWriteGap(0),
		instagram.WithRetry(1, 0),
	)
	if err != nil {
		t.Fatalf("instagram.New: %v", err)
	}
	return client
}

func mcpJSONResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func findTool(t *testing.T, name string) mcptool.Tool {
	t.Helper()
	for _, tool := range (igmcp.Provider{}).Tools() {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("tool %q is not registered", name)
	return mcptool.Tool{}
}

func TestKeywordSearchToolsRegisteredWithTypedInputs(t *testing.T) {
	for _, name := range []string{"instagram_search_posts", "instagram_search_reels"} {
		tool := findTool(t, name)
		if len(tool.Description) > 120 {
			t.Errorf("%s description has %d chars", name, len(tool.Description))
		}
		properties, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s schema properties = %#v", name, tool.InputSchema["properties"])
		}
		for _, field := range []string{"query", "limit", "cursor"} {
			if _, ok := properties[field]; !ok {
				t.Errorf("%s schema lacks %q: %#v", name, field, properties)
			}
		}
		required, _ := tool.InputSchema["required"].([]any)
		if !reflect.DeepEqual(required, []any{"query"}) {
			t.Errorf("%s required fields = %#v, want [query]", name, required)
		}
	}

	blended := findTool(t, "instagram_search")
	if blended.WrapsMethod != "Search" ||
		blended.Description != "Run an Instagram top-search for users, hashtags, and places matching a query" {
		t.Errorf("existing instagram_search changed: %#v", blended)
	}
}

func mcpIsBootstrap(req *http.Request) bool {
	return req.Method == http.MethodGet && req.URL.Path == "/"
}

func mcpBootstrapResponse(req *http.Request) (*http.Response, error) {
	b, err := os.ReadFile("../testdata/web/web_bootstrap.html")
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(string(b))),
		Request:    req,
	}, nil
}

func mcpFormVariables(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	if req.Method != http.MethodPost || req.URL.Path != "/api/graphql" {
		t.Errorf("unexpected request: %s %s", req.Method, req.URL)
	}
	if err := req.ParseForm(); err != nil {
		t.Fatalf("parse form: %v", err)
	}
	if req.PostFormValue("fb_api_req_friendly_name") != "PolarisKeywordSearchExplorePageRelayQuery" {
		t.Errorf("friendly name = %q", req.PostFormValue("fb_api_req_friendly_name"))
	}
	var vars map[string]any
	if err := json.Unmarshal([]byte(req.PostFormValue("variables")), &vars); err != nil {
		t.Fatalf("variables: %v", err)
	}
	return vars
}

func serpItem(pk string) string {
	return fmt.Sprintf("{\"pk\":\"%s\",\"id\":\"%s_9\",\"code\":\"POST%s\",\"media_type\":1,\"product_type\":\"feed\",\"user\":{\"pk\":\"9\",\"username\":\"creator\"}}", pk, pk, pk)
}

func reelItem(pk string) string {
	return fmt.Sprintf("{\"pk\":\"%s\",\"id\":\"%s_9\",\"code\":\"REEL%s\",\"media_type\":2,\"product_type\":\"clips\",\"user\":{\"pk\":\"9\",\"username\":\"creator\"}}", pk, pk, pk)
}

func serpPage(items []string, nextCursor string, hasMore bool) string {
	return fmt.Sprintf("{\"data\":{\"xdt_fbsearch__top_serp_graphql\":{\"edges\":[{\"node\":{\"__typename\":\"XDTTopSerpMediaGridUnit\",\"items\":[%s]}}],\"page_info\":{\"end_cursor\":\"%s\",\"has_next_page\":%t}}}}",
		strings.Join(items, ","), nextCursor, hasMore)
}

func TestSearchPostsToolReturnsMediaIDsAndResumesCursor(t *testing.T) {
	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if mcpIsBootstrap(req) {
			return mcpBootstrapResponse(req)
		}
		requests++
		vars := mcpFormVariables(t, req)
		if vars["query"] != "coffee" {
			t.Errorf("query = %v, want coffee", vars["query"])
		}
		switch requests {
		case 1:
			if _, hasAfter := vars["after"]; hasAfter {
				t.Errorf("first page carried after: %v", vars["after"])
			}
			return mcpJSONResponse(req, http.StatusOK, serpPage([]string{serpItem("3925989427651196285")}, "NEXT_1", true)), nil
		case 2:
			if vars["after"] != "NEXT_1" {
				t.Errorf("second page after = %v", vars["after"])
			}
			return mcpJSONResponse(req, http.StatusOK, serpPage([]string{serpItem("102")}, "", false)), nil
		default:
			t.Fatalf("unexpected request %d", requests)
			return nil, nil
		}
	})
	tool := findTool(t, "instagram_search_posts")

	firstRaw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"query\":\" coffee \",\"limit\":12}"))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	first, ok := firstRaw.(mcptool.Page[*instagram.Post])
	if !ok {
		t.Fatalf("first page type = %T", firstRaw)
	}
	if len(first.Items) != 1 || first.Items[0].PK != "3925989427651196285" || first.Items[0].ID != "3925989427651196285_9" {
		t.Fatalf("first page media identifiers = %#v", first.Items)
	}
	if first.NextCursor == "" {
		t.Fatal("first page has no next_cursor")
	}
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal first page: %v", err)
	}
	if !strings.Contains(string(encoded), "\"pk\":\"3925989427651196285\"") || !strings.Contains(string(encoded), "\"next_cursor\":") {
		t.Fatalf("first page JSON lacks media ID or cursor: %s", encoded)
	}

	secondInput, err := json.Marshal(map[string]any{
		"query": "coffee", "limit": 12, "cursor": first.NextCursor,
	})
	if err != nil {
		t.Fatalf("marshal second input: %v", err)
	}
	secondRaw, err := tool.Invoke(context.Background(), client, secondInput)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	second, ok := secondRaw.(mcptool.Page[*instagram.Post])
	if !ok {
		t.Fatalf("second page type = %T", secondRaw)
	}
	if len(second.Items) != 1 || second.Items[0].PK != "102" || second.NextCursor != "" {
		t.Fatalf("second page = %#v", second)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want 2", requests)
	}
}

func TestSearchPostsToolRejectsCrossQueryCursorsWithoutHTTP(t *testing.T) {
	tests := []struct {
		name  string
		limit int
		items []string
	}{
		{name: "SDK continuation cursor", limit: 12, items: []string{serpItem("1")}},
		{name: "MCP partial-page cursor", limit: 1, items: []string{serpItem("1"), serpItem("2")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
				if mcpIsBootstrap(req) {
					return mcpBootstrapResponse(req)
				}
				requests++
				return mcpJSONResponse(req, http.StatusOK, serpPage(tt.items, "NEXT_1", true)), nil
			})
			tool := findTool(t, "instagram_search_posts")

			firstInput, err := json.Marshal(map[string]any{"query": "coffee", "limit": tt.limit})
			if err != nil {
				t.Fatalf("marshal first input: %v", err)
			}
			firstRaw, err := tool.Invoke(context.Background(), client, firstInput)
			if err != nil {
				t.Fatalf("first page: %v", err)
			}
			first := firstRaw.(mcptool.Page[*instagram.Post])
			if first.NextCursor == "" {
				t.Fatal("first page has no next_cursor")
			}

			mismatchedInput, err := json.Marshal(map[string]any{
				"query": "tea", "limit": tt.limit, "cursor": first.NextCursor,
			})
			if err != nil {
				t.Fatalf("marshal mismatched input: %v", err)
			}
			_, err = tool.Invoke(context.Background(), client, mismatchedInput)
			if err == nil || (!strings.Contains(err.Error(), "cursor query mismatch") && !strings.Contains(err.Error(), "cursor bound to")) {
				t.Fatalf("error = %v, want a cursor query mismatch", err)
			}
			if requests != 1 {
				t.Fatalf("cross-query resume made %d requests, want 1 initial request only", requests)
			}
		})
	}
}

func TestSearchPostsToolLimitCursorDoesNotSkipPageRemainder(t *testing.T) {
	medias := make([]string, 24)
	for i := range medias {
		medias[i] = serpItem(fmt.Sprintf("%d", i+1))
	}
	firstPageBody := serpPage(medias, "NEXT_1", true)
	lastPageBody := serpPage([]string{serpItem("25")}, "", false)

	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if mcpIsBootstrap(req) {
			return mcpBootstrapResponse(req)
		}
		requests++
		vars := mcpFormVariables(t, req)
		after, _ := vars["after"].(string)
		switch after {
		case "":
			return mcpJSONResponse(req, http.StatusOK, firstPageBody), nil
		case "NEXT_1":
			return mcpJSONResponse(req, http.StatusOK, lastPageBody), nil
		default:
			t.Fatalf("unexpected cursor: %v", after)
			return nil, nil
		}
	})
	tool := findTool(t, "instagram_search_posts")

	firstRaw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"query\":\"coffee\",\"limit\":12}"))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	first := firstRaw.(mcptool.Page[*instagram.Post])
	if len(first.Items) != 12 || first.Items[0].PK != "1" || first.Items[11].PK != "12" {
		t.Fatalf("first page identifiers = %#v", first.Items)
	}
	if first.NextCursor == "" || !first.Truncated {
		t.Fatalf("first page continuation = %#v", first)
	}

	secondInput, err := json.Marshal(map[string]any{
		"query": "coffee", "limit": 12, "cursor": first.NextCursor,
	})
	if err != nil {
		t.Fatalf("marshal second input: %v", err)
	}
	secondRaw, err := tool.Invoke(context.Background(), client, secondInput)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	second := secondRaw.(mcptool.Page[*instagram.Post])
	if len(second.Items) != 12 || second.Items[0].PK != "13" || second.Items[11].PK != "24" || second.NextCursor == "" || second.Truncated {
		t.Fatalf("second page = %#v", second)
	}

	thirdInput, err := json.Marshal(map[string]any{
		"query": "coffee", "limit": 12, "cursor": second.NextCursor,
	})
	if err != nil {
		t.Fatalf("marshal third input: %v", err)
	}
	thirdRaw, err := tool.Invoke(context.Background(), client, thirdInput)
	if err != nil {
		t.Fatalf("third page: %v", err)
	}
	third := thirdRaw.(mcptool.Page[*instagram.Post])
	if len(third.Items) != 1 || third.Items[0].PK != "25" || third.NextCursor != "" || third.Truncated {
		t.Fatalf("third page = %#v", third)
	}
	if requests != 3 {
		t.Fatalf("requests = %d, want 3", requests)
	}
}

func TestSearchReelsToolReturnsEmptyList(t *testing.T) {
	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if mcpIsBootstrap(req) {
			return mcpBootstrapResponse(req)
		}
		requests++
		_ = mcpFormVariables(t, req)
		return mcpJSONResponse(req, http.StatusOK, serpPage(nil, "", false)), nil
	})

	raw, err := findTool(t, "instagram_search_reels").Invoke(
		context.Background(), client, json.RawMessage("{\"query\":\"coffee\",\"limit\":5}"),
	)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	page, ok := raw.(mcptool.Page[*instagram.Post])
	if !ok {
		t.Fatalf("page type = %T", raw)
	}
	if page.Items == nil || len(page.Items) != 0 || page.NextCursor != "" {
		t.Fatalf("empty page = %#v", page)
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}
	if !strings.Contains(string(encoded), "\"items\":[]") {
		t.Fatalf("empty page JSON = %s, want items array", encoded)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}

func TestSearchReelsToolTruncatesFirstPageWithoutContinuation(t *testing.T) {
	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if mcpIsBootstrap(req) {
			return mcpBootstrapResponse(req)
		}
		requests++
		vars := mcpFormVariables(t, req)
		if vars["query"] != "coffee" {
			t.Errorf("query = %v, want normalized query coffee", vars["query"])
		}
		return mcpJSONResponse(req, http.StatusOK, serpPage([]string{reelItem("1"), reelItem("2"), reelItem("3")}, "UNPROVEN_CONTINUATION", true)), nil
	})

	raw, err := findTool(t, "instagram_search_reels").Invoke(
		context.Background(), client, json.RawMessage("{\"query\":\" coffee \",\"limit\":2}"),
	)
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	page := raw.(mcptool.Page[*instagram.Post])
	if len(page.Items) != 2 || page.Items[0].PK != "1" || page.Items[1].PK != "2" {
		t.Fatalf("page items = %#v, want first two ranked reels", page.Items)
	}
	if !page.Truncated || page.NextCursor != "" {
		t.Fatalf("terminal truncated page = %#v, want truncated with no continuation", page)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want one request", requests)
	}
}

func TestSearchReelsToolRejectsCursorsWithoutHTTP(t *testing.T) {
	legacyPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"offset":1}`))
	tests := []struct {
		name   string
		query  string
		cursor string
	}{
		{name: "same-query legacy replay", query: "coffee", cursor: "mcp-search-v1." + legacyPayload},
		{name: "cross-query legacy replay", query: "tea", cursor: "mcp-search-v1." + legacyPayload},
		{name: "malformed prefixed cursor", query: "coffee", cursor: "mcp-search-v1.not-base64!"},
		{name: "arbitrary non-prefixed cursor", query: "coffee", cursor: "arbitrary-cursor"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
				requests++
				return mcpJSONResponse(req, http.StatusOK, `{}`), nil
			})
			input, err := json.Marshal(map[string]any{
				"query": tt.query, "limit": 1, "cursor": tt.cursor,
			})
			if err != nil {
				t.Fatalf("marshal input: %v", err)
			}

			_, err = findTool(t, "instagram_search_reels").Invoke(context.Background(), client, input)
			var toolErr *mcptool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != "invalid_input" || !strings.Contains(toolErr.Message, "cursor") {
				t.Fatalf("error = %v, want structured invalid cursor error", err)
			}
			if requests != 0 {
				t.Fatalf("cursor validation made %d HTTP requests, want zero", requests)
			}
		})
	}
}

func TestSearchPostsToolRejectsInvalidCursorsWithoutHTTP(t *testing.T) {
	legacyPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"offset":1}`))
	emptyPageCursor := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"offset":1,"page_cursor":""}`))
	whitespacePageCursor := base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"offset":1,"page_cursor":" \t\n"}`))
	tests := []struct {
		name   string
		query  string
		cursor string
	}{
		{name: "offset without page_cursor", query: "coffee", cursor: "mcp-search-v1." + legacyPayload},
		{name: "empty page_cursor", query: "coffee", cursor: "mcp-search-v1." + emptyPageCursor},
		{name: "whitespace page_cursor", query: "coffee", cursor: "mcp-search-v1." + whitespacePageCursor},
		{name: "malformed prefixed cursor", query: "coffee", cursor: "mcp-search-v1.not-base64!"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
				requests++
				return mcpJSONResponse(req, http.StatusOK, `{}`), nil
			})
			input, err := json.Marshal(map[string]any{
				"query": tt.query, "limit": 1, "cursor": tt.cursor,
			})
			if err != nil {
				t.Fatalf("marshal input: %v", err)
			}

			_, err = findTool(t, "instagram_search_posts").Invoke(context.Background(), client, input)
			var toolErr *mcptool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != "invalid_input" || !strings.Contains(toolErr.Message, "cursor") {
				t.Fatalf("error = %v, want structured invalid cursor error", err)
			}
			if requests != 0 {
				t.Fatalf("cursor validation made %d HTTP requests, want zero", requests)
			}
		})
	}
}

func TestKeywordSearchToolsRejectMissingQueryWithoutHTTP(t *testing.T) {
	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		requests++
		return mcpJSONResponse(req, http.StatusOK, `{}`), nil
	})

	for _, name := range []string{"instagram_search_posts", "instagram_search_reels"} {
		t.Run(name, func(t *testing.T) {
			_, err := findTool(t, name).Invoke(context.Background(), client, json.RawMessage(`{}`))
			var toolErr *mcptool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != "invalid_input" {
				t.Fatalf("error = %v, want structured invalid_input", err)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("missing queries made %d HTTP requests", requests)
	}
}

func TestSearchPostsToolReturnsStructuredExpiredSessionError(t *testing.T) {
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		response := mcpJSONResponse(req, http.StatusFound, `{"message":"login_required","status":"fail"}`)
		response.Header.Set("Location", "https://www.instagram.com/accounts/login/")
		return response, nil
	})

	_, err := findTool(t, "instagram_search_posts").Invoke(
		context.Background(), client, json.RawMessage(`{"query":"coffee"}`),
	)
	var toolErr *mcptool.Error
	if !errors.As(err, &toolErr) {
		t.Fatalf("error = %v, want structured MCP error", err)
	}
	if toolErr.Code != "credential_expired" || toolErr.Retryable {
		t.Fatalf("structured error = %#v", toolErr)
	}
}
