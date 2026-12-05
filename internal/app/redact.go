package app

import "regexp"

// mihomo logs the URLs it fetches, and subscription/provider URLs often carry a
// token in the query string or a password in userinfo. The log file is the thing
// users paste into an issue, so the credentials must not be in it.

var (
	// token=..., secret=..., password=..., api-key=... in a URL or a log line.
	secretParam = regexp.MustCompile(`(?i)\b(token|secret|password|passwd|pwd|api[-_]?key|auth|access[-_]?key)=([^&\s"']+)`)
	// scheme://user:pass@host
	urlUserinfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/@\s"']+:[^/@\s"']+@`)
)

// redactLogin removes credentials from a log payload before it is written or
// shown. It is deliberately conservative: over-redacting a log line is cheap,
// leaking a subscription token into a public issue is not.
func redactLog(s string) string {
	s = secretParam.ReplaceAllString(s, "$1=***")
	s = urlUserinfo.ReplaceAllString(s, "$1***:***@")
	return s
}
