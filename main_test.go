package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPipeline(t *testing.T) {
	const input = "我们用 OpenRouter API 开发软件。"
	const local = "我們用 OpenRouter API 開發軟體。"
	const success = `{"choices":[{"finish_reason":"stop","message":{"content":"用 OpenRouter API 开发。"}}]}`
	for _, tc := range []struct {
		name, body string
		status     int
		want       string
	}{
		{"success", success, 200, "用 OpenRouter API 開發。"},
		{"offline", success, 200, local},
		{"missing-key", success, 200, local},
		{"rate-limit", "", 429, local},
		{"timeout", success, 200, local},
		{"invalid", "not json", 200, local},
		{"truncated", `{"choices":[{"finish_reason":"length","message":{"content":"bad"}}]}`, 200, local},
		{"empty", `{"choices":[{"finish_reason":"stop","message":{"content":" "}}]}`, 200, local},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("OPENROUTER_API_KEY", "")
			write := func(name, s string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name != "missing-key" {
				write("api-key", "test-token\n")
			}
			write("prompt.md", "Edit only")
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				var payload struct {
					Messages []struct{ Role, Content string }
					Model    string
				}
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-token" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Model != "test-model" || len(payload.Messages) != 2 || payload.Messages[0].Content != "Edit only" || payload.Messages[1].Content != local {
					t.Error("unexpected request")
				}
				if tc.name == "timeout" {
					time.Sleep(150 * time.Millisecond)
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			timeout := 1000
			if tc.name == "timeout" {
				timeout = 50
			}
			write("config.json", fmt.Sprintf(`{"endpoint":%q,"model":"test-model","timeout_ms":%d}`, server.URL, timeout))
			offline := tc.name == "offline"
			got, err := run(input, filepath.Join(dir, "config.json"), true, offline)
			if got != tc.want || (err == nil) != (offline || tc.name == "success") {
				t.Fatalf("output %q, error %v", got, err)
			}
			if (offline || tc.name == "missing-key") && hits.Load() != 0 {
				t.Error("unexpected network access")
			}
		})
	}
}

func TestFailClosed(t *testing.T) {
	if endpointOK("http://example.com") || endpointOK("https://token@example.com") {
		t.Fatal("accepted unsafe URL")
	}
	dir := t.TempDir()
	t.Setenv("OPENROUTER_API_KEY", "")
	path := filepath.Join(dir, "api-key")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := credential(dir); err == nil {
		t.Error("accepted readable key file")
	}
	if got, err := run("Hello", filepath.Join(dir, "missing.json"), true, false); got != "Hello" || err == nil {
		t.Error("missing config must preserve input")
	}
	if got, err := run(" \n", "", false, false); got != " \n" || err != nil {
		t.Error("blank input was modified")
	}
}
