package web

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"reirista/internal/config"
)

func TestClientIPBehindProxy(t *testing.T) {
	s := &Server{cfg: &config.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}}}
	cases := []struct {
		name, remote, xff, want string
	}{
		{"direct client", "203.0.113.9:5000", "", "203.0.113.9"},
		{"direct client spoofing XFF is ignored", "203.0.113.9:5000", "1.2.3.4", "203.0.113.9"},
		{"via trusted proxy", "172.18.0.5:4000", "198.51.100.7", "198.51.100.7"},
		{"client-supplied XFF before the real one is ignored", "172.18.0.5:4000", "1.2.3.4, 198.51.100.7", "198.51.100.7"},
		{"chained trusted proxies are skipped", "172.18.0.5:4000", "198.51.100.7, 172.18.0.9", "198.51.100.7"},
		{"IPv6 client", "172.18.0.5:4000", "2001:db8::1", "2001:db8::1"},
		{"garbage XFF falls back to the proxy", "172.18.0.5:4000", "not-an-ip", "172.18.0.5"},
		{"IPv4-mapped proxy address is trusted", "[::ffff:172.18.0.5]:4000", "198.51.100.7", "198.51.100.7"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := s.clientIP(r); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

func TestAdminNeedsHTTPS(t *testing.T) {
	e := newEnv(t)
	srv := e.ts.Config.Handler.(*Server)
	srv.cfg.BaseURL, srv.cfg.SecureCookie = "https://photos.example", true
	srv.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	get := func(path, proto string) *http.Response {
		req, _ := http.NewRequest("GET", e.ts.URL+path, nil)
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		res, err := e.pub.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res := get("/admin/login", "http"); res.StatusCode != 301 || res.Header.Get("Location") != "https://photos.example/admin/login" {
		t.Fatalf("admin over http should redirect to https, got %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := get("/admin/login", "https"); res.StatusCode != 200 {
		t.Fatalf("admin over https: %d", res.StatusCode)
	}
	if res := get("/", "http"); res.StatusCode != 200 {
		t.Fatalf("public pages may be served over http: %d", res.StatusCode)
	}
	// An untrusted client claiming https is not believed.
	srv.cfg.TrustedProxies = nil
	if res := get("/admin/login", "https"); res.StatusCode != 301 {
		t.Fatalf("spoofed X-Forwarded-Proto should not count: %d", res.StatusCode)
	}
}
