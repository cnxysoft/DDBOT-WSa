package twitter

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestNormalizeGraphQLUserID(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("User:12345"))
	if got := normalizeGraphQLUserID(encoded); got != "12345" {
		t.Fatalf("normalizeGraphQLUserID(%q) = %q, want %q", encoded, got, "12345")
	}
	if got := normalizeGraphQLUserID("67890"); got != "67890" {
		t.Fatalf("normalizeGraphQLUserID(raw) = %q, want %q", got, "67890")
	}
}

func TestNormalizeAPIFetchMode(t *testing.T) {
	tests := map[string]string{
		"":              APIFetchModeHomeTimeline,
		"home":          APIFetchModeHomeTimeline,
		"home-timeline": APIFetchModeHomeTimeline,
		"per_user":      APIFetchModePerUser,
		"user-tweets":   APIFetchModePerUser,
		"invalid":       APIFetchModeHomeTimeline,
	}
	for input, want := range tests {
		if got := normalizeAPIFetchMode(input); got != want {
			t.Errorf("normalizeAPIFetchMode(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAPIFetchModeNeedsFollow(t *testing.T) {
	oldMode := TwitterAPIFetchMode
	defer func() { TwitterAPIFetchMode = oldMode }()

	TwitterAPIFetchMode = APIFetchModeHomeTimeline
	if !apiFetchModeNeedsFollow() {
		t.Fatal("home timeline mode should require following")
	}
	TwitterAPIFetchMode = APIFetchModePerUser
	if apiFetchModeNeedsFollow() {
		t.Fatal("per-user mode should not require following")
	}
}

func TestQueryIDsReady(t *testing.T) {
	oldMode := TwitterAPIFetchMode
	defer func() { TwitterAPIFetchMode = oldMode }()

	cache := &QueryIdCache{Operations: map[string]string{"HomeLatestTimeline": "home"}}
	TwitterAPIFetchMode = APIFetchModeHomeTimeline
	if !queryIDsReady(cache) {
		t.Fatal("home timeline cache should be ready")
	}
	TwitterAPIFetchMode = APIFetchModePerUser
	if queryIDsReady(cache) {
		t.Fatal("per-user cache without UserTweets should not be ready")
	}
	cache.Operations[userTweetsOperation] = "user"
	if !queryIDsReady(cache) {
		t.Fatal("per-user cache with UserTweets should be ready")
	}
}

func TestExtractQueryIDs(t *testing.T) {
	content := `moduleA={queryId:"home-query-id-123456789012345",operationName:"HomeLatestTimeline"};moduleB={queryId:"user-query-id-123456789012345",operationName:"UserTweets"}`
	got := extractQueryIDs(content)
	if got["HomeLatestTimeline"] != "home-query-id-123456789012345" {
		t.Fatalf("HomeLatestTimeline query id = %q", got["HomeLatestTimeline"])
	}
	if got[userTweetsOperation] != "user-query-id-123456789012345" {
		t.Fatalf("UserTweets query id = %q", got[userTweetsOperation])
	}
}

func TestUserTweetsResponseParsing(t *testing.T) {
	var decoded UserTweetsResponse
	if err := json.Unmarshal([]byte(`{"data":{"user":{"result":{"__typename":"User","timeline":{"timeline":{"instructions":[]}}}}}}`), &decoded); err != nil {
		t.Fatalf("unmarshal UserTweets response: %v", err)
	}
	if decoded.Data == nil || decoded.Data.User == nil || decoded.Data.User.Result == nil || decoded.Data.User.Result.Timeline == nil {
		t.Fatal("UserTweets response JSON shape is not decoded")
	}
	if decoded.Data.User.Result.timelineData() == nil {
		t.Fatal("UserTweets timeline response is not available")
	}

	response := UserTweetsResponse{
		Data: &UserTweetsData{
			User: &UserTweetsUser{
				Result: &UserTweetsResult{
					Typename: "User",
					Timeline: &UserTweetsTimelineData{
						Timeline: &TimelineURT{
							Instructions: []TimelineInstruction{{
								Entries: []TimelineEntry{{
									EntryID: "tweet-1",
									Content: EntryContent{ItemContent: &TimelineTweet{
										TweetResults: &TweetResults{Result: &TweetResult{
											RestID: "1",
											Core: &TweetCore{UserResults: &UserResults{Result: &UserResult{
												Core: &UserCoreInfo{ScreenName: "demo", Name: "Demo"},
											}}},
											Legacy: &TweetLegacy{IDStr: "1", FullText: "hello"},
										}},
									}},
								}},
							}},
						},
					},
				},
			},
		},
	}
	api := &TwitterAPI{}
	result, err := api.parseTimelineResponse(response.Data.User.Result.Timeline.Timeline)
	if err != nil {
		t.Fatalf("parse UserTweets timeline: %v", err)
	}
	if len(result.Tweets) != 1 || result.Tweets[0].ID != "1" || result.Tweets[0].OrgUser.ScreenName != "demo" {
		t.Fatalf("unexpected parsed tweets: %+v", result.Tweets)
	}
}

func TestUserTweetsResponseParsingTimelineV2(t *testing.T) {
	var decoded UserTweetsResponse
	if err := json.Unmarshal([]byte(`{"data":{"user":{"result":{"__typename":"User","timeline_v2":{"timeline":{"instructions":[]}}}}}}`), &decoded); err != nil {
		t.Fatalf("unmarshal UserTweets timeline_v2 response: %v", err)
	}
	if decoded.Data == nil || decoded.Data.User == nil || decoded.Data.User.Result == nil {
		t.Fatal("UserTweets timeline_v2 response JSON shape is not decoded")
	}
	if decoded.Data.User.Result.timelineData() == nil {
		t.Fatal("UserTweets timeline_v2 response is not available")
	}
}

func TestProfilePartialErrors(t *testing.T) {
	const denied = `{"message":"Authorization: Denied by access control: Missing LdapGroup(ident-verification-data-admins); Missing LdapGroup(b4b-onboarding-admins)"}`
	const core = `"core":{"name":"Example","screen_name":"Example"}`
	const basic = `"id":"VXNlcjo0Mg==",` + core
	const known = basic + `,"relationship_perspectives":{"following":true}`
	for _, tc := range []struct {
		name, fields, issues           string
		needsFollow, wantOK, following bool
	}{
		{"public data", basic, denied, false, true, false},
		{"known following", known, denied, true, true, true},
		{"known unfollowed", basic + `,"relationship_perspectives":{"following":false}`, denied, true, true, false},
		{"numeric rest id", `"rest_id":"42",` + core, denied, false, true, false},
		{"unknown follow state", basic, denied, true, false, false},
		{"no profile", "", denied, false, false, false},
		{"missing id", core, denied, false, false, false},
		{"invalid id", `"id":"opaque",` + core, denied, false, false, false},
		{"wrong account", `"id":"42","core":{"screen_name":"other"}`, denied, false, false, false},
		{"unavailable user", basic + `,"__typename":"UserUnavailable"`, denied, false, false, false},
		{"other error", known, denied + `,{"message":"Not authorized"}`, false, false, false},
		{"other permission", known, `{"message":"Authorization: Denied by access control: Missing LdapGroup(other)"}`, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"data":{"user_result_by_screen_name":{"result":{` + tc.fields + `}}},"errors":[` + tc.issues + `]}`)
			p, err := parseProfileResponse(body, "example", tc.needsFollow)
			if (err == nil) != tc.wantOK {
				t.Fatalf("profile=%+v err=%v", p, err)
			}
			if err == nil && (p.RestID != "42" || p.IsFollowing != tc.following || p.ScreenName != "Example") {
				t.Fatalf("unexpected profile: %+v", p)
			}
		})
	}
	_, err := parseProfileResponse([]byte(`{"errors":[{"message":"Query not found"}]}`), "example", false)
	if !IsQueryNotFoundError(err) {
		t.Fatalf("query refresh lost: %v", err)
	}
}
