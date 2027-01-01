// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Memo is the local representation of a Memos note.
type Memo struct {
	ID         string    `json:"id"`
	Content    string    `json:"content"`
	Visibility string    `json:"visibility"`
	State      string    `json:"state"`
	CreateTime time.Time `json:"createTime"`
	UpdateTime time.Time `json:"updateTime"`
	Pending    bool      `json:"pending,omitempty"`
	PendingID  int64     `json:"pendingId,omitempty"`
}

// PendingMemo is a note queued while the server was unreachable.
type PendingMemo struct {
	ID          int64
	Content     string
	Visibility  string
	Attachments []PendingAttachment
	CreatedAt   time.Time
}

// DB wraps the local SQLite cache.
type DB struct {
	sql *sql.DB
}

func openDB() (*DB, error) {
	dir, err := dataDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	conn, err := sql.Open("sqlite", filepath.Join(dir, "cache.db"))
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	db := &DB{sql: conn}
	if err := db.init(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return db, nil
}

func (d *DB) init() error {
	stmts := []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA busy_timeout=5000`,
		`CREATE TABLE IF NOT EXISTS memos (
			id TEXT PRIMARY KEY,
			content TEXT NOT NULL,
			visibility TEXT NOT NULL,
			state TEXT NOT NULL,
			create_time TEXT NOT NULL,
			update_time TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS pending_memos (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			content TEXT NOT NULL,
			visibility TEXT NOT NULL,
			attachments TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := d.sql.Exec(stmt); err != nil {
			return fmt.Errorf("initialize cache: %w", err)
		}
	}
	if err := d.ensureColumn("pending_memos", "attachments", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migrate cache: %w", err)
	}
	return nil
}

func (d *DB) ensureColumn(table, column, ddl string) error {
	rows, err := d.sql.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()

	found := false
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, pk int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = d.sql.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + ddl)
	return err
}

func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

func formatStoredTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseStoredTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

func insertMemos(tx *sql.Tx, memos []Memo, replace bool) error {
	if replace {
		if _, err := tx.Exec(`DELETE FROM memos`); err != nil {
			return err
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO memos (id, content, visibility, state, create_time, update_time)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			content = excluded.content,
			visibility = excluded.visibility,
			state = excluded.state,
			create_time = excluded.create_time,
			update_time = excluded.update_time`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, memo := range memos {
		if memo.ID == "" || memo.Pending {
			continue
		}
		if _, err := stmt.Exec(
			memo.ID,
			memo.Content,
			memo.Visibility,
			memo.State,
			formatStoredTime(memo.CreateTime),
			formatStoredTime(memo.UpdateTime),
		); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ReplaceMemos(memos []Memo) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertMemos(tx, memos, true); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) UpsertMemos(memos []Memo) error {
	if len(memos) == 0 {
		return nil
	}
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertMemos(tx, memos, false); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) UpsertMemo(memo Memo) error {
	return d.UpsertMemos([]Memo{memo})
}

func (d *DB) DeleteMemo(id string) error {
	_, err := d.sql.Exec(`DELETE FROM memos WHERE id = ?`, id)
	return err
}

func (d *DB) LoadMemos() ([]Memo, error) {
	rows, err := d.sql.Query(`SELECT id, content, visibility, state, create_time, update_time
		FROM memos ORDER BY create_time DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	memos := make([]Memo, 0)
	for rows.Next() {
		var memo Memo
		var createRaw, updateRaw string
		if err := rows.Scan(&memo.ID, &memo.Content, &memo.Visibility, &memo.State, &createRaw, &updateRaw); err != nil {
			return nil, err
		}
		memo.CreateTime = parseStoredTime(createRaw)
		memo.UpdateTime = parseStoredTime(updateRaw)
		memos = append(memos, memo)
	}
	return memos, rows.Err()
}

func (d *DB) AddPending(content, visibility string, attachments []PendingAttachment, createdAt time.Time) (PendingMemo, error) {
	storedAttachments := ""
	if len(attachments) > 0 {
		data, err := json.Marshal(attachments)
		if err != nil {
			return PendingMemo{}, err
		}
		storedAttachments = string(data)
	}
	res, err := d.sql.Exec(
		`INSERT INTO pending_memos (content, visibility, attachments, created_at) VALUES (?, ?, ?, ?)`,
		content, visibility, storedAttachments, formatStoredTime(createdAt),
	)
	if err != nil {
		return PendingMemo{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return PendingMemo{}, err
	}
	return PendingMemo{
		ID:          id,
		Content:     content,
		Visibility:  visibility,
		Attachments: attachments,
		CreatedAt:   createdAt,
	}, nil
}

func (d *DB) ListPending() ([]PendingMemo, error) {
	rows, err := d.sql.Query(`SELECT id, content, visibility, attachments, created_at FROM pending_memos ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	pending := make([]PendingMemo, 0)
	for rows.Next() {
		var item PendingMemo
		var attachmentsRaw, createdRaw string
		if err := rows.Scan(&item.ID, &item.Content, &item.Visibility, &attachmentsRaw, &createdRaw); err != nil {
			return nil, err
		}
		if strings.TrimSpace(attachmentsRaw) != "" {
			if err := json.Unmarshal([]byte(attachmentsRaw), &item.Attachments); err != nil {
				return nil, fmt.Errorf("parse pending attachments: %w", err)
			}
		}
		item.CreatedAt = parseStoredTime(createdRaw)
		pending = append(pending, item)
	}
	return pending, rows.Err()
}

func (d *DB) DeletePending(id int64) error {
	if id <= 0 {
		return errors.New("invalid pending memo id")
	}
	_, err := d.sql.Exec(`DELETE FROM pending_memos WHERE id = ?`, id)
	return err
}
