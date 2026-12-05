package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxSubscriptionSize bounds a subscription download. The limit is enforced as
// "error when exceeded", not "truncate": a silently truncated YAML is either a
// parse error much later or, worse, a valid but half-applied rule set.
const maxSubscriptionSize = 32 << 20

// subscriptionClient is the HTTP client for subscription downloads.
//
// It deliberately ignores the environment proxy: the point of downloading a
// subscription is usually that the network needs the proxy this app has not
// started yet, and an environment proxy can also be attacker-controlled. TLS is
// verified normally (Go's default).
//
// Redirects are restricted: a subscription URL is user input, but the redirect
// target is remote input, and following an unlimited chain allows an https
// subscription to be downgraded to http, or to be bounced to a loopback or
// link-local address (SSRF against local services). Only http(s) and only public
// addresses are followed.
var subscriptionClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		Proxy:               nil,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("redirect to unsupported scheme %q", req.URL.Scheme)
		}
		// No https -> http downgrade.
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
			return errors.New("https subscription redirected to plain http")
		}
		if isPrivateHost(req.URL.Hostname()) {
			return fmt.Errorf("redirect to private address %q refused", req.URL.Hostname())
		}
		return nil
	},
}

// isPrivateHost reports loopback, link-local, private and unspecified addresses.
// The subscription itself may be on a private address (a self-hosted server), so
// this check is only applied to redirects.
func isPrivateHost(host string) bool {
	if host == "" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false // a hostname; resolution happens later and is not ours to block here
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// fetchSubscription downloads a subscription with the size and redirect rules
// above and returns the body.
func fetchSubscriptionWithHeader(ctx context.Context, rawURL, userAgent string) ([]byte, http.Header, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, nil, errors.New("config: subscription URL must be http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := subscriptionClient.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("config: download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("config: download: %s", resp.Status)
	}
	// Read one byte past the limit: reaching it means the body was larger, which
	// must be reported rather than silently truncated.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionSize+1))
	if err != nil {
		return nil, nil, fmt.Errorf("config: read subscription: %w", err)
	}
	if len(raw) > maxSubscriptionSize {
		return nil, nil, fmt.Errorf("config: subscription is larger than %d MB", maxSubscriptionSize>>20)
	}
	return raw, resp.Header, nil
}

// fetchSubscriptionWithInfo is fetchSubscription plus the subscription-userinfo
// header, which the profile list shows (traffic used and total).
func fetchSubscriptionWithInfo(ctx context.Context, rawURL, userAgent string) ([]byte, *Userinfo, error) {
	body, header, err := fetchSubscriptionWithHeader(ctx, rawURL, userAgent)
	if err != nil {
		return nil, nil, err
	}
	return body, parseUserinfo(header.Get("subscription-userinfo")), nil
}
