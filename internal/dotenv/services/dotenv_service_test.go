package services

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      string
		want    map[string]string
		wantErr string
	}{
		{
			name: "simple pair",
			in:   "KEY=value",
			want: map[string]string{"KEY": "value"},
		},
		{
			name: "value containing equals splits on first only",
			in:   "URL=postgres://x?a=1",
			want: map[string]string{"URL": "postgres://x?a=1"},
		},
		{
			name: "blank lines and comments skipped",
			in:   "A=1\n\n# a comment\nB=2",
			want: map[string]string{"A": "1", "B": "2"},
		},
		{
			name: "export prefix stripped",
			in:   "export KEY=value",
			want: map[string]string{"KEY": "value"},
		},
		{
			name: "double quoted value unwrapped",
			in:   `KEY="value"`,
			want: map[string]string{"KEY": "value"},
		},
		{
			name: "single quoted value unwrapped",
			in:   `KEY='value'`,
			want: map[string]string{"KEY": "value"},
		},
		{
			name: "quoted value keeps inner spaces",
			in:   `KEY="two words"`,
			want: map[string]string{"KEY": "two words"},
		},
		{
			name: "unmatched quote left as-is",
			in:   `KEY="oops`,
			want: map[string]string{"KEY": `"oops`},
		},
		{
			name: "crlf line endings",
			in:   "A=1\r\nB=2\r\n",
			want: map[string]string{"A": "1", "B": "2"},
		},
		{
			name: "empty input yields empty map",
			in:   "",
			want: map[string]string{},
		},
		{
			name:    "malformed line missing equals",
			in:      "NOVALUE",
			wantErr: `line 1: expected KEY=VALUE, got "NOVALUE"`,
		},
		{
			name:    "empty key",
			in:      "=x",
			wantErr: `line 1: expected KEY=VALUE, got "=x"`,
		},
		{
			name: "later duplicate key wins",
			in:   "A=1\nA=2",
			want: map[string]string{"A": "2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.in)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("Parse(%q) error = %v, want %q", tc.in, err, tc.wantErr)
				}
				if got != nil {
					t.Fatalf("Parse(%q) returned %v alongside error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): unexpected error: %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Parse(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseMalformedLineNumber(t *testing.T) {
	t.Parallel()
	_, err := Parse("A=1\nNOVALUE\nB=2")
	if err == nil {
		t.Fatal("want error, got none")
	}
	const want = `line 2: expected KEY=VALUE, got "NOVALUE"`
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}
