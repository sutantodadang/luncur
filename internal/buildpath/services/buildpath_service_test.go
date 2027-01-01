package services

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    string
		wantErr string
	}{
		{"dashboard", "dashboard", ""},
		{"apps/backend", "apps/backend", ""},
		{"", "", ""},
		{"  dashboard  ", "dashboard", ""},
		{"dashboard/", "dashboard", ""},
		{"../x", "", "build path must not contain '..' segments"},
		{"/abs", "", "build path must be relative (no leading '/')"},
		{`a\b`, "", "build path must not contain backslashes"},
		{"a/../b", "", "build path must not contain '..' segments"},
		{"./dashboard", "", "build path must not start with './'"},
		{"C:\\foo", "", "build path must not be a windows-style absolute path"},
		{strings.Repeat("a", 201), "", "build path must be at most 200 characters, got 201"},
		{"a b", "", `build path contains invalid character ' '`},
	}
	for _, c := range cases {
		got, err := Validate(c.in)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("Validate(%q) error = %v, want %q", c.in, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("Validate(%q): unexpected error: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("Validate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
