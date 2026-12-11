package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-zoox/zoox"
)

func seedBoundedOAuth2Session(ctx *zoox.Context, flowCount int, avatarLen int) {
	flows := make([]oauth2Flow, 0, flowCount)
	for i := 0; i < flowCount; i++ {
		flows = append(flows, oauth2Flow{State: uniqueStateForTest(i), Redirect: "/app/page-" + uniqueStateForTest(i)[:8]})
	}
	writeOAuth2Flows(ctx, flows)

	avatar := make([]byte, avatarLen)
	for i := range avatar {
		avatar[i] = 'a'
	}
	raw, _ := json.Marshal(oauth2SessionUser{ID: "user-1", Username: "alice", Email: "alice@example.com", Avatar: string(avatar)})
	ctx.Session().Set(sessOAuth2User, string(raw))
}

// TestOAuth2SessionBudget_TrimsOverflow verifies an oversized gateway session is
// cut down (flows to the newest one, user JSON to id/username) before the cookie
// exceeds max_bytes.
func TestOAuth2SessionBudget_TrimsOverflow(t *testing.T) {
	cfg := &OAuth2Auth{Cookies: OAuth2Cookies{MaxBytes: 1024}}
	var flowsAfter int
	var userAfter oauth2SessionUser
	var estimated int

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		seedBoundedOAuth2Session(ctx, 8, 900)
		estimated = estimateOAuth2SessionCookieBytes(ctx)
		if estimated <= 1024 {
			t.Fatalf("test setup must overflow the budget, estimated=%d", estimated)
		}
		enforceOAuth2SessionCookieBudget(ctx, cfg)
		flowsAfter = len(readOAuth2Flows(ctx))
		_ = json.Unmarshal([]byte(ctx.Session().Get(sessOAuth2User)), &userAfter)
		ctx.String(http.StatusOK, "ok")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if flowsAfter != 1 {
		t.Fatalf("overflow must trim flows to the newest one, got %d", flowsAfter)
	}
	if userAfter.ID != "user-1" || userAfter.Username != "alice" {
		t.Fatalf("trimmed user JSON must keep id and username, got %+v", userAfter)
	}
	if userAfter.Email != "" || userAfter.Avatar != "" {
		t.Fatalf("trimmed user JSON must drop email/avatar, got %+v", userAfter)
	}
}

// TestOAuth2SessionBudget_KeepsSmallSession verifies a session under the budget is
// left untouched (no behavioural change for normal logins).
func TestOAuth2SessionBudget_KeepsSmallSession(t *testing.T) {
	cfg := &OAuth2Auth{} // default 3584
	var flowsAfter int
	var userAfter oauth2SessionUser

	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	app.Use(func(ctx *zoox.Context) {
		seedBoundedOAuth2Session(ctx, 8, 200)
		enforceOAuth2SessionCookieBudget(ctx, cfg)
		flowsAfter = len(readOAuth2Flows(ctx))
		_ = json.Unmarshal([]byte(ctx.Session().Get(sessOAuth2User)), &userAfter)
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if flowsAfter != 8 {
		t.Fatalf("small session must keep all flows, got %d", flowsAfter)
	}
	if userAfter.Email == "" || userAfter.Avatar == "" {
		t.Fatalf("small session must keep the full user JSON, got %+v", userAfter)
	}
}

// TestOAuth2SessionBudget_EstimateGrowsWithContent guards the estimator itself: the
// cookie encoding is base64(encrypted JSON), so more content must estimate larger.
func TestOAuth2SessionBudget_EstimateGrowsWithContent(t *testing.T) {
	app := zoox.New()
	app.Config.SecretKey = "test-secret"
	var small, large int
	app.Use(func(ctx *zoox.Context) {
		seedBoundedOAuth2Session(ctx, 1, 10)
		small = estimateOAuth2SessionCookieBytes(ctx)
		seedBoundedOAuth2Session(ctx, 8, 900)
		large = estimateOAuth2SessionCookieBytes(ctx)
	})
	app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://console.example.com/app", nil))
	if large <= small {
		t.Fatalf("estimate did not grow with content: small=%d large=%d", small, large)
	}
}
