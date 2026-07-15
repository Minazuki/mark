package parser

import "testing"

func TestCloseTagRegexp(t *testing.T) {
	tests := []struct {
		name  string
		input string
		match bool
	}{
		{name: "ac tag", input: "</ac:parameter>", match: true},
		{name: "ri tag", input: "</ri:attachment>", match: true},
		{name: "ri tag with whitespace", input: "</ri:attachment >", match: true},
		{name: "unqualified tag", input: "</attachment>", match: false},
		{name: "other namespace", input: "</x:attachment>", match: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := closeTagRegexp.MatchString(test.input); got != test.match {
				t.Fatalf("closeTagRegexp.MatchString(%q) = %v, want %v", test.input, got, test.match)
			}
		})
	}
}
