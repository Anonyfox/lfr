package web

import (
	"net"
	"net/http/httptest"
	"testing"
)

func TestForwardedClientIP(t *testing.T) {
	s := setup(t).srv
	const local = "127.0.0.1:1234"
	for _, tc := range []struct {
		name, peer string
		cf, xff    []string
		want       string
	}{
		{"no headers", local, nil, nil, "127.0.0.1"},
		{"CF first", local, []string{" ::ffff:192.0.2.1 "}, []string{"192.0.2.2"}, "192.0.2.1"},
		{"spoofed prefix", "[::1]:12", nil, []string{"bad, 192.0.2.9, 2001:db8::1, 127.0.0.2", "::1, 104.16.1.1"}, "2001:db8::1"},
		{"mapped", "[::ffff:127.0.0.1]:12", nil, []string{"::ffff:192.0.2.9, ::ffff:127.0.0.2"}, "192.0.2.9"},
		{"all trusted", local, nil, []string{"127.0.0.3, ::1"}, "127.0.0.3"},
		{"direct", "192.0.2.1:12", []string{"192.0.2.2"}, []string{"192.0.2.3"}, "192.0.2.1"},
		{"bad CF", local, []string{"bad"}, []string{"192.0.2.1"}, "127.0.0.1"},
		{"empty CF", local, []string{""}, []string{"192.0.2.1"}, "127.0.0.1"},
		{"duplicate CF", local, []string{"192.0.2.1", "192.0.2.2"}, nil, "127.0.0.1"},
		{"bad hop", local, nil, []string{"192.0.2.1, bad", "::1"}, "127.0.0.1"},
		{"empty hop", local, nil, []string{"192.0.2.1,"}, "127.0.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.peer
			for _, line := range tc.cf {
				r.Header.Add("CF-Connecting-IP", line)
			}
			for _, line := range tc.xff {
				r.Header.Add("X-Forwarded-For", line)
			}
			if got := s.clientIP(r); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrustedProxyChanges(t *testing.T) {
	s := setup(t).srv
	set := func(value string) {
		t.Helper()
		if err := s.Config.Set(t.Context(), "web.trusted_proxies", value); err != nil {
			t.Fatal(err)
		}
	}
	check := func(peer, want string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = net.JoinHostPort(peer, "443")
		r.Header.Set("X-Forwarded-For", "192.0.2.1, 2001:db8::1")
		if got := s.clientIP(r); got != want {
			t.Fatalf("peer %s: got %s, want %s", peer, got, want)
		}
	}
	set("10.0.0.0/8, 2001:db8::1")
	check("::ffff:10.1.2.3", "192.0.2.1")
	check("127.0.0.1", "127.0.0.1")
	check("104.16.1.1", "104.16.1.1")
	for _, bad := range []string{"10.0.0.1,", "bad", "::1,,127.0.0.1", "::1/129", "host:80"} {
		if err := s.Config.Set(t.Context(), "web.trusted_proxies", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	check("10.1.2.3", "192.0.2.1")
	set("127.0.0.0/8,::1")
	check("104.16.1.1", "104.16.1.1")
	set("")
	check("127.0.0.1", "127.0.0.1")
	check("104.16.1.1", "104.16.1.1")
	set("default")
	check("104.16.1.1", "2001:db8::1")
	check("127.0.0.1", "2001:db8::1")
}

func FuzzClientIP(f *testing.F) {
	f.Add(true, "192.0.2.1", "bad", "::1")
	f.Add(false, "", "bad, 2001:db8::1", "127.0.0.1")
	f.Fuzz(func(t *testing.T, hasCF bool, cf, first, last string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		if hasCF {
			r.Header.Set("CF-Connecting-IP", cf)
		}
		r.Header.Add("X-Forwarded-For", first)
		r.Header.Add("X-Forwarded-For", last)
		if got := clientIP(r, net.IP.IsLoopback); net.ParseIP(got) == nil {
			t.Fatalf("invalid client IP %q", got)
		}
		r.RemoteAddr = "192.0.2.1:1234"
		if got := clientIP(r, net.IP.IsLoopback); got != "192.0.2.1" {
			t.Fatalf("untrusted peer changed to %q", got)
		}
	})
}
