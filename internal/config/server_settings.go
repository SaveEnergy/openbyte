package config

import (
	"errors"
	"math"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// ServerSettings is the explicit allowlist for the admin API. Keep listener,
// filesystem, proxy trust, credentials and diagnostics out of this type.
type ServerSettings struct {
	ServerName             string `json:"serverName"`
	PrivacyURL             string `json:"privacyUrl"`
	ImpressumURL           string `json:"impressumUrl"`
	MaxTestDurationSeconds int    `json:"maxTestDurationSeconds"`
	MaxConcurrentTransfers int    `json:"maxConcurrentTransfers"`
	MaxConcurrentPerIP     int    `json:"maxConcurrentPerIp"`
	RateLimitPerIP         int    `json:"rateLimitPerIp"`
	GlobalRateLimit        int    `json:"globalRateLimit"`
	MaxStoredResults       int    `json:"maxStoredResults"`
	ResultRetentionDays    int    `json:"resultRetentionDays"`
}

func (c *Config) ServerSettings() ServerSettings {
	name := strings.TrimSpace(c.ServerName)
	if name == "" {
		name = DefaultServerName
	}
	return ServerSettings{
		ServerName:             name,
		PrivacyURL:             c.PrivacyURL,
		ImpressumURL:           c.ImpressumURL,
		MaxTestDurationSeconds: max(1, int(c.MaxTestDuration/time.Second)),
		MaxConcurrentTransfers: c.MaxConcurrentTransfers,
		MaxConcurrentPerIP:     c.MaxConcurrentPerIP,
		RateLimitPerIP:         c.RateLimitPerIP,
		GlobalRateLimit:        c.GlobalRateLimit,
		MaxStoredResults:       c.MaxStoredResults,
		ResultRetentionDays:    c.ResultRetentionDays,
	}
}

func (s ServerSettings) Validate() error {
	// Keep browser integer inputs exact and prevent overflow in duration and
	// rate-limiter arithmetic, including on 32-bit hosts.
	if s.MaxTestDurationSeconds < 1 || s.MaxTestDurationSeconds > math.MaxInt32 ||
		s.MaxConcurrentTransfers > math.MaxInt32 || s.MaxConcurrentPerIP > math.MaxInt32 ||
		s.ResultRetentionDays < 1 || s.ResultRetentionDays > MaxResultRetentionDays ||
		s.MaxStoredResults < 1 || s.MaxStoredResults > math.MaxInt32 ||
		s.GlobalRateLimit > min(math.MaxInt32, math.MaxInt/20) {
		return errors.New("invalid server limit")
	}
	c := Config{
		ServerName:             s.ServerName,
		MaxTestDuration:        time.Duration(s.MaxTestDurationSeconds) * time.Second,
		RateLimitPerIP:         s.RateLimitPerIP,
		GlobalRateLimit:        s.GlobalRateLimit,
		MaxConcurrentTransfers: s.MaxConcurrentTransfers,
		MaxConcurrentPerIP:     s.MaxConcurrentPerIP,
	}
	if err := c.validateLimits(); err != nil {
		return err
	}
	if strings.IndexFunc(s.ServerName, unicode.IsControl) >= 0 {
		return errors.New("invalid server name")
	}
	for _, value := range []string{s.PrivacyURL, s.ImpressumURL} {
		if value == "" {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || !absoluteHTTPURL(u) || u.User != nil || len(value) > 2048 ||
			strings.IndexFunc(value, unicode.IsSpace) >= 0 || strings.Contains(value, `\`) {
			return errors.New("invalid legal URL")
		}
	}
	return nil
}
