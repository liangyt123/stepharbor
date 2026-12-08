package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type settings struct {
	Workers int    `json:"workers" yaml:"workers" env:"TEST_CONFIG_WORKERS"`
	Token   string `json:"token" yaml:"token" env:"TEST_CONFIG_TOKEN"`
	Enabled bool   `json:"enabled" yaml:"enabled" env:"TEST_CONFIG_ENABLED"`
}

func fixture(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadPrecedence(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"config.json", `{"workers":2,"enabled":false}`},
		{"config.yaml", "workers: 2\nenabled: false\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := fixture(t, tc.name, tc.text)
			opts := Options[settings]{
				Defaults:    func() settings { return settings{Workers: 1, Enabled: true, Token: "default"} },
				Environment: map[string]string{"TEST_CONFIG_WORKERS": "3", "TEST_CONFIG_TOKEN": "secret"},
				Validate: func(value settings) error {
					if value.Workers != 3 || value.Enabled || value.Token != "secret" {
						return errors.New("wrong precedence")
					}
					return nil
				},
			}
			value, err := Load(path, opts)
			if err != nil || value.Workers != 3 || value.Enabled || value.Token != "secret" {
				t.Fatal("load did not apply precedence", err)
			}
			opts.Environment = map[string]string{}
			opts.Validate = nil
			value, err = Load(path, opts)
			if err != nil || value.Workers != 2 || value.Enabled || value.Token != "default" {
				t.Fatal("file did not preserve omitted defaults", err)
			}
		})
	}
}

func TestLoadRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"unknown.json", `{"typo":"secret"}`},
		{"unknown.yaml", "typo: secret\n"},
		{"trailing.json", `{} {}`},
		{"trailing.yaml", "{}\n---\n{}\n"},
		{"null.json", "null"},
		{"null.yaml", "null\n"},
		{"invalid.yaml", "workers: secret\n"},
		{"duplicate.yaml", "workers: 1\nworkers: 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := Load(fixture(t, tc.name, tc.text), Options[settings]{Environment: map[string]string{}})
			if err != ErrDecode || value != (settings{}) {
				t.Fatalf("expected safe decode failure: %v", err)
			}
		})
	}
	value, err := Load("", Options[settings]{Environment: map[string]string{"TEST_CONFIG_WORKERS": "secret"}})
	if err != ErrEnvironment || value != (settings{}) {
		t.Fatal("invalid environment accepted", err)
	}
	_, err = Load("", Options[settings]{Environment: map[string]string{}, Validate: func(settings) error { return errors.New("secret") }})
	if err != ErrValidation {
		t.Fatal("validation error was not sanitized", err)
	}
	_, err = Load(fixture(t, "large.json", strings.Repeat(" ", maxFileBytes+1)), Options[settings]{})
	if err != ErrRead {
		t.Fatal("oversized file accepted", err)
	}
	if _, err := Load("", Options[int]{}); err != ErrType {
		t.Fatal("nonstruct accepted", err)
	}
}

func TestLoadProcessEnvironment(t *testing.T) {
	t.Setenv("TEST_CONFIG_WORKERS", "7")
	value, err := Load("", Options[settings]{})
	if err != nil || value.Workers != 7 {
		t.Fatal("process environment was not applied", err)
	}
	value, err = Load("", Options[settings]{Environment: map[string]string{}})
	if err != nil || value.Workers != 0 {
		t.Fatal("explicit environment did not isolate process values", err)
	}
}
