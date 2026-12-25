package serverhttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/secureprospective/TheWarRoom/internal/accounts"
	"github.com/secureprospective/TheWarRoom/internal/commissioner"
)

// A commissioner whose authenticator proof ran out is told to sign in again with a fresh code; every other
// refused reading keeps the general wording (v130 click-through: the old text named no cause).
func TestLocationRefusalNamesALapsedAuthenticator(t *testing.T) {
	lapsed := fmt.Errorf("admit league reading: %w", fmt.Errorf("credential admission: %w",
		commissioner.Denied(fmt.Errorf("privileged authentication: %w",
			fmt.Errorf("recent authentication: %w", accounts.ErrTOTPRequired)))))
	if got := locationRefusal(lapsed); got != lapsedAuthenticator {
		t.Fatalf("lapsed proof: %q", got)
	}
	if got := locationRefusal(commissioner.Denied(errors.New("no seat"))); got == lapsedAuthenticator {
		t.Fatal("a seat refusal was worded as a lapsed authenticator")
	}
}

func TestWorkflowActionRefusalSurfacesAuditedNonPermissionReasons(t *testing.T) {
	const generic = "The league could not accept this action. Refresh before retrying; check your seat, league rules and authenticator.\n"
	raw := RawWorkflow{Command: commissioner.RosterReserve, Mode: "execute"}
	for _, tc := range []struct {
		name         string
		err          error
		wantCode     int
		wantBody     string
		forbidSubstr string
	}{
		{
			name:     "non-permission refusal surfaces reason",
			err:      fmt.Errorf("check waiver action: %w", commissioner.Refused(errors.New("specific rule reason"))),
			wantCode: http.StatusConflict,
			wantBody: "Specific rule reason\n",
		},
		{
			name:         "permission denial stays generic",
			err:          fmt.Errorf("authorize league change: %w", commissioner.Denied(errors.New("secret role info"))),
			wantCode:     http.StatusConflict,
			wantBody:     generic,
			forbidSubstr: "secret role info",
		},
		{
			name:         "unexpected non-refusal error stays generic",
			err:          errors.New("sqlite internal detail"),
			wantCode:     http.StatusConflict,
			wantBody:     generic,
			forbidSubstr: "sqlite internal detail",
		},
		{
			name:     "lapsed totp keeps 403",
			err:      fmt.Errorf("admit league change: %w", commissioner.Refused(accounts.ErrTOTPRequired)),
			wantCode: http.StatusForbidden,
			wantBody: lapsedAuthenticator + "\n",
		},
		{
			name:     "deadline exceeded keeps 503",
			err:      fmt.Errorf("admit league change: %w", commissioner.Refused(context.DeadlineExceeded)),
			wantCode: http.StatusServiceUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			workflowActionRefusal(w, httptest.NewRequest(http.MethodPost, WorkflowPath, nil), raw, tc.err)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%q)", w.Code, tc.wantCode, w.Body.String())
			}
			body := w.Body.String()
			if tc.wantBody != "" && body != tc.wantBody {
				t.Fatalf("body = %q, want %q", body, tc.wantBody)
			}
			if tc.forbidSubstr != "" && strings.Contains(body, tc.forbidSubstr) {
				t.Fatalf("body leaked %q: %q", tc.forbidSubstr, body)
			}
		})
	}
}
