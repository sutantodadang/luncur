package cronspec

import (
	"strings"
	"testing"
)

func TestValidSpec(t *testing.T) {
	valid := []string{
		"* * * * *",
		"*/5 0-8 1,15 * 1-5",
		"0 3 * * *",
		"10-30/5 * * * *",
		"0 0 * * 7",
	}
	for _, s := range valid {
		if err := ValidSpec(s); err != nil {
			t.Errorf("ValidSpec(%q) = %v, want nil", s, err)
		}
	}
}

func TestValidSpecInvalid(t *testing.T) {
	cases := []struct {
		spec string
		want string
	}{
		{"* * * *", "cron schedule must have exactly 5 fields, got 4"},
		{"", "cron schedule must have exactly 5 fields, got 0"},
		{"60 * * * *", `field 1 ("60"): value 60 out of range 0-59`},
		{"* * * * 8", `field 5 ("8"): value 8 out of range 0-7`},
		{"a * * * *", `field 1 ("a"): invalid token "a"`},
		{"*/0 * * * *", `field 1 ("*/0"): step "*/0" must be positive`},
		{"5-1 * * * *", `field 1 ("5-1"): range "5-1" is backwards`},
		{"*-5 * * * *", `field 1 ("*-5"): invalid token "*-5": * cannot have a range`},
		{"1-70 * * * *", `field 1 ("1-70"): value 70 out of range 0-59`},
	}
	for _, c := range cases {
		err := ValidSpec(c.spec)
		if err == nil || err.Error() != c.want {
			t.Errorf("ValidSpec(%q) = %v, want %q", c.spec, err, c.want)
		}
	}
}

func TestValidSpecFieldErrorsNameField(t *testing.T) {
	err := ValidSpec("0 24 * * *")
	if err == nil || !strings.HasPrefix(err.Error(), `field 2 ("24"): `) {
		t.Fatalf("err = %v, want field 2 prefix", err)
	}
}
