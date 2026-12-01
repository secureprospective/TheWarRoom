package serverhttp

import (
	"errors"
	"fmt"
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
