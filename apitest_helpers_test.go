// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"database/sql"
	"os"
	"path/filepath"
)

func openOldDB(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	conn, err := sql.Open("sqlite", filepath.Join(dir, "cache.db"))
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Exec(`CREATE TABLE pending_memos (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		content TEXT NOT NULL,
		visibility TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`)
	return err
}
