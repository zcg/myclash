//go:build windows

package platform

import (
	"errors"
	"testing"
)

// splitCommandLine reimplements the documented CommandLineToArgvW splitting
// rules closely enough for round-trip testing: backslashes are literal unless
// they precede a quote, and 2n backslashes plus a quote produce n backslashes
// and a quote toggle.
func splitCommandLine(s string) ([]string, error) {
	var args []string
	var cur []rune
	haveArg := false
	inQuotes := false
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '\\':
			n := 0
			for i < len(r) && r[i] == '\\' {
				n++
				i++
			}
			if i < len(r) && r[i] == '"' {
				for j := 0; j < n/2; j++ {
					cur = append(cur, '\\')
				}
				haveArg = true
				if n%2 == 0 {
					inQuotes = !inQuotes
				} else {
					cur = append(cur, '"')
				}
				continue
			}
			for j := 0; j < n; j++ {
				cur = append(cur, '\\')
			}
			haveArg = true
			i--
		case '"':
			inQuotes = !inQuotes
			haveArg = true
		case ' ', '\t':
			if inQuotes {
				cur = append(cur, r[i])
				continue
			}
			if haveArg {
				args = append(args, string(cur))
				cur = nil
				haveArg = false
			}
		default:
			cur = append(cur, r[i])
			haveArg = true
		}
	}
	if inQuotes {
		return nil, errUnbalancedQuote
	}
	if haveArg {
		args = append(args, string(cur))
	}
	return args, nil
}

var errUnbalancedQuote = errors.New("unbalanced quote")

func TestQuoteParamsRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"plain", []string{"--a", "b"}, []string{"--a", "b"}},
		{"empty", []string{""}, []string{""}},
		{"space", []string{"a b"}, []string{"a b"}},
		{"quote inside", []string{`a"b`}, []string{`a"b`}},
		{"trailing backslash", []string{`C:\dir\`}, []string{`C:\dir\`}},
		{"trailing backslash with space", []string{`C:\my dir\`}, []string{`C:\my dir\`}},
		{"backslash before quote", []string{`a\"b`}, []string{`a\"b`}},
		{"multiple", []string{"x", "a b", `"q"`}, []string{"x", "a b", `"q"`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := quoteParams(tc.args)
			got, err := splitCommandLine(line)
			if err != nil {
				t.Fatalf("split %q: %v", line, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("quoteParams(%q) = %q, split into %d args %q, want %d args %q",
					tc.args, line, len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("arg %d = %q, want %q (line %q)", i, got[i], tc.want[i], line)
				}
			}
		})
	}
}
