package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
)

func (c *Config) loadBrandingEnv() error {
	if raw := os.Getenv("THEME_ADMIN_TOKEN_SHA256"); raw != "" {
		digest, err := hex.DecodeString(raw)
		if err != nil || len(digest) != sha256.Size {
			return errors.New("THEME_ADMIN_TOKEN_SHA256 must be a 64-digit hexadecimal SHA-256 digest")
		}
		c.ThemeAdminTokenSHA256 = digest
	}
	setBrandingEnv("BRAND_PRIMARY_COLOR_DARK", &c.BrandPrimaryColorDark)
	setBrandingEnv("BRAND_PRIMARY_COLOR_LIGHT", &c.BrandPrimaryColorLight)
	setBrandingEnv("BRAND_SECONDARY_COLOR_DARK", &c.BrandSecondaryColorDark)
	setBrandingEnv("BRAND_SECONDARY_COLOR_LIGHT", &c.BrandSecondaryColorLight)
	setBrandingEnv("BRAND_LOGO_PATH", &c.BrandLogoPath)
	setBrandingEnv("BRAND_LOGO_PATH_LIGHT", &c.BrandLogoPathLight)
	setBrandingEnv("BRAND_LOGO_PATH_DARK", &c.BrandLogoPathDark)
	return c.normalizeBrandColors()
}

func setBrandingEnv(name string, target *string) {
	if value := os.Getenv(name); value != "" {
		*target = value
	}
}
