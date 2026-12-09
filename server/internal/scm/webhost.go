package scm

import (
	"net/url"
	"strings"
)

// WebHostMatches reports whether rawURL, a change request URL read from a
// webhook payload or a host API answer, points at the web host of the
// connection whose base URL is base (LAUN-243). The payload is host text: a
// maintainer who holds the webhook secret can write any URL into it, so the
// link is trusted only when its host is the connection's own.
//
// The rules, all fail-closed:
//   - the URL has an http or https scheme, a host, and no user info;
//   - host names compare ASCII case-insensitively, with one trailing dot
//     dropped (an internationalised name is compared as written: a Unicode
//     form never equals the punycode form, so it is refused, not guessed);
//   - the port counts, but the default port of the scheme equals no port;
//   - the scheme itself may differ (a proxy may show http for an https site);
//   - the API host of the two clouds maps to its web host (api.github.com to
//     github.com, api.bitbucket.org to bitbucket.org), so a base URL typed as
//     the API host still works.
func WebHostMatches(base, rawURL string) bool {
	b, ok := parseWebHost(base)
	if !ok {
		return false
	}
	u, ok := parseWebHost(rawURL)
	if !ok {
		return false
	}
	return mapAPIHost(b) == mapAPIHost(u)
}

// parseWebHost returns the normalised host[:port] of an http(s) URL with no
// user info.
func parseWebHost(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || strings.ContainsAny(host, " \\@") {
		return "", false
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		return host + ":" + port, true
	}
	return host, true
}

func mapAPIHost(h string) string {
	switch h {
	case "api.github.com":
		return "github.com"
	case "api.bitbucket.org":
		return "bitbucket.org"
	}
	return h
}
