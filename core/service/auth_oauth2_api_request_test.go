package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsOAuth2APIRequest(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		headers map[string]string
		want    bool
	}{
		{
			name:    "browser navigation (fetch metadata)",
			headers: map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate", "Accept": "text/html,application/xhtml+xml"},
			want:    false,
		},
		{
			name:    "iframe navigation",
			headers: map[string]string{"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "navigate", "Accept": "text/html"},
			want:    false,
		},
		{
			name:    "legacy browser navigation (no fetch metadata)",
			headers: map[string]string{"Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
			want:    false,
		},
		{
			name:    "fetch with json accept and fetch metadata",
			headers: map[string]string{"Sec-Fetch-Dest": "empty", "Sec-Fetch-Mode": "cors", "Accept": "application/json"},
			want:    true,
		},
		{
			name:    "fetch with default wildcard accept",
			headers: map[string]string{"Sec-Fetch-Dest": "empty", "Sec-Fetch-Mode": "cors", "Accept": "*/*"},
			want:    true,
		},
		{
			name:    "fetch metadata dest empty without mode",
			headers: map[string]string{"Sec-Fetch-Dest": "empty"},
			want:    true,
		},
		{
			name:    "fetch metadata mode cors without dest",
			headers: map[string]string{"Sec-Fetch-Mode": "cors"},
			want:    true,
		},
		{
			name:    "legacy XHR",
			headers: map[string]string{"X-Requested-With": "XMLHttpRequest", "Accept": "*/*"},
			want:    true,
		},
		{
			name:    "no hints at all (curl/httptest) keeps redirect flow",
			headers: map[string]string{},
			want:    false,
		},
		{
			name:    "accept json only (API client)",
			headers: map[string]string{"Accept": "application/json"},
			want:    true,
		},
		{
			name:    "accept json and html (axios-like)",
			headers: map[string]string{"Accept": "application/json, text/plain, */*"},
			want:    true,
		},
		{
			name:    "accept star only",
			headers: map[string]string{"Accept": "*/*"},
			want:    true,
		},
		{
			name:    "non-GET API call",
			method:  http.MethodPost,
			headers: map[string]string{},
			want:    true,
		},
		{
			name:    "form POST navigation",
			method:  http.MethodPost,
			headers: map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate", "Accept": "text/html"},
			want:    false,
		},
		{
			name:    "script subresource",
			headers: map[string]string{"Sec-Fetch-Dest": "script", "Sec-Fetch-Mode": "no-cors", "Accept": "*/*"},
			want:    true,
		},
		{
			name:    "event stream",
			headers: map[string]string{"Accept": "text/event-stream", "Sec-Fetch-Mode": "cors"},
			want:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			req := httptest.NewRequest(method, "http://oauth2.example.com/api/v1/status", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := isOAuth2APIRequest(req); got != tc.want {
				t.Fatalf("isOAuth2APIRequest() = %v, want %v (headers=%v)", got, tc.want, tc.headers)
			}
		})
	}

	if isOAuth2APIRequest(nil) {
		t.Fatal("isOAuth2APIRequest(nil) must be false")
	}
}

func TestOAuth2APIUnauthorizedError(t *testing.T) {
	var err error = &OAuth2APIUnauthorizedError{}
	if err.Error() == "" {
		t.Fatal("OAuth2APIUnauthorizedError must have a message")
	}
}
