package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
)

func TestServerStartOriginsAndNotice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		env        map[string]string
		origins    []string
		wantNotice bool
	}{
		{"socket only", nil, nil, nil, false},
		{"network without a token", []string{"--ws", "0.0.0.0:7502"}, nil, nil, true},
		{"network with a token", []string{"--ws", "0.0.0.0:7502"}, map[string]string{"WEFT_TOKEN": "t"}, nil, false},
		{"origin flags", []string{"--allow-origin", "https://a.example", "--allow-origin=http://localhost:8080"}, map[string]string{"WEFT_ALLOW_ORIGIN": "https://c.example"}, []string{"https://a.example", "http://localhost:8080"}, false},
		{"origins from the environment", nil, map[string]string{"WEFT_ALLOW_ORIGIN": "https://a.example, https://b.example"}, []string{"https://a.example", "https://b.example"}, false},
	} {
		var got ServerRunOptions
		var stderr bytes.Buffer
		app := &App{
			Stdout: &bytes.Buffer{},
			Stderr: &stderr,
			Env:    func(k string) string { return tc.env[k] },
			ServerHooks: ServerHooks{StartDaemon: func(_ context.Context, opts ServerRunOptions) (ServerStartInfo, error) {
				got = opts
				return ServerStartInfo{Started: true}, nil
			}},
		}
		if code := app.Run(context.Background(), append([]string{"--socket", "/tmp/none.sock", "server", "start"}, tc.args...)); code != ExitOK {
			t.Fatalf("%s: exit %d: %s", tc.name, code, stderr.String())
		}
		if !slices.Equal(got.AllowedOrigins, tc.origins) {
			t.Errorf("%s: origins %q, want %q", tc.name, got.AllowedOrigins, tc.origins)
		}
		if notice := strings.Contains(stderr.String(), "only paired devices"); notice != tc.wantNotice {
			t.Errorf("%s: stderr %q", tc.name, stderr.String())
		}
	}
}
