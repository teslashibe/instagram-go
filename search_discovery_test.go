package instagram

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSearchBoxParsesUsersKeywordsAndRankToken(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_searchbox.json")}
	c := seededClient(t, transport)
	box, err := c.searchBox(context.Background(), "coffee")
	if err != nil {
		t.Fatalf("searchBox: %v", err)
	}
	if len(box.users) != 1 || box.users[0].Username != "username" || box.users[0].ID != "USER_PK" {
		t.Fatalf("users = %#v", box.users)
	}
	if len(box.keywords) != 2 || box.keywords[0] != "coffee" {
		t.Fatalf("keywords = %v", box.keywords)
	}
	if box.rankToken != "1|abc" {
		t.Fatalf("rank token = %q", box.rankToken)
	}
	reqs := transport.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d", len(reqs))
	}
	vars := reqs[0].form.Get("variables")
	for _, want := range []string{"\"context\":\"blended\"", "\"query\":\"coffee\"", "\"search_surface\":\"web_top_search\"", "\"hasQuery\":true"} {
		if !strings.Contains(vars, want) {
			t.Errorf("variables missing %s: %s", want, vars)
		}
	}
	if reqs[0].form.Get("doc_id") != opSearchBox.DocID {
		t.Fatalf("doc_id = %q", reqs[0].form.Get("doc_id"))
	}
}

func TestSearchMethodsShareTheSearchBox(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_searchbox.json")}
	c := seededClient(t, transport)
	res, err := c.Search(context.Background(), "coffee")
	if err != nil || len(res.Users) != 1 || len(res.Hashtags) != 0 || len(res.Places) != 0 {
		t.Fatalf("Search = %#v, %v", res, err)
	}
	users, err := c.SearchUsers(context.Background(), "coffee", 5)
	if err != nil || len(users) != 1 {
		t.Fatalf("SearchUsers = %d, %v", len(users), err)
	}
	accounts, err := c.SearchAccounts(context.Background(), "coffee")
	if err != nil || len(accounts.Users) != 1 || accounts.NumResults != 1 || accounts.RankToken != "1|abc" {
		t.Fatalf("SearchAccounts = %#v, %v", accounts, err)
	}
	typeahead, err := c.SearchTypeaheadUsers(context.Background(), "coffee", 5)
	if err != nil || len(typeahead.Users) != 1 {
		t.Fatalf("SearchTypeaheadUsers = %#v, %v", typeahead, err)
	}
	keywords, err := c.KeywordTypeahead(context.Background(), "cof")
	if err != nil || len(keywords) != 2 {
		t.Fatalf("KeywordTypeahead = %v, %v", keywords, err)
	}
	if len(transport.requests()) != 5 {
		t.Fatalf("requests = %d, want 5", len(transport.requests()))
	}
	if _, err := c.searchBox(context.Background(), "   "); err == nil {
		t.Fatal("blank query accepted")
	}
}

func TestSearchPostsPagesWithRelayCursor(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		requests++
		vars := rec.form.Get("variables")
		if !strings.Contains(vars, "\"query\":\"coffee\"") {
			t.Errorf("variables = %s", vars)
		}
		switch requests {
		case 1:
			if strings.Contains(vars, "\"after\"") {
				t.Errorf("first page carried after: %s", vars)
			}
			return 200, fixture(t, "web_keyword_serp.json")
		case 2:
			if !strings.Contains(vars, "\"after\":\"NEXT_SERP\"") {
				t.Errorf("second page cursor: %s", vars)
			}
			return 200, fixture(t, "web_keyword_serp_empty.json")
		default:
			t.Fatalf("unexpected request %d", requests)
			return 0, ""
		}
	}}
	c := seededClient(t, transport)
	it := c.SearchPosts("coffee").WithMaxPages(1)
	first, cursor, err := collectPosts(context.Background(), it)
	if err != nil || len(first) != 4 {
		t.Fatalf("first page = %d posts, %v", len(first), err)
	}
	if cursor == "" {
		t.Fatal("first page returned no cursor")
	}
	second, _, err := collectPosts(context.Background(), c.SearchPosts("coffee").WithCursor(cursor).WithMaxPages(1))
	if err != nil || len(second) != 0 {
		t.Fatalf("second page = %d posts, %v", len(second), err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
	for _, p := range first {
		if p.PK == "" || p.Code == "" || p.PermalinkURL == "" {
			t.Fatalf("post missing identifiers: %#v", p)
		}
	}
}

func TestSearchReelsReturnsOnePageOfClips(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		requests++
		body := fixture(t, "web_keyword_serp.json")
		body = strings.Replace(body, "\"product_type\": \"clips\"", "\"product_type\": \"feed\"", 1)
		return 200, body
	}}
	c := seededClient(t, transport)
	posts, cursor, err := collectPosts(context.Background(), c.SearchReels("coffee"))
	if err != nil {
		t.Fatalf("SearchReels: %v", err)
	}
	if cursor != "" {
		t.Fatalf("SearchReels returned a cursor %q", cursor)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
	for _, p := range posts {
		if p.ProductType != "clips" {
			t.Fatalf("non-reel returned: product_type %q", p.ProductType)
		}
	}
	if len(posts) != 2 {
		t.Fatalf("posts = %d, want the 2 clips in the fixture", len(posts))
	}
}

func TestKeywordSearchEmptyPageIsValid(t *testing.T) {
	transport := &webTransport{handler: graphqlFixture(t, "web_keyword_serp_empty.json")}
	c := seededClient(t, transport)
	posts, cursor, err := collectPosts(context.Background(), c.SearchKeywordPosts("coffee").WithMaxPages(1))
	if err != nil || len(posts) != 0 || cursor != "" {
		t.Fatalf("empty page = %d posts, cursor %q, %v", len(posts), cursor, err)
	}
}

func TestHashtagIteratorBindsCursorToTag(t *testing.T) {
	requests := 0
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		requests++
		vars := rec.form.Get("variables")
		if !strings.Contains(vars, "\"query\":\"#nature\"") {
			t.Errorf("hashtag query variables = %s", vars)
		}
		if requests == 1 {
			return 200, fixture(t, "web_keyword_serp.json")
		}
		return 200, fixture(t, "web_keyword_serp_empty.json")
	}}
	c := seededClient(t, transport)
	_, cursor, err := collectPosts(context.Background(), c.GetHashtagClips("Nature").WithMaxPages(1))
	if err != nil {
		t.Fatalf("GetHashtagClips: %v", err)
	}
	if _, _, err := collectPosts(context.Background(), c.GetHashtagPosts("nature").WithCursor(cursor).WithMaxPages(1)); err != nil {
		t.Fatalf("resumed hashtag page: %v", err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
	if _, _, err := collectPosts(context.Background(), c.GetHashtagPosts("coffee").WithCursor(cursor).WithMaxPages(1)); !errors.Is(err, ErrUnexpectedResponse) {
		t.Fatalf("cursor for #nature accepted for #coffee: %v", err)
	}
}

func TestHashtagHeaderResolvesID(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		if rec.form.Get("fb_api_req_friendly_name") != opHashtagHeader.FriendlyName || !strings.Contains(rec.form.Get("variables"), "\"tag_name\":\"nature\"") {
			t.Errorf("hashtag request = %s %s", rec.form.Get("fb_api_req_friendly_name"), rec.form.Get("variables"))
		}
		return 200, "{\"data\":{\"fetch__XDTTagInfo\":{\"id\":\"17841562498105353\"}}}"
	}}
	c := seededClient(t, transport)
	tag, err := c.GetHashtag(context.Background(), "#Nature")
	if err != nil || tag.ID != "17841562498105353" || tag.Name != "nature" {
		t.Fatalf("GetHashtag = %#v, %v", tag, err)
	}
	if err := c.FollowHashtag(context.Background(), "nature"); !errors.Is(err, ErrUnexpectedResponse) {
		t.Fatalf("FollowHashtag = %v, want ErrUnexpectedResponse", err)
	}
}

func TestGraphQLErrorEnvelopeSurfacesServerMessage(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		return 200, "{\"data\":null,\"errors\":[{\"message\":\"A server error field_exception occured. Check server logs for details.\",\"severity\":\"CRITICAL\"}]}"
	}}
	c := seededClient(t, transport)
	if _, _, err := collectPosts(context.Background(), c.SearchPosts("coffee").WithMaxPages(1)); !errors.Is(err, ErrUnexpectedResponse) || !strings.Contains(err.Error(), "field_exception") {
		t.Fatalf("error = %v, want ErrUnexpectedResponse with the server message", err)
	}
}

func collectPosts(ctx context.Context, it *Iterator[*Post]) ([]*Post, string, error) {
	var out []*Post
	for it.Next(ctx) {
		out = append(out, it.Item())
	}
	return out, it.Cursor(), it.Err()
}

func TestSearchBoxOnHTTPErrorKeepsStatusClassification(t *testing.T) {
	transport := &webTransport{handler: func(rec recordedRequest) (int, string) {
		return http.StatusNotFound, "{\"message\":\"nope\",\"status\":\"fail\"}"
	}}
	c := seededClient(t, transport)
	if _, err := c.SearchAccounts(context.Background(), "coffee"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}
