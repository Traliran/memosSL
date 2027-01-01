// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRoundTripAndPermissions(t *testing.T) {
	setupTestEnv(t)
	cfg := Config{URL: "https://memos.example.com/", Token: " token_123 "}
	if err := saveConfig(cfg); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
	dir, err := configDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config permissions = %o, want 600", perm)
	}
	loaded, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if loaded.Token != "token_123" {
		t.Fatalf("token = %q", loaded.Token)
	}
	if loaded.URL != "https://memos.example.com" {
		t.Fatalf("url = %q", loaded.URL)
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"valid http", Config{URL: "http://localhost:5230", Token: "x"}, true},
		{"valid https", Config{URL: "https://example.com", Token: "x"}, true},
		{"missing url", Config{Token: "x"}, false},
		{"missing token", Config{URL: "https://example.com"}, false},
		{"bad scheme", Config{URL: "ftp://example.com", Token: "x"}, false},
		{"no host", Config{URL: "https://", Token: "x"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateConfig(tc.cfg)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected error")
			}
		})
	}
	if err := saveConfig(Config{}); err == nil {
		t.Fatal("saveConfig accepted invalid config")
	}
}

func TestLoadConfigEnvFallbackAndBadJSON(t *testing.T) {
	setupTestEnv(t)
	t.Setenv("MEMOS_URL", "https://env.example.com/")
	t.Setenv("MEMOS_TOKEN", "env-token")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.URL != "https://env.example.com" || cfg.Token != "env-token" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	dir, err := configDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadConfig()
	if err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("expected parse error, got %v", err)
	}
	if cfg.Token != "env-token" {
		t.Fatalf("env fallback token = %q", cfg.Token)
	}
}

func TestDataDirUsesXDG(t *testing.T) {
	dir := setupTestEnv(t)
	got, err := dataDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "data", "gtk-memos") {
		t.Fatalf("dataDir = %q", got)
	}
}
