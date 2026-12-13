package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testConfig = `
app "home" {
  app_id           = 1
  private_key_file = "/k.pem"
}
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "lore.hcl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return p
}

func TestRun(t *testing.T) {
	good := writeConfig(t, testConfig)
	bad := writeConfig(t, `app "home" { app_id = 0 }`)
	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		wantStderr string
	}{
		{name: "no args prints the version", want: exitOK, wantStdout: "lore dev"},
		{name: "version", args: []string{"version"}, want: exitOK, wantStdout: "lore dev"},
		{name: "unknown command", args: []string{"frobnicate"}, want: exitUsage, wantStderr: "usage:"},
		{name: "validate ok", args: []string{"config", "validate", good}, want: exitOK, wantStdout: ": ok"},
		{
			name: "validate reports every problem", args: []string{"config", "validate", bad},
			want: exitInvalid, wantStderr: "private_key_file",
		},
		{
			name: "validate missing file", args: []string{"config", "validate", "/nonexistent.hcl"},
			want: exitInvalid, wantStderr: "Cannot read config file",
		},
		{name: "role with stray argument", args: []string{"api", "extra"}, want: exitUsage},
		{name: "admin with no verb", args: []string{"admin"}, want: exitUsage, wantStderr: "lore admin rebuild"},
		{name: "admin with an unknown verb", args: []string{"admin", "frobnicate"}, want: exitUsage, wantStderr: "usage:"},
		{name: "admin resync with no repository", args: []string{"admin", "resync"}, want: exitUsage, wantStderr: "usage:"},
		{name: "admin rebuild with a stray argument", args: []string{"admin", "rebuild", "now"}, want: exitUsage},
		{
			name: "admin with bad config", args: []string{"admin", "revoke", "--config", bad, "alice"},
			want: exitInvalid, wantStderr: "invalid config",
		},
		{
			name: "admin rebuild where the writer's DSN is not mounted", args: []string{"admin", "rebuild", "--config", good},
			want: exitInvalid, wantStderr: "run this in a worker pod",
		},
		{
			name: "admin revoke where the api DSN is not mounted", args: []string{"admin", "revoke", "--config", good, "alice"},
			want: exitInvalid, wantStderr: "run this in an api pod",
		},
		{
			name: "role with bad config", args: []string{"api", "--config", bad},
			want: exitInvalid, wantStderr: "invalid config",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, &stdout, &stderr); got != tt.want {
				t.Errorf("run(%v) = %d, want %d (stderr %q)", tt.args, got, tt.want, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("run(%v) stdout = %q, want it to contain %q", tt.args, stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("run(%v) stderr = %q, want it to contain %q", tt.args, stderr.String(), tt.wantStderr)
			}
		})
	}
}

// freeAddr returns a loopback address nothing is listening on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

func TestRoleServesHealthAndMetrics(t *testing.T) {
	listen, metrics := freeAddr(t), freeAddr(t)
	t.Setenv(envListenAddr, listen)
	t.Setenv(envMetricsAddr, metrics)
	path := writeConfig(t, testConfig)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var stdout, stderr bytes.Buffer
	go func() {
		done <- startRole(ctx, "api", path, &stdout, &stderr, func(context.Context, *role, *http.ServeMux) error {
			return nil
		})
	}()

	urls := []string{"http://" + listen + "/healthz", "http://" + listen + "/readyz", "http://" + metrics + "/metrics"}
	for _, url := range urls {
		if code := getEventually(t, url); code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", url, code)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("startRole() error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("startRole() did not return after cancel")
	}
}

// getEventually polls url until it answers, and returns the status code.
func getEventually(t *testing.T, url string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			if cerr := resp.Body.Close(); cerr != nil {
				t.Fatalf("close body: %v", cerr)
			}
			return resp.StatusCode
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: %v", url, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
