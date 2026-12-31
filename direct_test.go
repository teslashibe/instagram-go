package instagram

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const directInboxJSON = "{" +
	"\"data\":{\"get_slide_mailbox_for_iris_subscription\":{\"threads_by_folder\":{" +
	"\"edges\":[{\"cursor\":\"C1\",\"node\":{\"__typename\":\"x\",\"id\":\"500\",\"as_ig_direct_thread\":{" +
	"\"id\":\"500\",\"thread_fbid\":\"500\",\"thread_title\":\"Brendan Playford\",\"is_group\":false,\"is_muted\":false," +
	"\"last_activity_timestamp_ms\":\"1798755500130\",\"users\":[{\"igid\":\"100000000000000000\",\"id\":\"1\",\"user_dict\":{\"username\":\"viewer\"}}]," +
	"\"usersWithoutViewer\":[{\"igid\":\"777\",\"user_dict\":{\"username\":\"friend\"}}]}}}," +
	"{\"cursor\":\"C2\",\"node\":{\"id\":\"600\",\"as_ig_direct_thread\":{\"id\":\"600\",\"thread_fbid\":\"600\",\"thread_title\":\"Notes\",\"is_group\":true,\"users\":[]}}}]," +
	"\"page_info\":{\"end_cursor\":\"NEXT_INBOX\",\"has_next_page\":true}}}}}"

const directThreadJSON = "{" +
	"\"data\":{\"get_slide_thread_nullable\":{\"as_ig_direct_thread\":{\"id\":\"500\",\"thread_fbid\":\"500\",\"thread_title\":\"Brendan Playford\"," +
	"\"slide_messages\":{\"edges\":[" +
	"{\"cursor\":\"m1\",\"node\":{\"message_id\":\"mid.1\",\"content_type\":\"TEXT\",\"text_body\":\"hello\",\"timestamp_ms\":\"1798755499720\",\"offline_threading_id\":\"7544527387501267721\",\"sender\":{\"igid\":\"777\",\"id\":\"9\",\"name\":\"Friend\"}}}," +
	"{\"cursor\":\"m2\",\"node\":{\"message_id\":\"mid.2\",\"content_type\":\"TEXT\",\"text_body\":\"test\",\"timestamp_ms\":\"1798755500000\",\"sender\":{\"igid\":\"100000000000000000\",\"id\":\"8\",\"name\":\"Viewer\"}}}" +
	"],\"page_info\":{\"start_cursor\":\"S\",\"end_cursor\":\"E\",\"has_next_page\":false}}}}}}"

func directHandler(t *testing.T, requests *int, fn func(friendly string, form url.Values) (int, string)) *webTransport {
	return &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.method == http.MethodGet && rec.path == "/" {
			return 200, testBootstrapHTML()
		}
		*requests++
		return fn(rec.form.Get("fb_api_req_friendly_name"), rec.form)
	}}
}

func TestGetDirectInboxParsesThreadsAndResumesCursor(t *testing.T) {
	requests := 0
	transport := directHandler(t, &requests, func(friendly string, form url.Values) (int, string) {
		if friendly != "PolarisDirectInboxQuery" {
			t.Errorf("friendly = %q", friendly)
		}
		if requests == 1 {
			if strings.Contains(form.Get("variables"), "\"after\"") {
				t.Errorf("first page carried after: %s", form.Get("variables"))
			}
			return 200, directInboxJSON
		}
		if !strings.Contains(form.Get("variables"), "\"after\":\"NEXT_INBOX\"") {
			t.Errorf("second page cursor: %s", form.Get("variables"))
		}
		return 200, "{\"data\":{\"get_slide_mailbox_for_iris_subscription\":{\"threads_by_folder\":{\"edges\":[],\"page_info\":{\"end_cursor\":null,\"has_next_page\":false}}}}}"
	})
	c := seededClient(t, transport)
	it := c.GetDirectInbox().WithMaxPages(1)
	threads, cursor, err := collectDirect(it)
	if err != nil || len(threads) != 2 {
		t.Fatalf("inbox = %d threads, %v", len(threads), err)
	}
	first := threads[0]
	if first.ID != "500" || first.Title != "Brendan Playford" || first.IsGroup || len(first.Users) != 2 || first.Users[0].ID != "100000000000000000" || first.Users[1].Username != "friend" {
		t.Fatalf("thread = %#v users=%#v", first, first.Users)
	}
	if cursor == "" {
		t.Fatal("no cursor for a second page")
	}
	second, _, err := collectDirect(c.GetDirectInbox().WithCursor(cursor).WithMaxPages(1))
	if err != nil || len(second) != 0 {
		t.Fatalf("second page = %d, %v", len(second), err)
	}
}

func TestGetDirectThreadParsesItemsAndBindsCursor(t *testing.T) {
	requests := 0
	transport := directHandler(t, &requests, func(friendly string, form url.Values) (int, string) {
		if friendly != "IGDThreadDetailQuery" {
			t.Errorf("friendly = %q", friendly)
		}
		if !strings.Contains(form.Get("variables"), "\"thread_fbid\":\"500\"") {
			t.Errorf("variables = %s", form.Get("variables"))
		}
		return 200, directThreadJSON
	})
	c := seededClient(t, transport)
	items, _, err := collectItems(c.GetDirectThread("500").WithMaxPages(1))
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %d, %v", len(items), err)
	}
	if items[0].ID != "mid.1" || items[0].Text != "hello" || items[0].UserID != "777" || items[0].IsSentByViewer || items[0].ItemType != "text" {
		t.Fatalf("item 0 = %#v", items[0])
	}
	if items[1].Text != "test" || items[1].UserID != "100000000000000000" {
		t.Fatalf("item 1 = %#v", items[1])
	}
	_, _, err = collectItems(c.GetDirectThread("600").WithCursor(encodeThreadCursor(t, "500")).WithMaxPages(1))
	if err == nil || !strings.Contains(err.Error(), "thread mismatch") || requests != 1 {
		t.Fatalf("cross-thread cursor: err=%v requests=%d", err, requests)
	}
}

func TestSendDirectTextSendsWebMutationAndReturnsMessageID(t *testing.T) {
	requests := 0
	sent := ""
	transport := directHandler(t, &requests, func(friendly string, form url.Values) (int, string) {
		switch friendly {
		case "IGDirectTextSendMutation":
			sent = form.Get("variables")
			return 200, "{\"data\":{\"xig_direct_message_send\":{\"message_id\":\"mid.9\"}}}"
		case "PolarisDirectInboxQuery":
			return 200, directInboxJSON
		}
		t.Errorf("unexpected operation %s", friendly)
		return 404, "{}"
	})
	c := seededClient(t, transport)
	result, err := c.SendDirectText(context.Background(), DirectTextRequest{RecipientID: "777", Text: "hello"})
	if err != nil {
		t.Fatalf("SendDirectText: %v", err)
	}
	if result.ItemID != "mid.9" || result.ThreadID != "500" || result.ClientContext == "" {
		t.Fatalf("result = %#v", result)
	}
	if !strings.Contains(sent, "\"ig_thread_igid\":\"500\"") || !strings.Contains(sent, "\"sensitive_string_value\":\"hello\"") || !strings.Contains(sent, "\"send_attribution\":\"igd_web_chat_tab:in_thread\"") {
		t.Fatalf("variables = %s", sent)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want inbox lookup and send", requests)
	}
	if _, err := c.SendDirectText(context.Background(), DirectTextRequest{RecipientID: "404", Text: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown recipient: %v", err)
	}
}

func TestSendDirectTextRejectsEmptyTextBeforeHTTP(t *testing.T) {
	requests := 0
	transport := directHandler(t, &requests, func(string, url.Values) (int, string) { return 200, "{}" })
	c := seededClient(t, transport)
	if _, err := c.SendDirectText(context.Background(), DirectTextRequest{RecipientID: "777", Text: "  "}); err == nil {
		t.Fatal("blank text accepted")
	}
	if _, err := c.SendDirectText(context.Background(), DirectTextRequest{Text: "x"}); err == nil {
		t.Fatal("missing recipient accepted")
	}
	if requests != 0 {
		t.Fatalf("requests = %d", requests)
	}
}

func TestSendDirectTextMapsAuthAndRateLimitSentinels(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusUnauthorized, "{\"status\":\"fail\"}", ErrInvalidAuth},
		{http.StatusBadRequest, "{\"message\":\"feedback_required\",\"is_spam\":true,\"status\":\"fail\"}", ErrWriteSoftBlock},
	} {
		transport := directHandler(t, new(int), func(string, url.Values) (int, string) { return tt.status, tt.body })
		c := seededClient(t, transport)
		_, err := c.SendDirectText(context.Background(), DirectTextRequest{ThreadID: "500", Text: "x"})
		var sendErr *DirectSendError
		if !errors.As(err, &sendErr) || !errors.Is(err, tt.want) {
			t.Fatalf("status %d: err = %v, want DirectSendError wrapping %v", tt.status, err, tt.want)
		}
	}
}

func collectDirect(it *Iterator[*DirectThread]) ([]*DirectThread, string, error) {
	var out []*DirectThread
	for it.Next(context.Background()) {
		out = append(out, it.Item())
	}
	return out, it.Cursor(), it.Err()
}

func collectItems(it *Iterator[*DirectItem]) ([]*DirectItem, string, error) {
	var out []*DirectItem
	for it.Next(context.Background()) {
		out = append(out, it.Item())
	}
	return out, it.Cursor(), it.Err()
}

func encodeThreadCursor(t *testing.T, threadID string) string {
	t.Helper()
	cursor, err := encodeDirectNextCursor(directThreadCursorSurface, threadID, "START", true)
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}
