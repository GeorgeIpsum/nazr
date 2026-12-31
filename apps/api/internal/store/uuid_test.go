package store

import "testing"

func TestValidUUID(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"11111111-1111-4111-8111-111111111111", true},
		{"abcdef01-2345-6789-abcd-ef0123456789", true},
		{"ABCDEF01-2345-6789-ABCD-EF0123456789", true},
		{"", false},
		{"11111111-1111-4111-8111-11111111111", false},   // 35
		{"11111111-1111-4111-8111-1111111111111", false}, // 37
		{"11111111111141118111111111111111", false},      // no dashes
		{"11111111-1111-4111-8111_111111111111", false},
		{"1111111-11111-4111-8111-111111111111", false}, // dash misplaced
		{"g1111111-1111-4111-8111-111111111111", false},
		{"{1111111-1111-4111-8111-11111111111}", false},
		{"11111111-1111-4111-8111-11111111111é", false}, // 36 runes, 37 bytes
	} {
		if got := ValidUUID(tc.in); got != tc.want {
			t.Errorf("ValidUUID(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
