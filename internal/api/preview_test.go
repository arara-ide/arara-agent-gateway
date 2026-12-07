package api_test

import (
	"archive/tar"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/arara-ide/arara-agent-gateway/internal/docker/fakedocker"
)

func TestPreviewRoutes(t *testing.T) {
	h := newHarness(t)
	h.env.Engine.SetHandler(func(e *fakedocker.Exec) int {
		if e.Spec.Stdin {
			tarfile := tar.NewReader(e.Stdin)
			header, err := tarfile.Next()
			if err != nil || header.Name != "index.html" {
				t.Errorf("invalid snapshot: %v %v", header, err)
				return 1
			}
			body, err := io.ReadAll(tarfile)
			if err != nil || string(body) != "preview" {
				t.Errorf("invalid snapshot bytes: %q %v", body, err)
				return 1
			}
			_, _ = io.Copy(io.Discard, e.Stdin)
			return 0
		}
		fmt.Fprint(e.Stdout, `{"status":200,"contentType":"text/html","contentBase64":"cHJldmlldw=="}`)
		return 0
	})
	endpoint := "/api/previews/owner/site"
	payload := map[string]any{"files": []map[string]string{{"path": "index.html", "contentBase64": "cHJldmlldw=="}}}
	for _, tc := range []struct {
		method, path, key string
		body              any
		status            int
	}{
		{http.MethodPost, endpoint, "", payload, 401},
		{http.MethodPost, endpoint, adminKey, payload, 202},
		{http.MethodPost, "/api/previews/owner/different", adminKey, payload, 429},
		{http.MethodGet, endpoint + "/content", "", nil, 401},
		{http.MethodGet, endpoint + "/content?path=%2F%2Finternal", adminKey, nil, 400},
		{http.MethodGet, "/api/previews/other/site/content", adminKey, nil, 404},
		{http.MethodDelete, "/api/previews/owner/different", adminKey, nil, 204},
		{http.MethodGet, endpoint + "/content", adminKey, nil, 200},
		{http.MethodDelete, endpoint, adminKey, nil, 204},
		{http.MethodGet, endpoint + "/content", adminKey, nil, 404},
	} {
		got := h.do(t, tc.method, tc.path, tc.key, tc.body)
		if got.status != tc.status {
			t.Fatalf("%s %s: expected %d, got %d %s", tc.method, tc.path, tc.status, got.status, got.raw)
		}
		if tc.status == 200 && (got.body["contentBase64"] != "cHJldmlldw==" || got.header.Get("Cache-Control") != "no-store") {
			t.Fatalf("unexpected preview: %s", got.raw)
		}
	}
	log := h.env.Engine.ExecLog()
	if len(log) != 2 || log[0].Container != log[1].Container {
		t.Fatalf("unexpected execs: %d", len(log))
	}
	if _, exists := h.env.Engine.Container(log[0].Container); exists {
		t.Fatal("preview container survived stop")
	}
}
