package playerid

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"99", "0099"},
		{"099", "0099"},
		{"0099", "0099"},
		{"0", "0000"},
		{"0000", "0000"},
		{"13593", "13593"},
		{" 42 ", "0042"},
	}
	for _, tc := range valid {
		got, err := New(tc.raw)
		if err != nil {
			t.Errorf("New(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("New(%q).String() = %q, want %q", tc.raw, got.String(), tc.want)
		}
		if got.IsZero() {
			t.Errorf("New(%q).IsZero() = true, want false", tc.raw)
		}
	}

	invalid := []string{
		"",
		"   ",
		"+99",
		"-1",
		"12a",
		"99999999999999999999999",
	}
	for _, raw := range invalid {
		if got, err := New(raw); err == nil {
			t.Errorf("New(%q) = %q, want error", raw, got.String())
		}
	}
}

func TestZeroValue(t *testing.T) {
	var zero PlayerID
	if !zero.IsZero() {
		t.Fatal("zero PlayerID.IsZero() = false, want true")
	}
	if zero.String() != "" {
		t.Fatalf("zero PlayerID.String() = %q, want empty", zero.String())
	}
}

func TestJSONRoundTripAndValidation(t *testing.T) {
	id, err := New("99")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(id)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `"0099"` {
		t.Fatalf("MarshalJSON = %s, want %q", data, "0099")
	}

	var decoded PlayerID
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("UnmarshalJSON(%s) unexpected error: %v", data, err)
	}
	if decoded != id {
		t.Fatalf("round-trip got %q, want %q", decoded, id)
	}

	var normalized PlayerID
	if err := json.Unmarshal([]byte(`"99"`), &normalized); err != nil {
		t.Fatalf("UnmarshalJSON(\"99\") unexpected error: %v", err)
	}
	if normalized.String() != "0099" {
		t.Fatalf("UnmarshalJSON(\"99\") = %q, want \"0099\"", normalized.String())
	}

	bad := []string{`99`, `null`, `{}`, `"abc"`, `"+1"`}
	for _, raw := range bad {
		var p PlayerID
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Errorf("UnmarshalJSON(%s) = %q, want error", raw, p.String())
		}
	}
}

func TestRawIdentityValidate(t *testing.T) {
	validCanonical := "player." + strings.Repeat("a1", 16)
	validCases := []struct {
		name string
		raw  RawIdentity
	}{
		{
			name: "mfl and non-mfl links",
			raw: RawIdentity{
				Canonical: validCanonical,
				Links: []RawOutsideID{
					{Provider: "mfl", Value: "0099"},
					{Provider: "nfl", Value: "00-0012345"},
				},
			},
		},
		{
			name: "five digit mfl link",
			raw: RawIdentity{
				Canonical: "player." + strings.Repeat("0f", 16),
				Links:     []RawOutsideID{{Provider: "mfl", Value: "13593"}},
			},
		},
	}
	for _, tc := range validCases {
		if err := tc.raw.Validate(); err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
		}
	}

	invalidCases := []struct {
		name string
		raw  RawIdentity
	}{
		{
			name: "bad prefix",
			raw:  RawIdentity{Canonical: "plyr." + strings.Repeat("a1", 16), Links: []RawOutsideID{{Provider: "mfl", Value: "0099"}}},
		},
		{
			name: "wrong hex length",
			raw:  RawIdentity{Canonical: "player." + strings.Repeat("a1", 15), Links: []RawOutsideID{{Provider: "mfl", Value: "0099"}}},
		},
		{
			name: "non-hex",
			raw:  RawIdentity{Canonical: "player." + strings.Repeat("zz", 16), Links: []RawOutsideID{{Provider: "mfl", Value: "0099"}}},
		},
		{
			name: "uppercase hex",
			raw:  RawIdentity{Canonical: "player." + strings.Repeat("A1", 16), Links: []RawOutsideID{{Provider: "mfl", Value: "0099"}}},
		},
		{
			name: "empty links",
			raw:  RawIdentity{Canonical: validCanonical},
		},
		{
			name: "blank provider",
			raw:  RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{{Provider: "  ", Value: "123"}}},
		},
		{
			name: "empty value",
			raw:  RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{{Provider: "nfl", Value: ""}}},
		},
		{
			name: "duplicate link",
			raw: RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{
				{Provider: "nfl", Value: "123"},
				{Provider: "nfl", Value: "123"},
			}},
		},
		{
			name: "unnormalized mfl link",
			raw:  RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{{Provider: "mfl", Value: "99"}}},
		},
		{
			name: "non-numeric mfl link",
			raw:  RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{{Provider: "mfl", Value: "abc"}}},
		},
		{
			name: "two mfl links",
			raw: RawIdentity{Canonical: validCanonical, Links: []RawOutsideID{
				{Provider: "mfl", Value: "0099"},
				{Provider: "mfl", Value: "0100"},
			}},
		},
	}
	for _, tc := range invalidCases {
		if err := tc.raw.Validate(); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}
