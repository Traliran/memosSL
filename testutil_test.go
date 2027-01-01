// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"testing"
)

func setupTestEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir+"/config")
	t.Setenv("XDG_DATA_HOME", dir+"/data")
	t.Setenv("HOME", dir)
	t.Setenv("MEMOS_URL", "")
	t.Setenv("MEMOS_TOKEN", "")
	return dir
}
