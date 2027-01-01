# instagram-go

A Go client for Instagram's private web API. It works the way the logged-in desktop web client does: one page load reads the session tokens, then every call goes to the same GraphQL operations the web app calls, with a current Chrome user agent and matching client hint headers. The package uses only the standard library.

## Install

```bash
go get github.com/teslashibe/instagram-go
```

Requires Go 1.25 or newer.

## Cookies

Run the import script with Chrome installed and signed in to instagram.com. It finds the Chrome profile that holds the Instagram session, decrypts the cookies (macOS asks once for access to "Chrome Safe Storage") and writes `instagram-cookies.json` with owner-only permissions. The file is gitignored.

```bash
python3 scripts/import-chrome-cookies.py
go run ./cmd/instagram-whoami instagram-cookies.json
```

Pass `--profile "Profile 2"` to pick a profile yourself and `--out path.json` to change the output file. To export by hand instead, write the same JSON with these keys:

| Key | Cookie | Needed |
| --- | --- | --- |
| `sessionid` | sessionid | yes |
| `csrftoken` | csrftoken | yes |
| `ds_user_id` | ds_user_id | yes |
| `datr`, `mid`, `ig_did` | device cookies | recommended |
| `rur`, `ig_nrcb`, `ps_l`, `ps_n`, `wd` | session telemetry | optional |

## Quick start

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	instagram "github.com/teslashibe/instagram-go"
)

func main() {
	raw, err := os.ReadFile("instagram-cookies.json")
	if err != nil {
		panic(err)
	}
	var cookies instagram.Cookies
	if err := json.Unmarshal(raw, &cookies); err != nil {
		panic(err)
	}
	client, err := instagram.New(cookies)
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	user, err := client.GetProfile(ctx, "natgeo")
	if err != nil {
		panic(err)
	}
	fmt.Printf("@%s has %d followers\n", user.Username, user.FollowerCount)
	it := client.GetPosts(user.ID).WithMaxPages(1)
	for it.Next(ctx) {
		post := it.Item()
		fmt.Println(post.PermalinkURL, post.LikeCount)
	}
	if err := it.Err(); err != nil {
		panic(err)
	}
}
```

`New` loads the Instagram document once and fetches your own profile, so it fails fast when the session has expired. `Me` returns that profile.

## Interface

Every method below talks to the web operations the Instagram web app used on 31 December 2026. List methods return an `Iterator[T]`: use `WithMaxPages(n)` to cap pages, `Cursor()` and `WithCursor(c)` to pause and resume.

| Area | Methods |
| --- | --- |
| Profiles | `Me`, `GetProfile`, `GetProfileByID`, `GetSuggestedUsers` |
| Posts and feeds | `GetPost`, `GetPostByID`, `GetPosts`, `GetReels`, `GetTaggedPosts`, `GetTimeline`, `GetExplore` |
| Comments and likes | `GetComments`, `GetCommentReplies`, `GetLikers`, `GetCommentLikers`, `PostComment`, `DeleteComment`, `LikeComment`, `UnlikeComment` |
| Followers and friendship | `GetFollowers`, `GetFollowing`, `GetFriendship`, `GetFriendships`, `Follow`, `Unfollow`, `Block`, `Unblock`, `MutePosts`, `UnmutePosts` |
| Post writes | `LikePost`, `UnlikePost`, `SavePost`, `UnsavePost` |
| Stories | `GetStoryTray`, `GetUserStories`, `GetReelsMedia`, `GetHighlights`, `MarkStorySeen` |
| Hashtags and locations | `GetHashtag`, `GetHashtagPosts`, `GetHashtagTopPosts`, `GetHashtagClips`, `GetLocation`, `GetLocationPosts`, `GetLocationTopPosts` |
| Search | `Search`, `SearchUsers`, `SearchTypeaheadUsers`, `KeywordTypeahead`, `SearchPosts`, `SearchKeywordPosts`, `SearchReels`, `SearchAccounts` |
| Account and lists | `GetCurrentAccount`, `GetAccountSettings`, `GetProfessionalAccountState`, `GetSavedCollections`, `GetNotifications`, `GetBlockedAccounts`, `GetCloseFriends` |
| Messaging | `GetDirectInbox`, `GetDirectThread`, `SendDirectText` |
| Account writes and publishing | `UpdateProfileFields`, `SetPrivacy`, `UpdateProfessionalSettings`, `PublishPhoto`, `PublishReel`, `PublishStory`, `EditCaption`, `DeleteMedia` |
| Session | `RateLimit`, `WaitForCooldown` |
| MCP | `mcp.Provider` wraps the client as 74 tools; `meta/mcp` adds 13 tools for the Meta Graph API |

Messaging runs on the web operations: `GetDirectInbox` lists threads, `GetDirectThread` reads one thread's messages, and `SendDirectText` sends to a thread (or looks up the recipient's thread in the inbox first). Opening a brand-new conversation with someone who has no thread yet is not supported.

`GetNotifications` lists recent notifications with their type, text, time and the account involved. `GetSavedCollections` lists the saved collections with cover posts. `GetBlockedAccounts` and `GetCloseFriends` read the settings pages the web app uses, which Instagram serves through its Bloks system.

Publishing uses the web app's own upload and configure calls and works with a web session. `PublishPhoto` takes a JPEG, `PublishReel` an MP4 (H.264) plus a JPEG cover, and each returns the media id and code; `EditCaption` replaces a post's caption and `DeleteMedia` removes a post, reel or story by media id. A reel's publish call is answered without a media id, so the client confirms the new reel from the profile's post grid before returning it. The calls run at human pace with the rest of the client, and a rejected or failed step reports which stage it failed at.

`PublishStory` is built on the same upload pattern but has not been verified: Instagram's web app does not offer story creation to the account used for the live checks, so there was no request to compare against.

`GetCurrentAccount`, `GetAccountSettings` and `GetProfessionalAccountState` read the profile query when the mobile account route fails. `Login` still needs the social-login sidecar.

### Highlights and long runs

- `GetHighlights` lists a user's highlight trays; pass a tray id to `GetReelsMedia` to load its items.
- If Instagram rejects a page token part way through a run, the client reloads the session tokens once and repeats the call. A rate limit does not trigger a reload.

### Not covered

These are incomplete:

- Story publishing: `PublishStory` exists but is unverified, since Instagram's web app does not offer story creation to the account used for the live checks, and its MCP tool accepts video only.
- Multi-photo posts: not built; the web app's flow for them has not been recorded.
- Starting a direct conversation with someone who has no thread yet.
- Account settings writes: `UpdateProfileFields`, `SetPrivacy` and `UpdateProfessionalSettings` still send Instagram's mobile requests, which fail with a web session.
- The posts inside a saved collection.
- Changing the blocked list or the close friends list.

Checked but with a gap:

- `GetBlockedAccounts` and `GetCloseFriends` read correctly when empty; a list with entries has not been seen.
- Captions with emojis or hashtags have not been tried.

## Rate limiting

Instagram sends no `Retry-After` or `X-RateLimit-*` headers, so the client cannot read a quota or a wait time from the response. It paces every request instead:

- A minimum gap of 4 seconds between reads and 12 seconds between writes.
- Each gap is then scaled by a heavy-tailed random factor: most requests wait a little longer than the minimum, some go quicker, and about one request in eleven is followed by a pause of a few seconds to a minute. The rhythm never repeats a fixed pattern.
- On HTTP 429, a "wait a few minutes" body or a "Try Again Later" reply, the client refuses further calls for 5 minutes (reads) or 15 minutes for writes.
- One client shares one pacing budget across goroutines.

Tune it with `WithMinRequestGap`, `WithMinWriteGap`, `WithRateLimitCooldown` and `WithJitter(false)` to turn the random pacing off. `RateLimit()` reports the last signals Instagram sent (`X-IG-Capacity-Level`, peak flags, connection quality) and any active cooldown; use it to monitor, not to decide how long to wait.

Errors wrap sentinels you can match with `errors.Is`: `ErrInvalidAuth`, `ErrSessionExpired`, `ErrRateLimited`, `ErrWriteSoftBlock`, `ErrChallengeRequired`, `ErrNotFound`, `ErrPrivateAccount`, `ErrMediaUnavailable`, `ErrCSRF` and `ErrUnexpectedResponse`. HTTP failures are also an `*APIError`.

## Testing

```bash
go test ./...
```

The suite runs offline against sanitized captures in `testdata/web/`. For live integration tests set `IG_SESSIONID`, `IG_CSRFTOKEN` and `IG_DS_USER_ID` from your cookies file (plus `IG_DATR`, `IG_MID`, `IG_DID`, `IG_RUR`, `IG_NRCB`, `IG_PS_L`, `IG_PS_N`, `IG_WD` when present) and run one test at a time:

```bash
go test -v -count=1 -run '^TestIntegration_GetProfile$' .
```

## Skill for agents

`skills/instagram-go/SKILL.md` walks an agent through importing a session from Chrome, checking it and making the first calls.

## License

MIT. See `LICENSE`.
