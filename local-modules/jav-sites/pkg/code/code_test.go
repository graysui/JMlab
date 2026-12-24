package code

import "testing"

func TestExtractNormalizeAndEditions(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"abc-123-chinese-subtitle", "abc-123"},
		{"SSIS-999-uncensored-leak", "ssis-999"},
		{"fc2-ppv-4567890", "fc2-ppv-4567890"},
		{"jur-897", "jur-897"},
		{"no-code-here", ""},
	}
	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	ed := DetectEditions("ssis-123-uncensored-leak-chinese-subtitle", "")
	if !ed.ChineseSub || !ed.UncensoredLeak || ed.Uncensored {
		t.Fatalf("unexpected editions: %+v", ed)
	}
}
