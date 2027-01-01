package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type logsAPIResult struct {
	Lines  []string `json:"lines"`
	Count  int      `json:"count"`
	Offset int64    `json:"offset"`
}

// TestLogsAPI_BoundedTailOnLargeAccessLog is the regression test for the
// admin pages that used to read the whole multi-GB access.log into memory:
// /api/v1/logs (Logs page), /api/v1/logs/hosts and /api/v1/cache/overview
// (Cache page). They must return a bounded tail of a multi-MB log.
func TestLogsAPI_BoundedTailOnLargeAccessLog(t *testing.T) {
	cfg, dir := testAdminConfig(t)

	accessPath := filepath.Join(dir, "access.log")
	var b strings.Builder
	lastHost := ""
	for i := 0; b.Len() < 4<<20; i++ {
		lastHost = fmt.Sprintf("host-%04d.example.com", i%50)
		fmt.Fprintf(&b, "2026/02/21 12:59:02 198.51.100.22 %s -> httpbin.org:443 \"GET / HTTP/1.1\" 200 24ms cache_hit=0\n", lastHost)
	}
	if err := os.WriteFile(accessPath, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.AccessLogPath = accessPath
	cfg.ErrorLogPath = filepath.Join(dir, "error.log")

	ts, client := startTestAdminServer(t, cfg)
	loginAsAdmin(t, client, ts.URL)

	get := func(path string) (int, apiEnvelope) {
		t.Helper()
		resp, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		var env apiEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("decode %s: %v body=%s", path, err, raw)
		}
		return resp.StatusCode, env
	}

	status, env := get("/api/v1/logs?limit=200")
	if status != http.StatusOK || env.Code != 200 {
		t.Fatalf("logs status=%d env=%+v", status, env)
	}
	var logsRes logsAPIResult
	if err := json.Unmarshal(env.Result, &logsRes); err != nil {
		t.Fatal(err)
	}
	if logsRes.Count != 200 || len(logsRes.Lines) != 200 {
		t.Fatalf("count=%d len=%d, want 200 lines", logsRes.Count, len(logsRes.Lines))
	}
	if !strings.Contains(logsRes.Lines[len(logsRes.Lines)-1], lastHost) {
		t.Fatalf("last line = %q", logsRes.Lines[len(logsRes.Lines)-1])
	}
	fi, err := os.Stat(accessPath)
	if err != nil {
		t.Fatal(err)
	}
	if logsRes.Offset != fi.Size() {
		t.Fatalf("snapshot offset=%d, want file size %d", logsRes.Offset, fi.Size())
	}

	status, env = get("/api/v1/logs/hosts")
	if status != http.StatusOK || env.Code != 200 {
		t.Fatalf("logs/hosts status=%d env=%+v", status, env)
	}
	var hosts []string
	if err := json.Unmarshal(env.Result, &hosts); err != nil {
		t.Fatal(err)
	}
	if len(hosts) == 0 {
		t.Fatal("expected hosts from the tail of access.log")
	}

	status, env = get("/api/v1/cache/overview")
	if status != http.StatusOK || env.Code != 200 {
		t.Fatalf("cache/overview status=%d env=%+v", status, env)
	}
}
