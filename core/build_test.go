package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/jwt"
)

func TestBuild_RequestDelay(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "test.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "test-service",
						Port:     80,
						Protocol: "http",
						Request: service.Request{
							Delay: 100, // 100ms delay
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	if c == nil {
		t.Fatal("expected core instance, got nil")
	}

	// Verify the service has delay configured
	matchedService, err := MatchHost(cfg.Rules, rule.Backend{}, "test.example.com")
	if err != nil {
		t.Fatalf("failed to match host: %v", err)
	}

	if matchedService.Service.Request.Delay != 100 {
		t.Errorf("expected delay 100ms, got %d", matchedService.Service.Request.Delay)
	}

	// Verify delay duration conversion
	delayDuration := time.Duration(matchedService.Service.Request.Delay) * time.Millisecond
	expectedDuration := 100 * time.Millisecond
	if delayDuration != expectedDuration {
		t.Errorf("expected delay duration %v, got %v", expectedDuration, delayDuration)
	}
}

func TestBuild_RequestTimeout(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "test.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "test-service",
						Port:     80,
						Protocol: "http",
						Request: service.Request{
							Timeout: 30, // 30 seconds timeout
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	if c == nil {
		t.Fatal("expected core instance, got nil")
	}

	// Verify the service has timeout configured
	matchedService, err := MatchHost(cfg.Rules, rule.Backend{}, "test.example.com")
	if err != nil {
		t.Fatalf("failed to match host: %v", err)
	}

	if matchedService.Service.Request.Timeout != 30 {
		t.Errorf("expected timeout 30s, got %d", matchedService.Service.Request.Timeout)
	}

	// Verify timeout duration conversion
	timeoutDuration := time.Duration(matchedService.Service.Request.Timeout) * time.Second
	expectedDuration := 30 * time.Second
	if timeoutDuration != expectedDuration {
		t.Errorf("expected timeout duration %v, got %v", expectedDuration, timeoutDuration)
	}
}

func TestBuild_RequestDelayAndTimeout(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "test.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "test-service",
						Port:     80,
						Protocol: "http",
						Request: service.Request{
							Delay:   200, // 200ms delay
							Timeout: 60,  // 60 seconds timeout
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	if c == nil {
		t.Fatal("expected core instance, got nil")
	}

	// Verify the service has both delay and timeout configured
	matchedService, err := MatchHost(cfg.Rules, rule.Backend{}, "test.example.com")
	if err != nil {
		t.Fatalf("failed to match host: %v", err)
	}

	if matchedService.Service.Request.Delay != 200 {
		t.Errorf("expected delay 200ms, got %d", matchedService.Service.Request.Delay)
	}

	if matchedService.Service.Request.Timeout != 60 {
		t.Errorf("expected timeout 60s, got %d", matchedService.Service.Request.Timeout)
	}

	// Verify both duration conversions
	delayDuration := time.Duration(matchedService.Service.Request.Delay) * time.Millisecond
	timeoutDuration := time.Duration(matchedService.Service.Request.Timeout) * time.Second

	if delayDuration != 200*time.Millisecond {
		t.Errorf("expected delay duration 200ms, got %v", delayDuration)
	}

	if timeoutDuration != 60*time.Second {
		t.Errorf("expected timeout duration 60s, got %v", timeoutDuration)
	}
}

func TestBuild_RequestTimeoutContext(t *testing.T) {
	// Test that timeout creates a context with timeout
	timeout := int64(5) // 5 seconds
	timeoutDuration := time.Duration(timeout) * time.Second

	// Create a base context
	baseCtx := context.Background()

	// Create timeout context (simulating what build.go does)
	timeoutCtx, cancel := context.WithTimeout(baseCtx, timeoutDuration)
	defer cancel()

	// Verify the context has a deadline
	deadline, ok := timeoutCtx.Deadline()
	if !ok {
		t.Fatal("expected context to have a deadline")
	}

	// Verify the deadline is approximately timeoutDuration from now
	expectedDeadline := time.Now().Add(timeoutDuration)
	diff := expectedDeadline.Sub(deadline)
	if diff < -time.Second || diff > time.Second {
		t.Errorf("expected deadline to be approximately %v from now, got %v (diff: %v)", timeoutDuration, deadline, diff)
	}

	// Verify context is not done initially
	select {
	case <-timeoutCtx.Done():
		t.Fatal("expected context to not be done initially")
	default:
		// Good, context is not done
	}
}

func TestBuild_RequestDelayTiming(t *testing.T) {
	// Test that delay actually causes a delay
	delay := int64(100) // 100ms
	delayDuration := time.Duration(delay) * time.Millisecond

	start := time.Now()

	// Simulate delay (what build.go does)
	time.Sleep(delayDuration)

	elapsed := time.Since(start)

	// Verify the delay was approximately correct (allow some margin for timing)
	if elapsed < delayDuration-time.Millisecond*10 {
		t.Errorf("expected delay of at least %v, got %v", delayDuration-time.Millisecond*10, elapsed)
	}

	if elapsed > delayDuration+time.Millisecond*50 {
		t.Errorf("expected delay of at most %v, got %v", delayDuration+time.Millisecond*50, elapsed)
	}
}

func TestBuild_RequestTimeoutExpiration(t *testing.T) {
	// Test that timeout context expires correctly
	timeout := int64(1) // 1 second
	timeoutDuration := time.Duration(timeout) * time.Second

	// Create timeout context
	timeoutCtx, cancel := context.WithTimeout(context.Background(), timeoutDuration)
	defer cancel()

	// Verify context expires after timeout
	select {
	case <-timeoutCtx.Done():
		// Good, context expired
		elapsed := time.Since(time.Now().Add(-timeoutDuration))
		if elapsed < 0 {
			elapsed = -elapsed
		}
		if elapsed > time.Second*2 {
			t.Errorf("context expired too late, elapsed: %v", elapsed)
		}
	case <-time.After(timeoutDuration + time.Second):
		t.Fatal("expected context to expire within timeout duration")
	}
}

func TestBuild_RequestWithZeroDelayAndTimeout(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "test.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "test-service",
						Port:     80,
						Protocol: "http",
						Request: service.Request{
							Delay:   0, // No delay
							Timeout: 0, // No timeout
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	if c == nil {
		t.Fatal("expected core instance, got nil")
	}

	// Verify zero values are handled correctly
	matchedService, err := MatchHost(cfg.Rules, rule.Backend{}, "test.example.com")
	if err != nil {
		t.Fatalf("failed to match host: %v", err)
	}

	if matchedService.Service.Request.Delay != 0 {
		t.Errorf("expected delay 0, got %d", matchedService.Service.Request.Delay)
	}

	if matchedService.Service.Request.Timeout != 0 {
		t.Errorf("expected timeout 0, got %d", matchedService.Service.Request.Timeout)
	}
}

func TestBuild_RequestTimeoutInHTTPRequest(t *testing.T) {
	// Test that timeout is applied to HTTP request context
	timeout := int64(5) // 5 seconds
	timeoutDuration := time.Duration(timeout) * time.Second

	// Create a base HTTP request
	req, err := http.NewRequest("GET", "http://example.com", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	// Apply timeout to request context (simulating what build.go does in OnRequest)
	timeoutCtx, cancel := context.WithTimeout(req.Context(), timeoutDuration)
	_ = cancel // cancel will be called when request completes
	req = req.WithContext(timeoutCtx)

	// Verify the request context has a deadline
	deadline, ok := req.Context().Deadline()
	if !ok {
		t.Fatal("expected request context to have a deadline")
	}

	// Verify the deadline is approximately timeoutDuration from now
	expectedDeadline := time.Now().Add(timeoutDuration)
	diff := expectedDeadline.Sub(deadline)
	if diff < -time.Second || diff > time.Second {
		t.Errorf("expected deadline to be approximately %v from now, got %v (diff: %v)", timeoutDuration, deadline, diff)
	}
}

func TestBuild_HandlerBackendStatusCode(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						StatusCode: 201,
						Body:       "created",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	ins, ok := c.(*core)
	if !ok {
		t.Fatalf("failed to cast core instance")
	}
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/", nil)
	recorder := httptest.NewRecorder()
	ins.app.ServeHTTP(recorder, req)

	if recorder.Code != 201 {
		t.Fatalf("expected status code 201, got %d", recorder.Code)
	}
	if body := recorder.Body.String(); body != "created" {
		t.Fatalf("expected body 'created', got %q", body)
	}
}

func TestBuild_HandlerBackendHeadersAndJSONBody(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Service: service.Service{
						Name: "upstream-service",
						Port: 8080,
					},
				},
				Paths: []rule.Path{
					{
						Path: "/custom/handler/json",
						Backend: rule.Backend{
							Type: backendTypeHandler,
							Handler: rule.Handler{
								Headers: map[string]string{
									"Content-Type": "application/json",
								},
								Body: `{"message":"Hello, World!"}`,
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}

	ins, ok := c.(*core)
	if !ok {
		t.Fatalf("failed to cast core instance")
	}
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/custom/handler/json", nil)
	recorder := httptest.NewRecorder()
	ins.app.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", recorder.Code)
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("expected Content-Type contains application/json, got %q", contentType)
	}
	if body := recorder.Body.String(); body != `{"message":"Hello, World!"}` {
		t.Fatalf("expected json body, got %q", body)
	}
}

func TestBuild_HandlerBackendFileServer(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "home.html"), []byte("file-server-home"), 0o644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "asset.txt"), []byte("asset-content"), 0o644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:      handlerTypeFileServer,
						RootDir:   tempDir,
						IndexFile: "home.html",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	reqIndex := httptest.NewRequest(http.MethodGet, "http://handler.example.work/", nil)
	recIndex := httptest.NewRecorder()
	ins.app.ServeHTTP(recIndex, reqIndex)
	if recIndex.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", recIndex.Code)
	}
	if body := recIndex.Body.String(); body != "file-server-home" {
		t.Fatalf("expected index content, got %q", body)
	}

	reqFile := httptest.NewRequest(http.MethodGet, "http://handler.example.work/asset.txt", nil)
	recFile := httptest.NewRecorder()
	ins.app.ServeHTTP(recFile, reqFile)
	if recFile.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", recFile.Code)
	}
	if body := recFile.Body.String(); body != "asset-content" {
		t.Fatalf("expected file content, got %q", body)
	}
}

func TestBuild_HandlerBackendTemplates(t *testing.T) {
	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "index.html"), []byte("<h1>{{.Path}}</h1>"), 0o644); err != nil {
		t.Fatalf("failed to write template: %v", err)
	}

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:    handlerTypeTemplates,
						RootDir: tempDir,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "<h1>/</h1>" {
		t.Fatalf("expected rendered template body, got %q", body)
	}
}

func TestBuild_HandlerBackendScriptJavaScript(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:   handlerTypeScript,
						Engine: scriptEngineJavaScript,
						Script: `
ctx.status = 202
ctx.type = "application/json"
ctx.body = JSON.stringify({
  method: ctx.method,
  path: ctx.path,
})
ctx.setHeader("X-Script", "javascript")
ctx.response.setHeader("X-Response", "ok")
`,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/demo", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected status code 202, got %d", rec.Code)
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("expected Content-Type contains application/json, got %q", contentType)
	}
	if rec.Header().Get("X-Script") != "javascript" {
		t.Fatalf("expected X-Script header")
	}
	if rec.Header().Get("X-Response") != "ok" {
		t.Fatalf("expected X-Response header")
	}
	if body := rec.Body.String(); body != `{"method":"GET","path":"/demo"}` {
		t.Fatalf("unexpected response body: %q", body)
	}
}

func TestBuild_HandlerBackendScriptGo(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:   handlerTypeScript,
						Engine: scriptEngineGo,
						Script: `
ctx.SetHeader("X-Handler-Engine", "go")
ctx.String(200, ctx.Method+" "+ctx.Path)
`,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://handler.example.work/go-script", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Handler-Engine") != "go" {
		t.Fatalf("expected X-Handler-Engine header")
	}
	if body := rec.Body.String(); body != "POST /go-script" {
		t.Fatalf("unexpected response body: %q", body)
	}
}

func TestBuild_HandlerBackendScriptJavaScriptStatusAlias(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:   handlerTypeScript,
						Engine: scriptEngineJavaScript,
						Script: `
ctx.response.status_code = 204
if (ctx.status !== 204) {
  throw new Error("ctx.status alias getter failed")
}
ctx.status = 206
ctx.type = "text/plain"
ctx.body = "status=" + ctx.status
`,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/status-alias", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected status code 206, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "status=206" {
		t.Fatalf("unexpected response body: %q", body)
	}
}

func TestBuild_HandlerBackendScriptJavaScriptResponseSetHeader(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "handler.example.work",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Type:   handlerTypeScript,
						Engine: scriptEngineJavaScript,
						Script: `
ctx.response.setHeader("X-From-Response", "1")
ctx.setHeader("X-From-Ctx", "1")
ctx.body = "ok"
`,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("failed to create core: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("failed to build core: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://handler.example.work/headers", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status code 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-From-Response") != "1" {
		t.Fatalf("expected X-From-Response header")
	}
	if rec.Header().Get("X-From-Ctx") != "1" {
		t.Fatalf("expected X-From-Ctx header")
	}
}

func TestBuild_HTTP2HTTP3ZooxConfig(t *testing.T) {
	cfg := &Config{
		Port:      8080,
		EnableH2C: true,
		HTTPS: HTTPS{
			Port:              8443,
			EnableHTTP3:       true,
			HTTP3Port:         8443,
			HTTP3AltSvcMaxAge: 3600,
		},
		Rules: []rule.Rule{
			{
				Host: "h.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "svc",
						Port:     80,
						Protocol: "http",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	if !ins.app.Config.EnableH2C {
		t.Error("expected EnableH2C propagated to zoox")
	}
	if !ins.app.Config.EnableHTTP3 {
		t.Error("expected EnableHTTP3 propagated to zoox")
	}
	if ins.app.Config.HTTP3Port != 8443 {
		t.Errorf("HTTP3Port: got %d want 8443", ins.app.Config.HTTP3Port)
	}
	if ins.app.Config.HTTP3AltSvcMaxAge != 3600 {
		t.Errorf("HTTP3AltSvcMaxAge: got %d want 3600", ins.app.Config.HTTP3AltSvcMaxAge)
	}
}

func TestBuild_RedirectFromHTTP_Permanent(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		HTTPS: HTTPS{
			Port: 443,
			RedirectFromHTTP: RedirectFromHTTP{
				Enabled:   true,
				Permanent: true,
			},
		},
		Rules: []rule.Rule{
			{
				Host: "example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://example.com/orders?id=1", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("expected status code 301, got %d", rec.Code)
	}

	if location := rec.Header().Get("Location"); location != "https://example.com/orders?id=1" {
		t.Fatalf("expected https redirect location, got %q", location)
	}
}

func TestBuild_RedirectFromHTTP_WithOriginMethodAndBody_Temporary(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		HTTPS: HTTPS{
			Port: 443,
			RedirectFromHTTP: RedirectFromHTTP{
				Enabled:                 true,
				Permanent:               false,
				WithOriginMethodAndBody: true,
			},
		},
		Rules: []rule.Rule{
			{
				Host: "example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://example.com/submit", strings.NewReader("payload"))
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected status code 307, got %d", rec.Code)
	}

	if location := rec.Header().Get("Location"); location != "https://example.com/submit" {
		t.Fatalf("expected https redirect location, got %q", location)
	}
}

func TestBuild_RedirectFromHTTP_WithOriginMethodAndBody_Permanent(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		HTTPS: HTTPS{
			Port: 443,
			RedirectFromHTTP: RedirectFromHTTP{
				Enabled:                 true,
				Permanent:               true,
				WithOriginMethodAndBody: true,
			},
		},
		Rules: []rule.Rule{
			{
				Host: "example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodPut, "http://example.com/res", strings.NewReader("data"))
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("expected status code 308, got %d", rec.Code)
	}

	if location := rec.Header().Get("Location"); location != "https://example.com/res" {
		t.Fatalf("expected https redirect location, got %q", location)
	}
}

func TestBuild_BackendRedirect_WithOriginMethodAndBody(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "redir.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL:                     "https://target.example/over",
						Permanent:               true,
						WithOriginMethodAndBody: true,
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://redir.example.com/old?q=1", strings.NewReader("payload"))
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("expected status code 308, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://target.example/over" {
		t.Fatalf("expected Location header, got %q", location)
	}
}

func TestBuild_RedirectOnlyHost_OmitsService(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "only-redirect.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL: "https://www.example.com/welcome",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://only-redirect.example.com/any/path", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://www.example.com/welcome" {
		t.Fatalf("expected Location header, got %q", location)
	}
}

func TestBuild_BackendRedirect_FullURLHostOnly_PreservesPath(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "old.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL: "https://new.example.com",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://old.example.com/docs/guide?lang=en", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://new.example.com/docs/guide?lang=en" {
		t.Fatalf("expected Location with preserved path and query, got %q", location)
	}
}

func TestBuild_HostRedirect_SkippedWhenPathServiceMatches(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("api-ok"))
	}))
	defer upstream.Close()

	host, portStr, err := net.SplitHostPort(upstream.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("Atoi: %v", err)
	}

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL: "https://www.example.com",
					},
				},
				Paths: []rule.Path{
					{
						Path: "^/api/",
						Backend: rule.Backend{
							Service: service.Service{
								Name:     host,
								Port:     int64(port),
								Protocol: "http",
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/api/users", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected path service to proxy (200), got %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if body := rec.Body.String(); body != "api-ok" {
		t.Fatalf("expected upstream body, got %q", body)
	}
}

func TestBuild_HostRedirect_FallsBackWhenNoPathMatches(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "app.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL: "https://www.example.com",
					},
				},
				Paths: []rule.Path{
					{
						Path: "^/api/",
						Backend: rule.Backend{
							Service: service.Service{
								Name:     "api-svc",
								Port:     8080,
								Protocol: "http",
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/docs/guide", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://www.example.com/docs/guide" {
		t.Fatalf("expected host redirect with preserved path, got %q", location)
	}
}

func TestBuild_BackendRedirect_RegexHost_CaptureInURL(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host:     `^bigscreen-([^.]+)\.ys\.example\.com$`,
				HostType: "regex",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL: "https://bigscreen-$1.yss.example.com",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://bigscreen-acme.ys.example.com/dashboard", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://bigscreen-acme.yss.example.com/dashboard" {
		t.Fatalf("expected expanded Location with request path, got %q", location)
	}
}

func TestBuild_PathRedirect_WithPathCaptureInURL(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "api.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "upstream",
						Port:     8080,
					},
				},
				Paths: []rule.Path{
					{
						Path: `^/r/([^/]+)$`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "https://seg.${path.1}.example.com/pipeline",
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://api.example.com/r/zone99", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "https://seg.zone99.example.com/pipeline" {
		t.Fatalf("expected expanded Location, got %q", location)
	}
}

func TestBuild_PathRedirect_RegexPatterns(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "redirect.example.com",
				Backend: rule.Backend{
					Redirect: rule.Redirect{
						URL:       "https://new.example.com",
						Permanent: true,
					},
				},
				Paths: []rule.Path{
					{
						Path: `/legacy/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL:       "https://archive.example.com/docs",
								Permanent: true,
							},
						},
					},
					{
						Path: `/go/([^/]+)$`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "https://seg.${path.1}.example.com/app",
							},
						},
					},
					{
						Path: `/promo$`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "https://campaign.example.com/special",
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	tests := []struct {
		name         string
		requestPath  string
		wantCode     int
		wantLocation string
	}{
		{
			name:         "prefix path redirect fixed destination",
			requestPath:  "/legacy/release-notes",
			wantCode:     http.StatusMovedPermanently,
			wantLocation: "https://archive.example.com/docs",
		},
		{
			name:         "regex capture in redirect url",
			requestPath:  "/go/zone99",
			wantCode:     http.StatusFound,
			wantLocation: "https://seg.zone99.example.com/app",
		},
		{
			name:         "exact path redirect",
			requestPath:  "/promo",
			wantCode:     http.StatusFound,
			wantLocation: "https://campaign.example.com/special",
		},
		{
			name:         "non matching path uses host redirect with preserved path",
			requestPath:  "/docs/guide?lang=en",
			wantCode:     http.StatusMovedPermanently,
			wantLocation: "https://new.example.com/docs/guide?lang=en",
		},
		{
			name:         "similar but non exact path skips promo rule",
			requestPath:  "/promo/extra",
			wantCode:     http.StatusMovedPermanently,
			wantLocation: "https://new.example.com/promo/extra",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://redirect.example.com"+tt.requestPath, nil)
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)

			if rec.Code != tt.wantCode {
				t.Fatalf("expected status %d, got %d", tt.wantCode, rec.Code)
			}
			if location := rec.Header().Get("Location"); location != tt.wantLocation {
				t.Fatalf("expected Location %q, got %q", tt.wantLocation, location)
			}
		})
	}
}

// Path-level redirects default to the configured url as written; preserve_path restores whole-site semantics.
func TestBuild_PathRedirect_RequestPathHandling(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "legacy.example.com",
				Paths: []rule.Path{
					{
						Path: `/fixed/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "https://new.example.com",
							},
						},
					},
					{
						Path: `/fixed-root/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "https://new.example.com/",
							},
						},
					},
					{
						Path: `/scheme-less/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL: "new.example.com:8443",
							},
						},
					},
					{
						Path: `/keep/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL:          "https://new.example.com",
								PreservePath: true,
							},
						},
					},
					{
						Path: `/keep-explicit/`,
						Backend: rule.Backend{
							Redirect: rule.Redirect{
								URL:          "https://new.example.com/landing",
								PreservePath: true,
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	tests := []struct {
		name        string
		requestPath string
		host        string
		want        string
	}{
		{
			name:        "no preserve_path drops request path and query",
			requestPath: "/fixed/guide?lang=en",
			host:        "legacy.example.com",
			want:        "https://new.example.com",
		},
		{
			name:        "no preserve_path drops request path for root url",
			requestPath: "/fixed-root/guide?lang=en",
			host:        "legacy.example.com",
			want:        "https://new.example.com/",
		},
		{
			name:        "no preserve_path resolves scheme-less url against request scheme",
			requestPath: "/scheme-less/guide?lang=en",
			host:        "legacy.example.com",
			want:        "http://new.example.com:8443",
		},
		{
			name:        "preserve_path keeps request path and query",
			requestPath: "/keep/guide?lang=en",
			host:        "legacy.example.com",
			want:        "https://new.example.com/keep/guide?lang=en",
		},
		{
			name:        "preserve_path still respects explicit url path",
			requestPath: "/keep-explicit/guide?lang=en",
			host:        "legacy.example.com",
			want:        "https://new.example.com/landing",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tt.host+tt.requestPath, nil)
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)

			if rec.Code != http.StatusFound {
				t.Fatalf("expected status code 302, got %d", rec.Code)
			}
			if location := rec.Header().Get("Location"); location != tt.want {
				t.Fatalf("expected Location %q, got %q", tt.want, location)
			}
		})
	}
}

func TestCompileRouterIndex_InvalidPathRedirectRegex(t *testing.T) {
	rules := []rule.Rule{
		{
			Host: "redirect.example.com",
			Backend: rule.Backend{
				Redirect: rule.Redirect{URL: "https://new.example.com"},
			},
			Paths: []rule.Path{
				{
					Path: `[unclosed`,
					Backend: rule.Backend{
						Redirect: rule.Redirect{URL: "https://bad.example.com"},
					},
				},
			},
		},
	}

	_, err := compileRouterIndex(rules, rule.Backend{})
	if err == nil {
		t.Fatal("expected compile error for invalid path regex")
	}
	if !strings.Contains(err.Error(), "paths[0]") {
		t.Fatalf("expected paths[0] in error, got: %v", err)
	}
}

func TestBuild_RedirectFromHTTP_WithCustomHTTPSPortAndExcludePath(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		HTTPS: HTTPS{
			Port: 8443,
			RedirectFromHTTP: RedirectFromHTTP{
				Enabled:      true,
				Permanent:    false,
				ExcludePaths: []string{"/healthz"},
			},
		},
		Rules: []rule.Rule{
			{
				Host: "example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	reqRedirect := httptest.NewRequest(http.MethodGet, "http://example.com/api", nil)
	recRedirect := httptest.NewRecorder()
	ins.app.ServeHTTP(recRedirect, reqRedirect)
	if recRedirect.Code != http.StatusFound {
		t.Fatalf("expected status code 302, got %d", recRedirect.Code)
	}
	if location := recRedirect.Header().Get("Location"); location != "https://example.com:8443/api" {
		t.Fatalf("expected redirect location with https port, got %q", location)
	}

	reqExcluded := httptest.NewRequest(http.MethodGet, "http://example.com/healthz", nil)
	recExcluded := httptest.NewRecorder()
	ins.app.ServeHTTP(recExcluded, reqExcluded)
	if recExcluded.Code != http.StatusOK {
		t.Fatalf("expected excluded path to skip redirect and return 200, got %d", recExcluded.Code)
	}
}

func TestBuild_RedirectFromHTTP_NotEnabled(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		HTTPS: HTTPS{
			Port: 443,
			RedirectFromHTTP: RedirectFromHTTP{
				Enabled: false,
			},
		},
		Rules: []rule.Rule{
			{
				Host: "example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status code 200 when not enabled, got %d", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Auth integration tests — ensure that authentication is enforced at the HTTP
// handler level, not just at the service.ValidateAuth unit level.
// ---------------------------------------------------------------------------

// buildBasicAuthRule returns a minimal Config with a handler-backed rule
// (avoids needing a live upstream) whose service layer has basic auth.
// We use a static-response handler as the "upstream" so we can confirm a
// 200 is served only when credentials are valid.
func buildBasicAuthConfig(host string, users []service.BasicUser) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: host,
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999, // unreachable — auth must reject before DNS/proxy
						Auth: service.Auth{
							Type:  "basic",
							Basic: service.BasicAuth{Users: users},
						},
					},
				},
			},
		},
	}
}

// TestBuild_BasicAuth_NoCredentials_Returns401 verifies that a request without
// an Authorization header is rejected with HTTP 401 and a WWW-Authenticate header.
func TestBuild_BasicAuth_NoCredentials_Returns401(t *testing.T) {
	cfg := buildBasicAuthConfig("secure.example.com", []service.BasicUser{
		{Username: "admin", Password: "admin123"},
	})

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://secure.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing credentials, got %d", rec.Code)
	}
	wwwAuth := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, "Basic") {
		t.Fatalf("expected WWW-Authenticate: Basic ..., got %q", wwwAuth)
	}
}

// TestBuild_BasicAuth_WrongCredentials_Returns401 verifies that wrong credentials
// are rejected.
func TestBuild_BasicAuth_WrongCredentials_Returns401(t *testing.T) {
	cfg := buildBasicAuthConfig("secure.example.com", []service.BasicUser{
		{Username: "admin", Password: "admin123"},
	})

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://secure.example.com/", nil)
	req.SetBasicAuth("admin", "wrongpassword")
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong credentials, got %d", rec.Code)
	}
}

// TestBuild_BasicAuth_MultiUser_ValidCredentials_Passes verifies that all configured
// users can authenticate successfully (auth is not short-circuiting to 401 for everyone).
// A valid login reaches the proxy stage; since the upstream is unavailable the response
// will NOT be 401 — any non-401 code confirms the auth gate was passed.
func TestBuild_BasicAuth_MultiUser_ValidCredentials_Passes(t *testing.T) {
	users := []service.BasicUser{
		{Username: "admin", Password: "admin123"},
		{Username: "user1", Password: "user123"},
		{Username: "user2", Password: "user456"},
	}

	// Spin up a minimal echo upstream so the proxy has somewhere to connect.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("upstream-ok"))
	}))
	defer upstream.Close()

	// Parse host and port from upstream URL.
	upstreamAddr := strings.TrimPrefix(upstream.URL, "http://")
	var upstreamHost string
	var upstreamPort int64
	if _, err := fmt.Sscanf(upstreamAddr, "%s", &upstreamAddr); err == nil {
		parts := strings.Split(upstreamAddr, ":")
		if len(parts) == 2 {
			upstreamHost = parts[0]
			fmt.Sscanf(parts[1], "%d", &upstreamPort)
		}
	}
	if upstreamHost == "" {
		upstreamHost = "127.0.0.1"
		upstreamPort = 9999
	}

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "multiauth.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     upstreamHost,
						Port:     upstreamPort,
						Auth: service.Auth{
							Type:  "basic",
							Basic: service.BasicAuth{Users: users},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	for _, u := range users {
		t.Run(u.Username, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://multiauth.example.com/", nil)
			req.SetBasicAuth(u.Username, u.Password)
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)

			// A valid credential must NOT return 401.
			if rec.Code == http.StatusUnauthorized {
				t.Fatalf("user %q: expected auth to pass (non-401), but got 401", u.Username)
			}
		})
	}
}

// TestBuild_BasicAuth_MultiUser_WrongCredentials_Returns401 ensures that an
// unrecognised user against the multi-user list is still rejected.
func TestBuild_BasicAuth_MultiUser_WrongCredentials_Returns401(t *testing.T) {
	users := []service.BasicUser{
		{Username: "admin", Password: "admin123"},
		{Username: "user1", Password: "user123"},
		{Username: "user2", Password: "user456"},
	}

	cfg := buildBasicAuthConfig("multiauth.example.com", users)

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	wrongCreds := []struct{ user, pass string }{
		{"admin", "badpass"},
		{"unknown", "admin123"},
		{"user2", "user123"}, // right user, wrong password
	}
	for _, tc := range wrongCreds {
		t.Run(tc.user+":"+tc.pass, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://multiauth.example.com/", nil)
			req.SetBasicAuth(tc.user, tc.pass)
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d for %s:%s", rec.Code, tc.user, tc.pass)
			}
		})
	}
}

// TestBuild_BearerAuth_NoCredentials_Returns401 verifies 401 when no Bearer token present.
func TestBuild_BearerAuth_NoCredentials_Returns401(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "api.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999,
						Auth: service.Auth{
							Type: "bearer",
							Bearer: service.BearerAuth{
								Tokens: []string{"secret-token"},
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://api.example.com/v1/data", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	wwwAuth := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, "Bearer") {
		t.Fatalf("expected WWW-Authenticate: Bearer, got %q", wwwAuth)
	}
}

// TestBuild_BearerAuth_InvalidToken_Returns401 verifies that a wrong token is rejected.
func TestBuild_BearerAuth_InvalidToken_Returns401(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "api.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999,
						Auth: service.Auth{
							Type: "bearer",
							Bearer: service.BearerAuth{
								Tokens: []string{"secret-token"},
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://api.example.com/v1/data", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong bearer token, got %d", rec.Code)
	}
}

// TestBuild_NoAuth_RequestPassesThrough ensures that routes without auth configured
// do not incorrectly block requests (i.e., the auth fix does not regress no-auth routes).
// The handler backend responds directly so we can assert 200.
func TestBuild_NoAuth_RequestPassesThrough(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "open.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "open-access",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://open.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for open route, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "open-access" {
		t.Fatalf("unexpected body %q", body)
	}
}

// ---------------------------------------------------------------------------
// OAuth2 integration tests — verify redirect, callback, and connect headers.
// ---------------------------------------------------------------------------

// buildOAuth2Config returns a minimal Config with an OAuth2-protected route.
// The upstream is a handler backend so we can verify behavior without a real
// OAuth2 provider.
func buildOAuth2Config(host string, provider string) *Config {
	return &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: host,
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999,
						Auth: service.Auth{
							Type: "oauth2",
							OAuth2: service.OAuth2Auth{
								Provider:     provider,
								ClientID:     "test-client-id",
								ClientSecret: "test-client-secret",
							},
						},
					},
				},
			},
		},
	}
}

func TestBuild_OAuth2_NoSession_RedirectsToProvider(t *testing.T) {
	cfg := buildOAuth2Config("oauth2.example.com", "github")

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	// Without a session, should redirect to the provider.
	if rec.Code != http.StatusTemporaryRedirect && rec.Code != http.StatusFound {
		t.Fatalf("expected 302/307 redirect to provider, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if location == "" {
		t.Fatal("expected Location header in redirect response")
	}
	if !strings.Contains(location, "github.com") {
		t.Fatalf("expected redirect URL to contain provider host, got: %s", location)
	}

	// Verify session cookie is set (for CSRF state + redirect URL).
	setCookie := rec.Header().Get("Set-Cookie")
	if setCookie == "" {
		t.Fatal("expected Set-Cookie header in redirect response")
	}
}

func TestBuild_OAuth2_Callback_StateMismatch_RestartsThenStops(t *testing.T) {
	ins := newOAuth2LoopTestCore(t, 1)
	target := "http://oauth2.example.com/oauth2/callback?code=abc123&state=badstate"

	// 1st stale-state callback: clear the unusable cookie and restart the login
	// flow instead of returning a 401 that used to require an ingress restart.
	var cookies []*http.Cookie
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation(target, cookies))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected a restart redirect to the provider, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "authorize") || !strings.Contains(loc, "state=") {
		t.Fatalf("expected the provider authorize URL, got %q", loc)
	}
	cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)

	// 2nd failure within the window: one automatic recovery (redirect back to the
	// page), not a page and not another silent round.
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation(target, cookies))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected a recovery redirect, got %d", rec.Code)
	}
	if rec.Header().Get("X-Ingress-Auth-Recover") != "1" {
		t.Fatalf("expected X-Ingress-Auth-Recover: 1, got %q", rec.Header().Get("X-Ingress-Auth-Recover"))
	}
	cookies = mergeSetCookies(cookies, rec.Result().Cookies()...)

	// 3rd failure after the recovery: the retry failed too, so answer the page
	// instead of redirecting forever.
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, browserNavigation(target, cookies))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after the failed recovery, got %d", rec.Code)
	}
	if rec.Header().Get("X-Ingress-Auth-Loop") != "1" {
		t.Fatalf("expected X-Ingress-Auth-Loop: 1, got %q", rec.Header().Get("X-Ingress-Auth-Loop"))
	}
}

func TestBuild_OAuth2_UnsupportedProvider_ReturnsError(t *testing.T) {
	cfg := buildOAuth2Config("oauth2.example.com", "unsupported-provider")

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsupported provider, got %d", rec.Code)
	}
}

func TestBuild_OAuth2_SupportsMultipleProviders(t *testing.T) {
	providers := []string{"github", "gitlab", "google", "feishu", "microsoft"}
	for _, p := range providers {
		t.Run(p, func(t *testing.T) {
			cfg := buildOAuth2Config(p+".example.com", p)
			c, err := New("test-version", cfg)
			if err != nil {
				t.Fatalf("New %s: %v", p, err)
			}
			ins := c.(*core)
			if err := ins.build(); err != nil {
				t.Fatalf("build %s: %v", p, err)
			}

			req := httptest.NewRequest(http.MethodGet, "http://"+p+".example.com/protected", nil)
			rec := httptest.NewRecorder()
			ins.app.ServeHTTP(rec, req)

			// Should redirect to the provider.
			if rec.Code < 300 || rec.Code >= 400 {
				t.Fatalf("%s: expected 3xx redirect, got %d", p, rec.Code)
			}
			location := rec.Header().Get("Location")
			if location == "" {
				t.Fatalf("%s: expected Location header", p)
			}
		})
	}
}

func TestBuild_NoAuth_StillWorksWithOAuth2RoutesPresent(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "oauth2.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Protocol: "http",
						Name:     "127.0.0.1",
						Port:     9999,
						Auth: service.Auth{
							Type: "oauth2",
							OAuth2: service.OAuth2Auth{
								Provider:     "github",
								ClientID:     "test",
								ClientSecret: "test",
							},
						},
					},
				},
			},
			{
				Host: "open.example.com",
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "open-ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	// Unprotected route should still work.
	req := httptest.NewRequest(http.MethodGet, "http://open.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for open route, got %d", rec.Code)
	}
	if body := rec.Body.String(); body != "open-ok" {
		t.Fatalf("unexpected body %q", body)
	}

	// OAuth2 route should redirect.
	req2 := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected", nil)
	rec2 := httptest.NewRecorder()
	ins.app.ServeHTTP(rec2, req2)

	if rec2.Code < 300 || rec2.Code >= 400 {
		t.Fatalf("expected 3xx redirect for oauth2 route, got %d", rec2.Code)
	}
}

func TestBuild_RateLimit_Returns429(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "limited.example.com",
				RateLimit: rule.RateLimit{
					Requests: 1,
					Period:   60,
					Key:      "ip",
				},
				Backend: rule.Backend{
					Type: backendTypeHandler,
					Handler: rule.Handler{
						Body: "ok",
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://limited.example.com/", nil)
	req.RemoteAddr = "198.51.100.1:1234"
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request expected 200, got %d", rec.Code)
	}

	rec2 := httptest.NewRecorder()
	ins.app.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request expected 429, got %d", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") != "" {
		t.Fatal("Retry-After should not be set")
	}
	if rec2.Header().Get("X-Ingress-RateLimit") != "1" {
		t.Fatalf("X-Ingress-RateLimit: got %q", rec2.Header().Get("X-Ingress-RateLimit"))
	}
	if rec2.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("X-RateLimit-Remaining: got %q", rec2.Header().Get("X-RateLimit-Remaining"))
	}
}

func TestBuild_GlobalRateLimit_Returns429(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		RateLimit: rule.RateLimit{
			Requests: 1,
			Period:   60,
			Key:      "global",
		},
		Rules: []rule.Rule{
			{
				Host: "open.example.com",
				Backend: rule.Backend{
					Type:    backendTypeHandler,
					Handler: rule.Handler{Body: "ok"},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://open.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request expected 200, got %d", rec.Code)
	}

	rec2 := httptest.NewRecorder()
	ins.app.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("second request expected 429, got %d", rec2.Code)
	}
}

func TestBuild_JWTAuth_ValidToken_PassesAuth(t *testing.T) {
	secret := "integration-jwt-secret"
	j := jwt.New(secret, &jwt.Options{
		Algorithm: jwt.AlgHS256,
		IssuedAt:  time.Now().Unix(),
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	token, err := j.Sign(map[string]interface{}{"sub": "tester"})
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "jwt-pass.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "127.0.0.1",
						Port:     9999,
						Protocol: "http",
						Auth: service.Auth{
							Type: "jwt",
							JWT:  service.JWTAuth{Secret: secret},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://jwt-pass.example.com/", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("valid jwt should pass auth, got 401")
	}
}

func TestBuild_JWTAuth_InvalidToken_Returns401(t *testing.T) {
	cfg := &Config{
		Port: 8080,
		Rules: []rule.Rule{
			{
				Host: "jwt.example.com",
				Backend: rule.Backend{
					Service: service.Service{
						Name:     "127.0.0.1",
						Port:     9999,
						Protocol: "http",
						Auth: service.Auth{
							Type: "jwt",
							JWT: service.JWTAuth{
								Secret: "jwt-test-secret",
							},
						},
					},
				},
			},
		},
	}

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://jwt.example.com/", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
}

// TestBuild_OAuth2_CustomRedirectURLCallback covers a redirect_url whose path is
// not the default /oauth2/callback (e.g. a provider-registered
// /login/doreamon/callback): the callback must be handled by ingress instead of
// being treated as a protected page (which caused an /authorize <-> /callback loop).
func TestBuild_OAuth2_CustomRedirectURLCallback(t *testing.T) {
	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.Rules[0].Backend.Service.Auth.OAuth2.RedirectURL = "http://oauth2.example.com/login/doreamon/callback"

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	beforeStateMiss := service.GetOAuth2Metrics().CallbackStateMissTotal
	req := httptest.NewRequest(http.MethodGet,
		"http://oauth2.example.com/login/doreamon/callback?code=abc123&state=deadbeef", nil)
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected a restart redirect to the provider, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "/v2/authorize") || !strings.Contains(loc, "state=") {
		t.Fatalf("expected the custom callback to restart the login, got %q", loc)
	}
	if service.GetOAuth2Metrics().CallbackStateMissTotal != beforeStateMiss+1 {
		t.Fatal("custom callback path must be handled as a callback, not as a protected page")
	}

	// The same path without code/state is still the callback: it restarts the
	// login too and must never be proxied to the upstream.
	beforeIncomplete := service.GetOAuth2Metrics().CallbackIncompleteTotal
	req = httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/login/doreamon/callback", nil)
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected a restart redirect for a callback without code/state, got %d", rec.Code)
	}
	if service.GetOAuth2Metrics().CallbackIncompleteTotal != beforeIncomplete+1 {
		t.Fatal("callback without code/state must be handled as an incomplete callback")
	}
}

// oauth2FakeProviderTransport intercepts the provider token/user HTTP calls so the
// full OAuth2 callback path can be tested without network access.
type oauth2FakeProviderTransport struct {
	tokenStatus int
	tokenBody   string
	tokenErr    error
}

func (f *oauth2FakeProviderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := ""
	status := http.StatusOK
	switch req.URL.Path {
	case "/token":
		if f.tokenErr != nil {
			return nil, f.tokenErr
		}
		status = f.tokenStatus
		if status == 0 {
			status = http.StatusOK
		}
		body = f.tokenBody
		if body == "" {
			body = `{"access_token":"fake-access-token","refresh_token":"fake-refresh-token","expires_in":3600,"token_type":"Bearer"}`
		}
	case "/user":
		body = `{"id":"1","username":"alice","email":"alice@example.com","nickname":"Alice",` +
			`"avatar":"https://example.com/avatar.png","permissions":["p1","p2"],"groups":["g1"]}`
	default:
		return nil, fmt.Errorf("unexpected provider request: %s", req.URL.String())
	}

	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

// findSessionCookie returns the *last* gsession cookie written: a single response
// can flush the session several times (flow updates, user, token cleanup) and the
// last Set-Cookie wins in the browser.
func findSessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	var found *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "gsession" {
			found = c
		}
	}
	return found
}

// startOAuth2Login performs the unauthenticated request and returns the CSRF state
// plus the session cookie carrying the in-flight flow.
func startOAuth2Login(t *testing.T, ins *core) (string, []*http.Cookie) {
	t.Helper()
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected?tab=1", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 to provider, got %d", rec.Code)
	}
	loginURL, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse provider URL: %v", err)
	}
	state := loginURL.Query().Get("state")
	if state == "" {
		t.Fatal("expected a CSRF state in the provider URL")
	}
	if cookies := oauth2LoginCookies(rec); len(cookies) == 0 {
		t.Fatal("expected login cookies carrying the in-flight flow")
	}
	return state, oauth2LoginCookies(rec)
}

// oauth2LoginCookies returns every cookie written by the login redirect (session
// + flow cookies); a browser sends all of them back on the callback.
func oauth2LoginCookies(rec *httptest.ResponseRecorder) []*http.Cookie {
	return rec.Result().Cookies()
}

func serveOAuth2Callback(ins *core, callbackPath, state string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet,
		"http://oauth2.example.com"+callbackPath+"?code=fake-code&state="+url.QueryEscape(state), nil)
	for _, cookie := range cookies {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	return rec
}

// newOAuth2TestCore builds an ingress core with a doreamon OAuth2 route and a
// stable session key so session cookies round-trip across requests.
func newOAuth2TestCore(t *testing.T) *core {
	t.Helper()
	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.SecretKey = "test-secret"

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}
	return ins
}

// TestBuild_OAuth2_Callback_Success exercises the full callback: state validation,
// provider token/user exchange, session persistence and redirect back to the
// original URL.
func TestBuild_OAuth2_Callback_Success(t *testing.T) {
	orig := http.DefaultTransport
	http.DefaultTransport = &oauth2FakeProviderTransport{}
	t.Cleanup(func() { http.DefaultTransport = orig })

	ins := newOAuth2TestCore(t)

	// 1. Protected page -> redirect to provider with a CSRF state.
	state, loginCookies := startOAuth2Login(t, ins)

	// 2. Callback with the code -> token exchange (faked) -> redirect back.
	rec := serveOAuth2Callback(ins, "/oauth2/callback", state, loginCookies)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 after a successful login, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/protected?tab=1") {
		t.Fatalf("expected redirect back to the original URL, got %q", loc)
	}
	sessionCookie := findSessionCookie(rec)
	if sessionCookie == nil {
		t.Fatal("expected the authenticated session cookie to be written")
	}

	// 3. The following request is authenticated: no more redirect to the provider.
	req := httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie.Name, Value: sessionCookie.Value})
	rec = httptest.NewRecorder()
	ins.app.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("authenticated request must not be rejected, got %d", rec.Code)
	}
	if rec.Code == http.StatusFound && strings.Contains(rec.Header().Get("Location"), "login.zcorky.com") {
		t.Fatal("authenticated request was redirected to the provider again")
	}
}

// TestBuild_OAuth2_Callback_ExchangeFailureRetryable verifies the flow state is not
// consumed before the token exchange: a reload of the same callback URL retries
// instead of permanently failing with "state mismatch".
func TestBuild_OAuth2_Callback_ExchangeFailureRetryable(t *testing.T) {
	fake := &oauth2FakeProviderTransport{tokenErr: fmt.Errorf("connection refused")}
	orig := http.DefaultTransport
	http.DefaultTransport = fake
	t.Cleanup(func() { http.DefaultTransport = orig })

	ins := newOAuth2TestCore(t)
	state, loginCookies := startOAuth2Login(t, ins)

	// First attempt: the provider token endpoint is unreachable -> 401, flow survives
	// (the browser keeps the cookie from the login redirect, nothing is consumed).
	rec := serveOAuth2Callback(ins, "/oauth2/callback", state, loginCookies)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when the exchange fails, got %d", rec.Code)
	}
	// Provider recovers; reloading the same callback URL must now complete the login
	// (if the failed attempt had consumed the state, this would be a stale-state
	// self-heal redirect instead of the original URL).
	fake.tokenErr = nil
	rec = serveOAuth2Callback(ins, "/oauth2/callback", state, loginCookies)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected the reloaded callback to succeed, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/protected?tab=1") {
		t.Fatalf("reloaded callback did not complete the login, redirected to %q", loc)
	}
}

// TestBuild_OAuth2_Callback_ProviderErrorJSON_NoPanic covers providers that answer
// /token with HTTP 200 and a JSON body carrying a non-zero `code` (go-zoox/oauth2
// dereferences a nil error there): the request must fail as 401, not panic into 500.
func TestBuild_OAuth2_Callback_ProviderErrorJSON_NoPanic(t *testing.T) {
	orig := http.DefaultTransport
	http.DefaultTransport = &oauth2FakeProviderTransport{
		tokenStatus: http.StatusOK,
		tokenBody:   `{"code":5003001,"message":"invalid grant"}`,
	}
	t.Cleanup(func() { http.DefaultTransport = orig })

	ins := newOAuth2TestCore(t)
	state, loginCookies := startOAuth2Login(t, ins)

	rec := serveOAuth2Callback(ins, "/oauth2/callback", state, loginCookies)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for a provider error payload, got %d", rec.Code)
	}
}

// TestBuild_OAuth2_CustomRedirectURLCallback_Success covers the exact reported
// scenario end to end: redirect_url points at a provider-specific callback path,
// the provider calls that path back, and the login completes (no /authorize loop).
func TestBuild_OAuth2_CustomRedirectURLCallback_Success(t *testing.T) {
	orig := http.DefaultTransport
	http.DefaultTransport = &oauth2FakeProviderTransport{}
	t.Cleanup(func() { http.DefaultTransport = orig })

	cfg := buildOAuth2Config("oauth2.example.com", "doreamon")
	cfg.SecretKey = "test-secret"
	cfg.Rules[0].Backend.Service.Auth.OAuth2.RedirectURL = "http://oauth2.example.com/login/doreamon/callback"

	c, err := New("test-version", cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ins := c.(*core)
	if err := ins.build(); err != nil {
		t.Fatalf("build: %v", err)
	}

	// 1. Protected page -> provider login URL carrying the custom redirect_uri.
	rec := httptest.NewRecorder()
	ins.app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://oauth2.example.com/protected?tab=1", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 to provider, got %d", rec.Code)
	}
	loginURL, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse provider URL: %v", err)
	}
	if got := loginURL.Query().Get("redirect_uri"); got != "http://oauth2.example.com/login/doreamon/callback" {
		t.Fatalf("expected the custom redirect_uri, got %q", got)
	}
	state := loginURL.Query().Get("state")
	cookies := oauth2LoginCookies(rec)
	if state == "" || len(cookies) == 0 {
		t.Fatal("expected state and login cookies from the redirect")
	}

	// 2. Provider calls the custom callback path -> login completes.
	rec = serveOAuth2Callback(ins, "/login/doreamon/callback", state, cookies)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected the custom callback to complete the login, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/protected?tab=1") {
		t.Fatalf("expected redirect back to the original URL, got %q", loc)
	}
	if strings.Contains(rec.Header().Get("Location"), "authorize") {
		t.Fatal("custom callback was treated as a protected page (login loop)")
	}
}
