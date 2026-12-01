package serverhttp

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	catalog "github.com/secureprospective/TheWarRoom/internal/commandcatalog"
)

// The 12-01 Lab soak found a change that worked left no log line, and 1,622 busy refusals said
// command="". A recorded change now logs one INFO line; a busy refusal names what the browser asked.
func TestServerLogNamesChangesAndBusyRefusals(t *testing.T) {
	var logs bytes.Buffer
	h := Hosted{ErrorLog: slog.New(slog.NewTextHandler(&logs, nil))}
	serve := func(mode string, status int, asked string) string {
		t.Helper()
		logs.Reset()
		handler := h.withErrorCodes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if mode != "" {
				raw := RawNativeRequest{Workflow: &catalog.RawWorkflow{Command: "draft.pause", Mode: mode}}
				recordNativeFailureMeta(r.Context(), raw, "native.lab")
				setFailureAccount(r.Context(), "acct-1")
			}
			w.WriteHeader(status)
		}))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, WorkflowPath, nil)
		if asked != "" {
			req.Header.Set(AskedCommandHeader, asked)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
		return logs.String()
	}

	line := serve("execute", http.StatusOK, "")
	for _, want := range []string{"level=INFO", `msg="change recorded"`, "command=draft.pause",
		"league=native.lab", "account=acct-1", "status=200"} {
		if !strings.Contains(line, want) {
			t.Fatalf("change line missing %q: %q", want, line)
		}
	}
	if got := serve("read", http.StatusOK, ""); got != "" {
		t.Fatalf("a read must not log: %q", got)
	}
	if got := serve("preview", http.StatusOK, ""); got != "" {
		t.Fatalf("a preview must not log: %q", got)
	}
	if got := serve("", http.StatusServiceUnavailable, "commish.jobs.read"); !strings.Contains(got, "asked=commish.jobs.read") {
		t.Fatalf("busy refusal must name the asked command: %q", got)
	}
	if got := serve("", http.StatusServiceUnavailable, "bad name!"); strings.Contains(got, "asked=") {
		t.Fatalf("an invalid asked header must not be logged: %q", got)
	}
}
