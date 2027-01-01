// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Config holds the Memos server credentials.
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func configDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "gtk-memos"), nil
}

func dataDir() (string, error) {
	if base := os.Getenv("XDG_DATA_HOME"); base != "" {
		return filepath.Join(base, "gtk-memos"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "gtk-memos"), nil
}

func loadConfig() (Config, error) {
	var cfg Config
	var firstErr error

	if dir, err := configDir(); err == nil {
		path := filepath.Join(dir, "config.json")
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(data, &cfg); err != nil {
				firstErr = fmt.Errorf("parse %s: %w", path, err)
				cfg = Config{}
			}
		case !errors.Is(err, os.ErrNotExist):
			firstErr = fmt.Errorf("read %s: %w", path, err)
		}
	}

	if cfg.URL == "" {
		cfg.URL = os.Getenv("MEMOS_URL")
	}
	if cfg.Token == "" {
		cfg.Token = os.Getenv("MEMOS_TOKEN")
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	return cfg, firstErr
}

func validateConfig(cfg Config) error {
	if cfg.URL == "" {
		return errors.New("server URL is required")
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("server URL must start with http:// or https://")
	}
	if cfg.Token == "" {
		return errors.New("personal access token is required")
	}
	return nil
}

func saveConfig(cfg Config) error {
	if err := validateConfig(cfg); err != nil {
		return err
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	path := filepath.Join(dir, "config.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
