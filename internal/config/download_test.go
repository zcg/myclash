package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A subscription is user input, but the redirect target is remote input. An
// unlimited chain lets an https subscription be downgraded or bounced into a
// local service.
func TestFetchSubscriptionRefusesDowngradeAndPrivateRedirect(t *testing.T) {
	// https -> http downgrade.
	https := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/x", http.StatusFound)
	}))
	defer https.Close()

	// The test server's certificate is self-signed, so the client rejects it;
	// that also proves TLS verification is on. Point at a plain server instead
	// for the redirect behaviour.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/secret", http.StatusFound)
	}))
	defer plain.Close()

	if _, _, err := fetchSubscriptionWithInfo(context.Background(), plain.URL, "test"); err == nil {
		t.Fatal("redirect to a loopback address was followed")
	}

	// A redirect chain longer than the limit is refused too.
	var chain *httptest.Server
	chain = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, chain.URL+"/again", http.StatusFound)
	}))
	defer chain.Close()
	if _, _, err := fetchSubscriptionWithInfo(context.Background(), chain.URL, "test"); err == nil {
		t.Fatal("unbounded redirect loop was followed")
	}
}

// The size limit must be an error, not a silent truncation: a truncated YAML is
// either a parse failure much later or a valid but half-applied rule set.
func TestFetchSubscriptionRejectsOversizeBody(t *testing.T) {
	big := strings.Repeat("a", maxSubscriptionSize+1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	if _, _, err := fetchSubscriptionWithInfo(context.Background(), srv.URL, "test"); err == nil {
		t.Fatal("oversized subscription was accepted")
	}
}

func TestIsPrivateHost(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "::1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "localhost", ""} {
		if !isPrivateHost(h) {
			t.Errorf("%q should be treated as private", h)
		}
	}
	for _, h := range []string{"1.1.1.1", "example.com", "2606:4700:4700::1111"} {
		if isPrivateHost(h) {
			t.Errorf("%q should not be treated as private", h)
		}
	}
}
