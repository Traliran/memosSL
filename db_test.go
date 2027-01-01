// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"
)

func TestDBCacheRoundTrip(t *testing.T) {
	setupTestEnv(t)
	db, err := openDB()
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	memos := []Memo{
		{ID: "a", Content: "older", Visibility: "PRIVATE", State: "NORMAL", CreateTime: now, UpdateTime: now},
		{ID: "b", Content: "newer", Visibility: "PUBLIC", State: "NORMAL", CreateTime: now.Add(time.Hour), UpdateTime: now},
		{ID: "", Content: "skip", Visibility: "PRIVATE", State: "NORMAL"},
		{ID: "pending-x", Content: "skip pending", Pending: true},
	}
	if err := db.ReplaceMemos(memos); err != nil {
		t.Fatalf("ReplaceMemos: %v", err)
	}
	loaded, err := db.LoadMemos()
	if err != nil {
		t.Fatalf("LoadMemos: %v", err)
	}
	if len(loaded) != 2 || loaded[0].ID != "b" || loaded[1].ID != "a" {
		t.Fatalf("unexpected memos: %+v", loaded)
	}
	if !loaded[0].CreateTime.Equal(now.Add(time.Hour)) {
		t.Fatalf("create time = %v", loaded[0].CreateTime)
	}

	updated := loaded[0]
	updated.Content = "changed"
	if err := db.UpsertMemo(updated); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteMemo("a"); err != nil {
		t.Fatal(err)
	}
	loaded, err = db.LoadMemos()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Content != "changed" {
		t.Fatalf("unexpected memos after update/delete: %+v", loaded)
	}
	if err := db.UpsertMemos(nil); err != nil {
		t.Fatalf("empty upsert: %v", err)
	}
}

func TestDBPendingWithAttachments(t *testing.T) {
	setupTestEnv(t)
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	created := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	attachments := []PendingAttachment{
		{Filename: "photo.png", Type: "image/png", Data: []byte{1, 2, 3, 4}},
	}
	item, err := db.AddPending("note", "PROTECTED", attachments, created)
	if err != nil {
		t.Fatalf("AddPending: %v", err)
	}
	if item.ID == 0 {
		t.Fatal("missing pending id")
	}
	pending, err := db.ListPending()
	if err != nil {
		t.Fatalf("ListPending: %v", err)
	}
	if len(pending) != 1 || pending[0].Content != "note" || pending[0].Visibility != "PROTECTED" {
		t.Fatalf("unexpected pending: %+v", pending)
	}
	if len(pending[0].Attachments) != 1 || !bytes.Equal(pending[0].Attachments[0].Data, attachments[0].Data) {
		t.Fatalf("attachments did not round-trip: %+v", pending[0].Attachments)
	}
	if !pending[0].CreatedAt.Equal(created) {
		t.Fatalf("created = %v", pending[0].CreatedAt)
	}
	if err := db.DeletePending(item.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeletePending(0); err == nil {
		t.Fatal("expected invalid pending id error")
	}
	pending, err = db.ListPending()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending not deleted: %+v", pending)
	}
}

func TestDBMigratesPendingAttachmentsColumn(t *testing.T) {
	dir := setupTestEnv(t)
	cfgDir := filepath.Join(dir, "data", "gtk-memos")
	if err := openOldDB(cfgDir); err != nil {
		t.Fatal(err)
	}
	db, err := openDB()
	if err != nil {
		t.Fatalf("openDB migration: %v", err)
	}
	defer db.Close()
	if _, err := db.AddPending("old", "PRIVATE", []PendingAttachment{{Filename: "a.png", Type: "image/png", Data: []byte("x")}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	pending, err := db.ListPending()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || len(pending[0].Attachments) != 1 {
		t.Fatalf("unexpected pending after migration: %+v", pending)
	}
}

func TestParseStoredTime(t *testing.T) {
	if !parseStoredTime("").IsZero() {
		t.Fatal("empty time should be zero")
	}
	if !parseStoredTime("bad").IsZero() {
		t.Fatal("bad time should be zero")
	}
	want := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	if got := parseStoredTime(formatStoredTime(want)); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := parseStoredTime("2026-05-06T07:08:09Z"); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
}
