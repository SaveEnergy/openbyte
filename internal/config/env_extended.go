package config

import "os"

func (c *Config) loadLimitsAndNetworkEnv() error {
	if err := setPositiveIntEnv("RATE_LIMIT_PER_IP", &c.RateLimitPerIP); err != nil {
		return err
	}
	if err := setPositiveIntEnv("GLOBAL_RATE_LIMIT", &c.GlobalRateLimit); err != nil {
		return err
	}
	if err := setPositiveIntEnv("MAX_CONCURRENT_TRANSFERS", &c.MaxConcurrentTransfers); err != nil {
		return err
	}
	if err := setPositiveIntEnv("MAX_CONCURRENT_PER_IP", &c.MaxConcurrentPerIP); err != nil {
		return err
	}
	c.TrustProxyHeaders = c.TrustProxyHeaders || envBool("TRUST_PROXY_HEADERS")
	if cidrs := envCSV("TRUSTED_PROXY_CIDRS"); cidrs != nil {
		c.TrustedProxyCIDRs = cidrs
	}
	setStringEnv("WEB_ROOT", &c.WebRoot)
	setStringEnv("DATA_DIR", &c.DataDir)
	if err := setPositiveIntEnv("MAX_STORED_RESULTS", &c.MaxStoredResults); err != nil {
		return err
	}
	return setPositiveIntEnv("RESULT_RETENTION_DAYS", &c.ResultRetentionDays)
}

func (c *Config) loadTLSEnv() {
	setStringEnv("TLS_CERT_FILE", &c.TLSCertFile)
	setStringEnv("TLS_KEY_FILE", &c.TLSKeyFile)
	if autoGen := os.Getenv("TLS_AUTO_GEN"); autoGen != "" {
		c.TLSAutoGen = envBool("TLS_AUTO_GEN")
	}
	if http2Enabled := os.Getenv("HTTP2_ENABLED"); http2Enabled != "" {
		c.HTTP2Enabled = envBool("HTTP2_ENABLED")
	}
}
