package fields

import "testing"

func TestNormalise(t *testing.T) {
	cases := []struct {
		key, in, want string
		ok            bool
	}{
		{"value", "1/2", "0.5", true},
		{"value", "½", "0.5", true},
		{"value", "2 1/2", "2.5", true},
		{"weight", "7,81", "7.81", true},
		{"mintage", "1,700,000", "1700000", true},
		{"weight", "1,700", "1700", true},
		{"value_f", "£12.5", "1250", true},
		{"value_f", "0.29", "29", true},
		{"year", "-44", "-44", true},
		{"year", "MDCLXXI", "", false},
		{"value", "1/0", "", false},
		{"value", "NaN", "", false},
		{"status", "owned", "owned", true},
		{"status", "lost", "", false},
		{"issue_date", "2024-02-30", "", false},
		{"country", "  England ", "England", true},
	}
	for _, c := range cases {
		f, _ := Get(c.key)
		got, err := f.Normalise(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%s %q: got %q, %v; want %q", c.key, c.in, got, err, c.want)
		}
	}
}
