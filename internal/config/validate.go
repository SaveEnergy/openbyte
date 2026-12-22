package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func (c *Config) validatePorts() error {
	if c.Port == "" {
		return fmt.Errorf("port cannot be empty")
	}
	httpPort, err := strconv.Atoi(c.Port)
	if err != nil || httpPort < 1 || httpPort > 65535 {
		return fmt.Errorf("invalid port %q: must be 1-65535", c.Port)
	}
	return nil
}

func (c *Config) validateLimits() error {
	if strings.TrimSpace(c.ServerName) == "" {
		return fmt.Errorf("server name cannot be empty")
	}
	if len(c.ServerName) > 200 {
		return fmt.Errorf("server name must be <= 200 bytes")
	}
	if c.MaxTestDuration < time.Second || c.MaxTestDuration%time.Second != 0 {
		return fmt.Errorf("max test duration must be a whole number of seconds >= 1s")
	}
	if c.PprofEnabled && c.PprofAddress == "" {
		return fmt.Errorf("pprof address cannot be empty when enabled")
	}
	if c.RateLimitPerIP <= 0 {
		return fmt.Errorf("rate limit per IP must be > 0")
	}
	if c.GlobalRateLimit <= 0 {
		return fmt.Errorf("global rate limit must be > 0")
	}
	if c.GlobalRateLimit < c.RateLimitPerIP {
		return fmt.Errorf("global rate limit must be >= rate limit per IP")
	}
	if c.MaxConcurrentTransfers <= 0 {
		return fmt.Errorf("max concurrent transfers must be > 0")
	}
	if c.MaxConcurrentPerIP <= 0 {
		return fmt.Errorf("max concurrent per IP must be > 0")
	}
	return nil
}

func absoluteHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func validateLegalURL(name, value string) error {
	if value == "" {
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil || !absoluteHTTPURL(parsed) {
		return fmt.Errorf("invalid %s %q: must be an absolute http(s) URL", name, value)
	}
	return nil
}

func (c *Config) validateLegalURLs() error {
	if err := validateLegalURL("IMPRESSUM_URL", c.ImpressumURL); err != nil {
		return err
	}
	return validateLegalURL("PRIVACY_URL", c.PrivacyURL)
}

func (c *Config) validateProxyAndStorage() error {
	if c.DataDir == "" {
		return fmt.Errorf("data directory cannot be empty")
	}
	if c.MaxStoredResults <= 0 {
		return fmt.Errorf("max stored results must be > 0")
	}
	if c.ResultRetentionDays < 1 || c.ResultRetentionDays > MaxResultRetentionDays {
		return fmt.Errorf("result retention days must be between 1 and %d", MaxResultRetentionDays)
	}
	if len(c.TrustedProxyCIDRs) > 0 {
		for _, entry := range c.TrustedProxyCIDRs {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return fmt.Errorf("invalid trusted proxy CIDR: %s", entry)
			}
		}
	}
	if c.TrustProxyHeaders && len(c.TrustedProxyCIDRs) == 0 {
		return fmt.Errorf("trusted proxy CIDRs required when trust proxy headers is enabled")
	}
	return nil
}

func (c *Config) validateTLS() error {
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return fmt.Errorf("TLS_CERT_FILE and TLS_KEY_FILE must both be set or both be empty")
	}
	if c.TLSCertFile != "" {
		if _, err := os.Stat(c.TLSCertFile); err != nil {
			return fmt.Errorf("TLS cert file not accessible: %w", err)
		}
		if _, err := os.Stat(c.TLSKeyFile); err != nil {
			return fmt.Errorf("TLS key file not accessible: %w", err)
		}
	}
	return nil
}
