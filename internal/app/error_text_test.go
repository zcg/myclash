package app

import (
	"errors"
	"strings"
	"testing"
)

// The UI must not show raw Go errors or the full subscription URL (which carries
// a token): the log keeps those, the screen gets an explanation and a next step.
func TestErrorTextClassifies(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New(`config: download: Get "https://x/sub?token=SECRET": dial tcp 1.2.3.4:443: i/o timeout`), "超时"},
		{errors.New("config: download: 403 Forbidden"), "401/403"},
		{errors.New("script: main(config) returned a value that cannot be serialised"), "脚本"},
		{errors.New("core: start: listen tcp 127.0.0.1:7890: bind: Only one usage of each socket address"), "端口被占用"},
	}
	for _, c := range cases {
		got := errorText(c.err, 7890)
		if !strings.Contains(got, c.want) {
			t.Errorf("errorText(%v) = %q, want it to contain %q", c.err, got, c.want)
		}
		if strings.Contains(got, "token=SECRET") {
			t.Errorf("errorText leaked the subscription token: %q", got)
		}
	}
}
