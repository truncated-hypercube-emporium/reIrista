// Package config reads Reirista's settings from the environment (see deploy/.env.example).
package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	BaseURL      string // public URL, used for share links and Open Graph tags
	Bind         string // address to listen on; empty = every interface
	Port         int
	DataDir      string
	AdminUser    string
	AdminPass    string
	MaxUploadMB  int
	SourceURL    string // AGPL §13: where visitors can get the source; empty = bundled license page
	SecureCookie bool   // set when BaseURL is https
	// TrustedProxies are the reverse proxies (e.g. Caddy) whose X-Forwarded-For header
	// is believed. Requests from anywhere else are identified by their own address.
	TrustedProxies []netip.Prefix
}

// Trusted reports whether addr is one of the configured reverse proxies.
func (c *Config) Trusted(addr netip.Addr) bool {
	for _, p := range c.TrustedProxies {
		if p.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

func parsePrefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !strings.Contains(f, "/") {
			ip := net.ParseIP(f)
			if ip == nil {
				return nil, fmt.Errorf("REIRISTA_TRUSTED_PROXIES: %q is not an IP address or CIDR range", f)
			}
			a, _ := netip.AddrFromSlice(ip)
			out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return nil, fmt.Errorf("REIRISTA_TRUSTED_PROXIES: %q is not an IP address or CIDR range", f)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// LoadEnvFile sets variables from a KEY=VALUE file without overriding the real environment.
func LoadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
	return sc.Err()
}

func env(k, def string) string {
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func Load() (*Config, error) {
	c := &Config{
		BaseURL:   strings.TrimRight(env("REIRISTA_BASE_URL", "http://localhost:8080"), "/"),
		DataDir:   env("REIRISTA_DATA_DIR", "./data"),
		AdminUser: env("REIRISTA_ADMIN_USER", "admin"),
		AdminPass: env("REIRISTA_ADMIN_PASSWORD", ""),
		SourceURL: env("REIRISTA_SOURCE_URL", ""),
	}
	var err error
	if c.Port, err = strconv.Atoi(env("REIRISTA_PORT", "8080")); err != nil || c.Port < 1 || c.Port > 65535 {
		return nil, fmt.Errorf("REIRISTA_PORT must be a port number")
	}
	if c.MaxUploadMB, err = strconv.Atoi(env("REIRISTA_MAX_UPLOAD_MB", "100")); err != nil || c.MaxUploadMB < 1 {
		return nil, fmt.Errorf("REIRISTA_MAX_UPLOAD_MB must be a positive number")
	}
	if c.Bind = env("REIRISTA_BIND", ""); c.Bind != "" && net.ParseIP(c.Bind) == nil {
		return nil, fmt.Errorf("REIRISTA_BIND must be an IP address (or empty for every interface), got %q", c.Bind)
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("REIRISTA_BASE_URL must be an http(s) URL, got %q", c.BaseURL)
	}
	c.SecureCookie = u.Scheme == "https"
	if c.TrustedProxies, err = parsePrefixes(env("REIRISTA_TRUSTED_PROXIES", "")); err != nil {
		return nil, err
	}
	if c.AdminPass == "" || c.AdminPass == "change-me" {
		return nil, errors.New("set REIRISTA_ADMIN_PASSWORD to a real password (it is empty or still the example value)")
	}
	if len(c.AdminPass) < 10 {
		return nil, errors.New("REIRISTA_ADMIN_PASSWORD must be at least 10 characters")
	}
	if c.DataDir, err = filepath.Abs(c.DataDir); err != nil {
		return nil, err
	}
	return c, nil
}
