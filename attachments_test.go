// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractAndStripImageMarkdown(t *testing.T) {
	content := "Hello\n![first](/file/attachments/1/a.png)\nworld\n![dup](/file/attachments/1/a.png)\n![second](https://example.com/b.jpg)"
	refs := extractImageRefs(content)
	if len(refs) != 2 {
		t.Fatalf("refs = %+v", refs)
	}
	if refs[0].Alt != "first" || refs[0].URL != "/file/attachments/1/a.png" {
		t.Fatalf("first ref = %+v", refs[0])
	}
	if refs[1].Alt != "second" || refs[1].URL != "https://example.com/b.jpg" {
		t.Fatalf("second ref = %+v", refs[1])
	}
	stripped := stripImageMarkdown(content)
	if strings.Contains(stripped, "![") || strings.Contains(stripped, "\n\n\n") {
		t.Fatalf("stripped = %q", stripped)
	}
	if !strings.Contains(stripped, "Hello") || !strings.Contains(stripped, "world") {
		t.Fatalf("stripped lost text: %q", stripped)
	}
	if len(extractImageRefs("no images")) != 0 {
		t.Fatal("unexpected refs")
	}
	if got := stripImageMarkdown("![only](x)"); got != "" {
		t.Fatalf("only image stripped = %q", got)
	}
}

func TestImageMarkdownHelpers(t *testing.T) {
	if got := imageMarkdown("a[b].png", "/file/x"); got != "![ab.png](/file/x)" {
		t.Fatalf("imageMarkdown = %q", got)
	}
	if got := imageMarkdown("", "/file/x"); got != "![image](/file/x)" {
		t.Fatalf("empty alt = %q", got)
	}
	if got := appendAttachmentMarkdown("", []string{"![a](u)"}); got != "![a](u)" {
		t.Fatalf("append empty = %q", got)
	}
	if got := appendAttachmentMarkdown("text\n\n", []string{"![a](u)", "![b](v)"}); got != "text\n\n![a](u)\n![b](v)" {
		t.Fatalf("append = %q", got)
	}
	if got := appendAttachmentMarkdown("text", nil); got != "text" {
		t.Fatalf("append no markdowns = %q", got)
	}
	link, err := attachmentURLFromName("attachments/abc", "photo one.png")
	if err != nil || link != "/file/attachments/abc/photo%20one.png" {
		t.Fatalf("attachmentURLFromName = %q, %v", link, err)
	}
	if link, err := attachmentURLFromName("attachments/abc", ""); err != nil || link != "/file/attachments/abc/image" {
		t.Fatalf("default filename = %q, %v", link, err)
	}
	if _, err := attachmentURLFromName("", "a.png"); err == nil {
		t.Fatal("expected missing name error")
	}
	if got := attachmentIDFromName("attachments/xyz"); got != "xyz" {
		t.Fatalf("attachmentIDFromName = %q", got)
	}
}

func TestDetectImageType(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}
	gif := []byte("GIF89a")
	if got, err := detectImageType("x.bin", png); err != nil || got != "image/png" {
		t.Fatalf("png = %q, %v", got, err)
	}
	if got, err := detectImageType("x.bin", jpeg); err != nil || got != "image/jpeg" {
		t.Fatalf("jpeg = %q, %v", got, err)
	}
	if got, err := detectImageType("x.bin", gif); err != nil || got != "image/gif" {
		t.Fatalf("gif = %q, %v", got, err)
	}
	if got, err := detectImageType("x.webp", []byte("not recognized")); err != nil || got != "image/webp" {
		t.Fatalf("webp fallback = %q, %v", got, err)
	}
	if _, err := detectImageType("x.txt", []byte("plain text")); err == nil {
		t.Fatal("expected unsupported type error")
	}
	if _, err := detectImageType("x.png", nil); err == nil {
		t.Fatal("expected empty image error")
	}
}

func TestResolveAttachmentURL(t *testing.T) {
	if got := resolveAttachmentURL("https://memos.example.com/", "/file/a.png"); got != "https://memos.example.com/file/a.png" {
		t.Fatalf("relative = %q", got)
	}
	if got := resolveAttachmentURL("https://memos.example.com", "file/a.png"); got != "https://memos.example.com/file/a.png" {
		t.Fatalf("no slash = %q", got)
	}
	if got := resolveAttachmentURL("https://memos.example.com", "https://cdn.example.com/a.png"); got != "https://cdn.example.com/a.png" {
		t.Fatalf("absolute = %q", got)
	}
	if got := resolveAttachmentURL("https://memos.example.com", ""); got != "" {
		t.Fatalf("empty = %q", got)
	}
}

func TestImageCache(t *testing.T) {
	setupTestEnv(t)
	url := "/file/attachments/abc/photo.png"
	if _, ok := readCachedImage(url); ok {
		t.Fatal("cache should start empty")
	}
	data := []byte("image-bytes")
	if err := writeCachedImage(url, data); err != nil {
		t.Fatalf("writeCachedImage: %v", err)
	}
	got, ok := readCachedImage(url)
	if !ok || !bytes.Equal(got, data) {
		t.Fatalf("readCachedImage = %q, %v", got, ok)
	}
	path, err := imageCachePath(url)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("cache file permissions = %o", perm)
	}
	if filepath.Dir(path) != filepath.Join(os.Getenv("XDG_DATA_HOME"), "gtk-memos", "images") {
		t.Fatalf("cache dir = %q", filepath.Dir(path))
	}
	if err := writeCachedImage(url, nil); err == nil {
		t.Fatal("expected empty image error")
	}
	if err := writeCachedImage("", data); err == nil {
		t.Fatal("expected empty URL error")
	}
}
