package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	admincfg "github.com/go-zoox/ingress/core/admin/config"
	"github.com/go-zoox/ingress/core/admin/service/rbac"
	gozooxoauth2 "github.com/go-zoox/oauth2"
	"github.com/go-zoox/zoox"
)

// newOAuthClient must carry the configured base url into the oauth2 client, so the
// admin console login page follows a private doreamon deployment.
func TestNewOAuthClient_BaseURL(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		baseURL  string
		wantURL  string
	}{
		{
			name:     "doreamon default",
			provider: "doreamon",
			baseURL:  "",
			wantURL:  "https://login.zcorky.com/v2/authorize?",
		},
		{
			name:     "doreamon custom",
			provider: "doreamon",
			baseURL:  "https://login.yss.example.com/",
			wantURL:  "https://login.yss.example.com/v2/authorize?",
		},
		{
			name:     "auth0 tenant",
			provider: "auth0",
			baseURL:  "https://acme.auth0.com",
			wantURL:  "https://acme.auth0.com/authorize?",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(&admincfg.Config{
				Auth: admincfg.Auth{
					Type: "oauth",
					OAuth: admincfg.AuthOAuth{
						Provider:     tc.provider,
						ClientID:     "client-id",
						ClientSecret: "client-secret",
						BaseURL:      tc.baseURL,
					},
				},
			}, rbac.New())

			var client gozooxoauth2.Client
			var clientErr error
			app := zoox.New()
			app.Get("/", func(ctx *zoox.Context) {
				client, clientErr = svc.newOAuthClient(ctx)
				ctx.String(http.StatusOK, "ok")
			})

			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://admin.example.com/", nil))

			if clientErr != nil {
				t.Fatalf("newOAuthClient failed: %v", clientErr)
			}

			var loginURL string
			client.Authorize("state-123", func(url string) {
				loginURL = url
			})
			if !strings.HasPrefix(loginURL, tc.wantURL) {
				t.Fatalf("authorize url = %q, want prefix %q", loginURL, tc.wantURL)
			}
		})
	}
}

// The default (unset) behavior stays the legacy login site for every existing config.
func TestNewOAuthClient_DefaultDoreamonURLIsLegacy(t *testing.T) {
	svc := New(&admincfg.Config{
		Auth: admincfg.Auth{
			Type: "oauth",
			OAuth: admincfg.AuthOAuth{
				Provider:     "doreamon",
				ClientID:     "client-id",
				ClientSecret: "client-secret",
			},
		},
	}, rbac.New())

	var client gozooxoauth2.Client
	var clientErr error
	app := zoox.New()
	app.Get("/", func(ctx *zoox.Context) {
		client, clientErr = svc.newOAuthClient(ctx)
		ctx.String(http.StatusOK, "ok")
	})
	app.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://admin.example.com/", nil))

	if clientErr != nil {
		t.Fatalf("newOAuthClient failed: %v", clientErr)
	}

	var loginURL string
	client.Authorize("state-123", func(url string) {
		loginURL = url
	})
	if !strings.HasPrefix(loginURL, "https://login.zcorky.com/v2/authorize?") {
		t.Fatalf("authorize url = %q, want the legacy login site", loginURL)
	}
	if !strings.Contains(loginURL, "redirect_uri=https%3A%2F%2Fadmin.example.com%2Fapi%2Fv1%2Fauth%2Foauth%2Fcallback") {
		t.Fatalf("expected the admin callback in the authorize url, got %q", loginURL)
	}
}
