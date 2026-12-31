package instagram

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func (c *Client) GetProfile(ctx context.Context, username string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, fmt.Errorf("instagram: GetProfile: username required")
	}
	c.usernamesMu.Lock()
	cached := ""
	for id, name := range c.usernames {
		if strings.EqualFold(name, username) {
			cached = id
		}
	}
	c.usernamesMu.Unlock()
	if cached != "" {
		return c.GetProfileByID(ctx, cached)
	}
	body, err := c.fetchDocument(ctx, "/"+url.PathEscape(username)+"/")
	if err != nil {
		return nil, err
	}
	m := reProfileID.FindSubmatch(body)
	if m == nil {
		return nil, fmt.Errorf("%w: user %q", ErrNotFound, username)
	}
	id := string(m[1])
	c.rememberUsername(id, username)
	return c.GetProfileByID(ctx, id)
}

func (c *Client) GetProfileByID(ctx context.Context, userID string) (*User, error) {
	if userID == "" {
		return nil, fmt.Errorf("instagram: GetProfileByID: userID required")
	}
	var resp struct {
		User json.RawMessage "json:\"user\""
	}
	if err := c.graphQL(ctx, opProfilePageContent, profileContentVars(userID), &resp, false, routeProfile); err != nil {
		return nil, err
	}
	if len(resp.User) == 0 || string(resp.User) == "null" {
		return nil, fmt.Errorf("%w: user_id %q", ErrNotFound, userID)
	}
	u, err := parseUser(resp.User)
	if err != nil {
		return nil, err
	}
	if u.Username != "" {
		c.rememberUsername(userID, u.Username)
	}
	return u, nil
}

func (c *Client) currentUser(ctx context.Context) (*User, error) {
	if c.cookies.DSUserID == "" {
		return nil, fmt.Errorf("%w: DSUserID required for session validation", ErrInvalidAuth)
	}
	u, err := c.GetProfileByID(ctx, c.cookies.DSUserID)
	if err != nil {
		return nil, err
	}
	if u.ID != c.cookies.DSUserID {
		return nil, &AccountMismatchError{ExpectedAccountID: c.cookies.DSUserID, ActualAccountID: u.ID}
	}
	return u, nil
}

func profileContentVars(userID string) map[string]any {
	return mergeVars(map[string]any{"enable_integrity_filters": true, "id": userID},
		pv("PolarisCannesGuardianExperienceEnabled", true),
		pv("PolarisCASB976ProfileEnabled", false),
		pv("PolarisProfileInformTreatmentBannerEnabled", false),
		pv("PolarisWebSchoolsEnabled", false),
		pv("PolarisProfileRingsGradientEnabled", true),
		pv("PolarisLegalReportEnabled", false),
		pv("PolarisRepostsConsumptionEnabled", true),
		pv("PolarisShortDramaEnabled", true),
	)
}

func (c *Client) rememberUsername(userID, username string) {
	c.usernamesMu.Lock()
	c.usernames[userID] = username
	c.usernamesMu.Unlock()
}

func (c *Client) usernameFor(ctx context.Context, userID string) (string, error) {
	c.usernamesMu.Lock()
	name := c.usernames[userID]
	c.usernamesMu.Unlock()
	if name != "" {
		return name, nil
	}
	u, err := c.GetProfileByID(ctx, userID)
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

func parseUser(raw json.RawMessage) (*User, error) {
	var aux struct {
		PK     json.RawMessage "json:\"pk\""
		PKID   json.RawMessage "json:\"pk_id\""
		ID     json.RawMessage "json:\"id\""
		UserID json.RawMessage "json:\"user_id\""

		Username       string "json:\"username\""
		FullName       string "json:\"full_name\""
		Biography      string "json:\"biography\""
		ExternalURL    string "json:\"external_url\""
		ProfilePicURL  string "json:\"profile_pic_url\""
		ProfilePicHD   string "json:\"profile_pic_url_hd\""
		IsPrivate      bool   "json:\"is_private\""
		IsVerified     bool   "json:\"is_verified\""
		IsBusiness     bool   "json:\"is_business\""
		IsProfessional bool   "json:\"is_professional_account\""
		BusinessCat    string "json:\"business_category_name\""
		Category       string "json:\"category_name\""

		FollowerCount  any "json:\"follower_count\""
		FollowingCount any "json:\"following_count\""
		MediaCount     any "json:\"media_count\""
		TotalIGTV      any "json:\"total_igtv_videos\""

		HasReels   bool "json:\"has_clips\""
		HasGuides  bool "json:\"has_guides\""
		HasChain   bool "json:\"has_chaining\""
		HasReelsHL bool "json:\"has_highlight_reels\""

		HideLikeViewCnt bool "json:\"hide_like_and_view_counts\""

		PublicEmail   string "json:\"public_email\""
		PublicPhone   string "json:\"public_phone_number\""
		ContactPhone  string "json:\"contact_phone_number\""
		AddressStreet string "json:\"address_street\""
		City          string "json:\"city_name\""
		Zip           string "json:\"zip\""

		AccountType any      "json:\"account_type\""
		Pronouns    []string "json:\"pronouns\""

		SearchSERPType      string "json:\"search_serp_type\""
		SearchSocialContext string "json:\"search_social_context\""
		SocialContext       string "json:\"social_context\""
		IsSearchBoosted     bool   "json:\"is_verified_search_boosted\""

		Friendship *FriendshipStatus "json:\"friendship_status\""

		BioLinks []struct {
			URL string "json:\"url\""
		} "json:\"bio_links\""

		EdgeFollowedBy *struct {
			Count int "json:\"count\""
		} "json:\"edge_followed_by\""
		EdgeFollow *struct {
			Count int "json:\"count\""
		} "json:\"edge_follow\""
		EdgeOwnerToTimelineMedia *struct {
			Count int "json:\"count\""
		} "json:\"edge_owner_to_timeline_media\""
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return nil, fmt.Errorf("%w: parse user: %v", ErrUnexpectedResponse, err)
	}

	id := stringifyID(aux.PKID, aux.PK, aux.ID, aux.UserID)
	if id == "" {
		return nil, fmt.Errorf("%w: user payload missing id", ErrUnexpectedResponse)
	}

	follower := anyToInt(aux.FollowerCount)
	following := anyToInt(aux.FollowingCount)
	media := anyToInt(aux.MediaCount)

	if follower == 0 && aux.EdgeFollowedBy != nil {
		follower = aux.EdgeFollowedBy.Count
	}
	if following == 0 && aux.EdgeFollow != nil {
		following = aux.EdgeFollow.Count
	}
	if media == 0 && aux.EdgeOwnerToTimelineMedia != nil {
		media = aux.EdgeOwnerToTimelineMedia.Count
	}
	externalURL := aux.ExternalURL
	if externalURL == "" && len(aux.BioLinks) > 0 {
		externalURL = aux.BioLinks[0].URL
	}

	return &User{
		ID:                  id,
		Username:            aux.Username,
		FullName:            aux.FullName,
		Biography:           aux.Biography,
		ExternalURL:         externalURL,
		ProfilePicURL:       aux.ProfilePicURL,
		ProfilePicURLHD:     aux.ProfilePicHD,
		IsPrivate:           aux.IsPrivate,
		IsVerified:          aux.IsVerified,
		IsBusiness:          aux.IsBusiness,
		IsProfessional:      aux.IsProfessional,
		BusinessCategory:    aux.BusinessCat,
		Category:            aux.Category,
		FollowerCount:       follower,
		FollowingCount:      following,
		MediaCount:          media,
		TotalIGTVCount:      anyToInt(aux.TotalIGTV),
		HasReels:            aux.HasReels,
		HasGuides:           aux.HasGuides,
		HasChaining:         aux.HasChain,
		HasHighlightReels:   aux.HasReelsHL,
		HideLikeAndViewCnts: aux.HideLikeViewCnt,
		PublicEmail:         aux.PublicEmail,
		PublicPhone:         aux.PublicPhone,
		ContactPhone:        aux.ContactPhone,
		AddressStreet:       aux.AddressStreet,
		City:                aux.City,
		Zip:                 aux.Zip,
		AccountType:         anyToInt(aux.AccountType),
		Pronouns:            aux.Pronouns,
		SearchSERPType:      aux.SearchSERPType,
		SearchSocialContext: aux.SearchSocialContext,
		SocialContext:       aux.SocialContext,
		IsSearchBoosted:     aux.IsSearchBoosted,
		FriendshipStatus:    aux.Friendship,
		Raw:                 raw,
	}, nil
}

func stringifyID(vals ...any) string {
	for _, v := range vals {
		switch t := v.(type) {
		case string:
			if t != "" {
				return t
			}
		case float64:
			if t != 0 {
				return strconv.FormatInt(int64(t), 10)
			}
		case json.Number:
			if s := t.String(); s != "" && s != "0" {
				return s
			}
		case json.RawMessage:
			raw := strings.TrimSpace(string(t))
			if raw == "" || raw == "null" {
				continue
			}
			if raw[0] == '"' {
				var s string
				if err := json.Unmarshal(t, &s); err == nil && s != "" {
					return s
				}
				continue
			}
			var n json.Number
			if err := json.Unmarshal(t, &n); err == nil {
				if s := n.String(); s != "" && s != "0" {
					return s
				}
			}
		case int:
			if t != 0 {
				return strconv.Itoa(t)
			}
		case int64:
			if t != 0 {
				return strconv.FormatInt(t, 10)
			}
		}
	}
	return ""
}

func anyToInt(v any) int {
	switch t := v.(type) {
	case nil:
		return 0
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(t)
		return n
	}
	return 0
}
