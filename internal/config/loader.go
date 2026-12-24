package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultBakedPath = "/etc/forge/default.yaml"
	defaultLocalPath = "config/default.yaml"
)

// LookupFunc resolves environment variables (injectable for tests).
type LookupFunc func(string) (string, bool)

// Load resolves full service configuration with 4-layer precedence:
// 1. config/default.yaml (/etc/forge/default.yaml in container)
// 2. CONFIG_FILE YAML overlay (optional)
// 3. Environment variable overrides
// 4. *_FILE secrets (DATABASE_PASSWORD_FILE)
func Load() (Config, error) {
	return LoadWithLookup(os.LookupEnv, os.ReadFile)
}

// LoadHealthcheckPort resolves only server.port without requiring database secrets.
func LoadHealthcheckPort() (int, error) {
	return LoadHealthcheckPortWithLookup(os.LookupEnv, os.ReadFile)
}

func LoadWithLookup(lookup LookupFunc, readFile func(string) ([]byte, error)) (Config, error) {
	cfg, err := loadYAMLChain(lookup, readFile)
	if err != nil {
		return Config{}, err
	}
	if err := applyEnvOverrides(&cfg, lookup, readFile); err != nil {
		return Config{}, err
	}
	if err := validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func LoadHealthcheckPortWithLookup(lookup LookupFunc, readFile func(string) ([]byte, error)) (int, error) {
	cfg, err := loadYAMLChain(lookup, readFile)
	if err != nil {
		return 0, err
	}
	if raw, ok := lookup("SERVER_PORT"); ok && strings.TrimSpace(raw) != "" {
		port, err := parsePositiveInt("SERVER_PORT", raw)
		if err != nil {
			return 0, err
		}
		cfg.Server.Port = port
	}
	if cfg.Server.Port < 1 || cfg.Server.Port > 65535 {
		return 0, fmt.Errorf("server.port must be between 1 and 65535, got %d", cfg.Server.Port)
	}
	return cfg.Server.Port, nil
}

func loadYAMLChain(lookup LookupFunc, readFile func(string) ([]byte, error)) (Config, error) {
	var cfg Config
	defaultPath := resolveDefaultYAMLPath(readFile)
	if defaultPath == "" {
		return Config{}, errors.New("default config YAML not found at /etc/forge/default.yaml or config/default.yaml")
	}
	if err := decodeStrictYAMLFile(&cfg, defaultPath, readFile); err != nil {
		return Config{}, fmt.Errorf("load default config %q: %w", defaultPath, err)
	}

	if overlay, ok := lookup("CONFIG_FILE"); ok && strings.TrimSpace(overlay) != "" {
		if err := decodeStrictYAMLFile(&cfg, strings.TrimSpace(overlay), readFile); err != nil {
			return Config{}, fmt.Errorf("load overlay config %q: %w", overlay, err)
		}
	}
	return cfg, nil
}

func resolveDefaultYAMLPath(readFile func(string) ([]byte, error)) string {
	for _, candidate := range []string{defaultBakedPath, defaultLocalPath} {
		if _, err := readFile(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func decodeStrictYAMLFile(target *Config, path string, readFile func(string) ([]byte, error)) error {
	raw, err := readFile(path)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(target); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
