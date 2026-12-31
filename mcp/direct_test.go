package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	instagram "github.com/teslashibe/instagram-go"
	igmcp "github.com/teslashibe/instagram-go/mcp"
	"github.com/teslashibe/mcptool"
)

func directBootstrap(req *http.Request) (*http.Response, error) {
	b, err := os.ReadFile("../testdata/web/web_bootstrap.html")
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(string(b))), Request: req}, nil
}

func directInboxPage(ids ...string) string {
	edges := make([]string, 0, len(ids))
	for _, id := range ids {
		edges = append(edges, "{\"node\":{\"id\":\""+id+"\",\"as_ig_direct_thread\":{\"id\":\""+id+"\",\"thread_fbid\":\""+id+"\",\"thread_title\":\"T"+id+"\",\"is_group\":false,\"users\":[{\"igid\":\"9\"}]}}}")
	}
	return "{\"data\":{\"get_slide_mailbox_for_iris_subscription\":{\"threads_by_folder\":{\"edges\":[" + strings.Join(edges, ",") + "],\"page_info\":{\"end_cursor\":null,\"has_next_page\":false}}}}}"
}

const directThreadPage = "{\"data\":{\"get_slide_thread_nullable\":{\"as_ig_direct_thread\":{\"id\":\"A\",\"thread_fbid\":\"A\",\"slide_messages\":{\"edges\":[{\"node\":{\"message_id\":\"m1\",\"content_type\":\"TEXT\",\"text_body\":\"x\",\"timestamp_ms\":\"1\",\"sender\":{\"igid\":\"9\"}}}],\"page_info\":{\"start_cursor\":\"S\",\"end_cursor\":\"E\",\"has_next_page\":true}}}}}}"

func TestDirectToolsRegisteredAndSendIsSeparatelyClassified(t *testing.T) {
	for _, name := range []string{"instagram_get_direct_inbox", "instagram_get_direct_thread", "instagram_send_direct_text"} {
		findTool(t, name)
	}
	count := 0
	for _, tool := range (igmcp.Provider{}).Tools() {
		if strings.HasPrefix(tool.Name, "instagram_get_direct") || tool.Name == "instagram_send_direct_text" {
			count++
		}
	}
	if count != 3 {
		t.Fatalf("direct tools = %d, want 3", count)
	}
}

func TestDirectSendRequiresConfirmationRecipientAndTextWithoutHTTP(t *testing.T) {
	requests := 0
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		requests++
		return mcpJSONResponse(req, http.StatusOK, "{}"), nil
	})
	tool := findTool(t, "instagram_send_direct_text")
	for _, input := range []string{
		"{\"text\":\"hi\",\"confirm_send\":true}",
		"{\"recipient_id\":\"1\",\"confirm_send\":true}",
		"{\"recipient_id\":\"1\",\"text\":\"hi\"}",
	} {
		if _, err := tool.Invoke(context.Background(), client, json.RawMessage(input)); err == nil {
			t.Fatalf("input %s accepted", input)
		}
	}
	if requests != 0 {
		t.Fatalf("validation made %d requests", requests)
	}
}

func TestDirectInboxMCPPartialPageCursorDoesNotSkipItems(t *testing.T) {
	var requests int
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		requests++
		_ = req.ParseForm()
		if req.PostFormValue("fb_api_req_friendly_name") != "PolarisDirectInboxQuery" {
			t.Errorf("unexpected operation %s", req.PostFormValue("fb_api_req_friendly_name"))
		}
		return mcpJSONResponse(req, http.StatusOK, directInboxPage("1", "2", "3")), nil
	})
	tool := findTool(t, "instagram_get_direct_inbox")
	firstRaw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"limit\":2}"))
	if err != nil {
		t.Fatal(err)
	}
	first := firstRaw.(mcptool.Page[*instagram.DirectThread])
	if len(first.Items) != 2 || first.NextCursor == "" || !first.Truncated {
		t.Fatalf("first = %#v", first)
	}
	input, _ := json.Marshal(map[string]any{"limit": 2, "cursor": first.NextCursor})
	secondRaw, err := tool.Invoke(context.Background(), client, input)
	if err != nil {
		t.Fatal(err)
	}
	second := secondRaw.(mcptool.Page[*instagram.DirectThread])
	if len(second.Items) != 1 || second.Items[0].ID != "3" || second.NextCursor != "" {
		t.Fatalf("second = %#v", second)
	}
	if requests != 2 {
		t.Fatalf("requests=%d, want replay plus resume", requests)
	}
}

func TestDirectThreadMCPRejectsCrossThreadCursorWithoutHTTP(t *testing.T) {
	requests := 0
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		requests++
		_ = req.ParseForm()
		return mcpJSONResponse(req, http.StatusOK, directThreadPage), nil
	})
	tool := findTool(t, "instagram_get_direct_thread")
	firstRaw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"thread_id\":\"A\",\"limit\":1}"))
	if err != nil {
		t.Fatal(err)
	}
	first := firstRaw.(mcptool.Page[*instagram.DirectItem])
	if len(first.Items) != 1 || first.NextCursor == "" {
		t.Fatalf("first = %#v", first)
	}
	input, _ := json.Marshal(map[string]any{"thread_id": "B", "limit": 1, "cursor": first.NextCursor})
	_, err = tool.Invoke(context.Background(), client, input)
	if err == nil || !strings.Contains(err.Error(), "thread mismatch") {
		t.Fatalf("cross-thread cursor error = %v", err)
	}
	if requests != 1 {
		t.Fatalf("cross-thread resume made %d requests, want 1", requests)
	}
}

func TestDirectToolsReturnStructuredChallengeRateAndAuthErrors(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusUnauthorized, "{\"message\":\"login_required\",\"status\":\"fail\"}", "credential_expired"},
		{http.StatusBadRequest, "{\"message\":\"feedback_required\",\"is_spam\":true,\"status\":\"fail\"}", "rate_limited"},
	} {
		client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet && req.URL.Path == "/" {
				return directBootstrap(req)
			}
			return mcpJSONResponse(req, tt.status, tt.body), nil
		})
		_, err := findTool(t, "instagram_get_direct_inbox").Invoke(context.Background(), client, json.RawMessage("{\"limit\":1}"))
		var toolErr *mcptool.Error
		if !errors.As(err, &toolErr) || toolErr.Code != tt.want {
			t.Fatalf("status %d: err = %v, want code %s", tt.status, err, tt.want)
		}
	}
}

func TestDirectSendStructuredErrorIncludesClientContext(t *testing.T) {
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		_ = req.ParseForm()
		if req.PostFormValue("fb_api_req_friendly_name") == "PolarisDirectInboxQuery" {
			return mcpJSONResponse(req, http.StatusOK, directInboxPage("5")), nil
		}
		return mcpJSONResponse(req, http.StatusUnauthorized, "{\"message\":\"login_required\",\"status\":\"fail\"}"), nil
	})
	tool := findTool(t, "instagram_send_direct_text")
	_, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"recipient_id\":\"9\",\"text\":\"hi\",\"confirm_send\":true}"))
	var toolErr *mcptool.Error
	if !errors.As(err, &toolErr) || toolErr.Code != "credential_expired" {
		t.Fatalf("err = %v", err)
	}
	if ctx, _ := toolErr.Data["client_context"].(string); ctx == "" {
		t.Fatalf("data = %#v, want the client context", toolErr.Data)
	}
}

func TestDirectSendMissingItemIDIsStructured(t *testing.T) {
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		_ = req.ParseForm()
		if req.PostFormValue("fb_api_req_friendly_name") == "PolarisDirectInboxQuery" {
			return mcpJSONResponse(req, http.StatusOK, directInboxPage("5")), nil
		}
		return mcpJSONResponse(req, http.StatusOK, "{\"data\":{\"xig_direct_message_send\":{}}}"), nil
	})
	tool := findTool(t, "instagram_send_direct_text")
	raw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"recipient_id\":\"9\",\"text\":\"hi\",\"confirm_send\":true}"))
	if err != nil {
		t.Fatalf("a send without a message id is uncertain, not an error: %v", err)
	}
	result := raw.(map[string]any)["send"].(*instagram.DirectSendResult)
	if result.ItemID != "" || result.ClientContext == "" || result.ThreadID != "5" {
		t.Fatalf("result = %#v", result)
	}
}

func TestDirectSendReturnsMessageID(t *testing.T) {
	client := newMCPClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && req.URL.Path == "/" {
			return directBootstrap(req)
		}
		_ = req.ParseForm()
		if req.PostFormValue("fb_api_req_friendly_name") == "PolarisDirectInboxQuery" {
			return mcpJSONResponse(req, http.StatusOK, directInboxPage("5")), nil
		}
		return mcpJSONResponse(req, http.StatusOK, "{\"data\":{\"xig_direct_message_send\":{\"message_id\":\"mid.1\"}}}"), nil
	})
	tool := findTool(t, "instagram_send_direct_text")
	raw, err := tool.Invoke(context.Background(), client, json.RawMessage("{\"recipient_id\":\"9\",\"text\":\"hi\",\"confirm_send\":true}"))
	if err != nil {
		t.Fatal(err)
	}
	send := raw.(map[string]any)["send"].(*instagram.DirectSendResult)
	if send.ItemID != "mid.1" {
		t.Fatalf("send = %#v", send)
	}
}
