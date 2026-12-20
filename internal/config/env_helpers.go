package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func setStringEnv(name string, target *string) {
	if value := os.Getenv(name); value != "" {
		*target = value
	}
}

func envBool(name string) bool {
	val := os.Getenv(name)
	return val == "true" || val == "1"
}

func envCSV(name string) []string {
	raw := os.Getenv(name)
	if raw == "" {
		return nil
	}
	entries := strings.Split(raw, ",")
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		value := strings.TrimSpace(entry)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func setPositiveIntEnv(name string, target *int) error {
	raw := os.Getenv(name)
	if raw == "" {
		return nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fmt.Errorf("invalid %s %q: must be a positive integer", name, raw)
	}
	*target = v
	return nil
}
