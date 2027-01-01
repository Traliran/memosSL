// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func TestMarkdownToPango(t *testing.T) {
	got := markdownToPango("Hello **bold** *italic* ~~old~~ `code` #tag [link](https://example.com) https://example.org/a. <script>")
	for _, want := range []string{
		"<b>bold</b>",
		"<i>italic</i>",
		"<s>old</s>",
		"<tt>code</tt>",
		`<a href="tag:tag">#tag</a>`,
		`<a href="https://example.com">link</a>`,
		`<a href="https://example.org/a">https://example.org/a</a>.`,
		"&lt;script&gt;",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("markup missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `href="#"`) {
		t.Fatalf("unsafe link not neutralized:\n%s", got)
	}
	if safeURL("javascript:alert(1)") != "#" {
		t.Fatal("javascript URL not neutralized")
	}
	if pangoEscape(`a&b<c>"d"`) != `a&amp;b&lt;c&gt;&quot;d&quot;` {
		t.Fatal("pangoEscape mismatch")
	}
	if markdownToPango("") != "" {
		t.Fatal("empty markdown should stay empty")
	}
}

func TestVisibilityAndTimestampHelpers(t *testing.T) {
	if visibilityLabel("PUBLIC") != "Public" || visibilityLabel("protected") != "Protected" || visibilityLabel("other") != "Private" {
		t.Fatal("visibilityLabel mismatch")
	}
	if formatTimestamp(time.Time{}) != "Unknown time" {
		t.Fatal("zero timestamp mismatch")
	}
	now := time.Now()
	if got := formatTimestamp(now.Add(10 * time.Second)); got != "just now" {
		t.Fatalf("future = %q", got)
	}
	if got := formatTimestamp(now.Add(-5 * time.Minute)); got != "5 min ago" {
		t.Fatalf("minutes = %q", got)
	}
	if got := formatTimestamp(now.Add(-3 * time.Hour)); got != "3 h ago" {
		t.Fatalf("hours = %q", got)
	}
	if got := formatTimestamp(now.Add(-3 * 24 * time.Hour)); got != "3 d ago" {
		t.Fatalf("days = %q", got)
	}
}

func TestComposerAttachmentPreview(t *testing.T) {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("no display available")
	}
	gtk.Init()
	a := &App{}
	a.composerPreviews = gtk.NewFlowBox()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngData := buf.Bytes()
	if err := a.addComposerAttachment("one.png", pngData); err != nil {
		t.Fatalf("addComposerAttachment: %v", err)
	}
	if len(a.composerAttachments) != 1 || !a.composerPreviews.Visible() {
		t.Fatalf("attachment not added or preview hidden")
	}
	if err := a.addComposerAttachment("bad.txt", []byte("not an image")); err == nil {
		t.Fatal("expected unsupported image error")
	}
	a.removeComposerAttachment(5)
	if len(a.composerAttachments) != 1 {
		t.Fatal("out of range removal changed attachments")
	}
	a.removeComposerAttachment(0)
	if len(a.composerAttachments) != 0 || a.composerPreviews.Visible() {
		t.Fatalf("attachment not removed or preview still visible")
	}
	// Exercise texture creation helpers used by the viewer.
	if _, err := gdk.NewTextureFromBytes(glib.NewBytes(pngData)); err != nil {
		t.Fatalf("texture from png: %v", err)
	}
}
