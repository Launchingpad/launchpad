package scm

import "testing"

func TestWebHostMatches(t *testing.T) {
	cases := []struct {
		name, base, url string
		want            bool
	}{
		// github.com
		{"github match", "https://github.com", "https://github.com/o/r/pull/1", true},
		{"github uppercase", "https://github.com", "https://GitHub.COM/o/r/pull/1", true},
		{"github base typed as api host", "https://api.github.com", "https://github.com/o/r/pull/1", true},
		{"github mismatch", "https://github.com", "https://evil.example/o/r/pull/1", false},
		{"github lookalike suffix", "https://github.com", "https://github.com.evil.example/o/r/pull/1", false},
		{"github lookalike prefix", "https://github.com", "https://evilgithub.com/o/r/pull/1", false},
		{"github subdomain", "https://github.com", "https://gist.github.com/o/r/pull/1", false},
		{"github userinfo", "https://github.com", "https://user@github.com/o/r/pull/1", false},
		{"github userinfo trick", "https://github.com", "https://github.com@evil.example/o/r/pull/1", false},
		{"github backslash trick", "https://github.com", `https://evil.example\@github.com/o/r/pull/1`, false},
		{"github port", "https://github.com", "https://github.com:8443/o/r/pull/1", false},
		{"github default port", "https://github.com", "https://github.com:443/o/r/pull/1", true},
		{"github trailing dot", "https://github.com", "https://github.com./o/r/pull/1", true},
		{"github idn", "https://github.com", "https://gıthub.com/o/r/pull/1", false},
		// Bitbucket Cloud
		{"bitbucket match", "https://bitbucket.org", "https://bitbucket.org/o/r/pull-requests/1", true},
		{"bitbucket api base", "https://api.bitbucket.org", "https://bitbucket.org/o/r/pull-requests/1", true},
		{"bitbucket uppercase", "https://bitbucket.org", "https://BitBucket.org/o/r/pull-requests/1", true},
		{"bitbucket mismatch", "https://bitbucket.org", "https://evil.example/o/r/pull-requests/1", false},
		{"bitbucket lookalike", "https://bitbucket.org", "https://bitbucket.org.evil.example/o/r/pull-requests/1", false},
		{"bitbucket userinfo", "https://bitbucket.org", "https://u:p@bitbucket.org/o/r/pull-requests/1", false},
		{"bitbucket port", "https://bitbucket.org", "https://bitbucket.org:7990/o/r/pull-requests/1", false},
		{"bitbucket idn", "https://bitbucket.org", "https://bıtbucket.org/o/r", false},
		// GitLab, self-hosted
		{"gitlab match", "https://gitlab.example.com", "https://gitlab.example.com/g/p/-/merge_requests/1", true},
		{"gitlab uppercase", "https://gitlab.example.com", "https://GitLab.Example.COM/g/p/-/merge_requests/1", true},
		{"gitlab mismatch", "https://gitlab.example.com", "https://evil.example/g/p/-/merge_requests/1", false},
		{"gitlab lookalike", "https://gitlab.example.com", "https://gitlab.example.com.evil.example/g/p/-/merge_requests/1", false},
		{"gitlab userinfo", "https://gitlab.example.com", "https://u@gitlab.example.com/g/p/-/merge_requests/1", false},
		{"gitlab path base", "https://example.com/gitlab", "https://example.com/gitlab/g/p/-/merge_requests/1", true},
		{"gitlab port match", "https://gitlab.example.com:8443", "https://gitlab.example.com:8443/g/p", true},
		{"gitlab port mismatch", "https://gitlab.example.com:8443", "https://gitlab.example.com:9443/g/p", false},
		{"gitlab port missing in url", "https://gitlab.example.com:8443", "https://gitlab.example.com/g/p", false},
		{"gitlab port added in url", "https://gitlab.example.com", "https://gitlab.example.com:8443/g/p", false},
		{"gitlab http proxy", "https://gitlab.example.com", "http://gitlab.example.com/g/p", true},
		{"gitlab idn base punycode", "https://xn--bcher-kva.example", "https://xn--bcher-kva.example/g/p", true},
		{"gitlab idn unicode url", "https://xn--bcher-kva.example", "https://bücher.example/g/p", false},
		{"gitlab idn lookalike", "https://gitlab.example.com", "https://gitlab.exаmple.com/g/p", false},
		// GitHub Enterprise
		{"ghe match", "https://ghe.example.com", "https://ghe.example.com/o/r/pull/1", true},
		{"ghe mismatch", "https://ghe.example.com", "https://github.com/o/r/pull/1", false},
		{"api host is not mapped for a self-hosted base", "https://ghe.example.com", "https://api.github.com/o/r", false},
		// bad input
		{"empty url", "https://github.com", "", false},
		{"relative url", "https://github.com", "/o/r/pull/1", false},
		{"javascript", "https://github.com", "javascript:alert(1)", false},
		{"ftp", "https://github.com", "ftp://github.com/o/r", false},
		{"empty base", "", "https://github.com/o/r", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WebHostMatches(tc.base, tc.url); got != tc.want {
				t.Fatalf("WebHostMatches(%q, %q) = %v, want %v", tc.base, tc.url, got, tc.want)
			}
		})
	}
}
