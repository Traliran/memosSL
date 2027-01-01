// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAPIClientTestAndList(t *testing.T) {
	var authSeen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = r.Header.Get("Authorization")
		if r.URL.Path != "/api/v1/memos" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("pageSize") != "30" && r.URL.Query().Get("pageSize") != "1" {
			t.Errorf("unexpected pageSize: %s", r.URL.RawQuery)
		}
		if r.URL.Query().Get("pageToken") == "next" {
			_, _ = io.WriteString(w, `{"memos":[],"nextPageToken":""}`)
			return
		}
		_, _ = io.WriteString(w, `{"memos":[{"name":"memos/abc","uid":"abc","content":"hello","visibility":"public","state":"normal","createTime":"2026-01-02T03:04:05Z","updateTime":"2026-01-02T03:05:05Z"}],"nextPageToken":"next"}`)
	}))
	defer server.Close()

	client := newAPIClient(Config{URL: server.URL + "/", Token: "tok"})
	if err := client.Test(context.Background()); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if authSeen != "Bearer tok" {
		t.Fatalf("authorization = %q", authSeen)
	}
	memos, token, err := client.ListMemos(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(memos) != 1 || memos[0].ID != "memos/abc" || memos[0].Visibility != "PUBLIC" || memos[0].State != "NORMAL" {
		t.Fatalf("unexpected memo: %+v", memos)
	}
	if !memos[0].CreateTime.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("create time = %v", memos[0].CreateTime)
	}
	if token != "next" {
		t.Fatalf("token = %q", token)
	}
	_, _, err = client.ListMemos(context.Background(), "next")
	if err != nil {
		t.Fatal(err)
	}
}

func TestAPIMutations(t *testing.T) {
	type seenRequest struct {
		method string
		path   string
		body   map[string]any
	}
	requests := make([]seenRequest, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		requests = append(requests, seenRequest{method: r.Method, path: r.URL.Path, body: body})
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/memos":
			_, _ = io.WriteString(w, `{"name":"memos/new","content":"hi","visibility":"PRIVATE","state":"NORMAL","createTime":"2026-01-01T00:00:00Z"}`)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	defer server.Close()
	client := newAPIClient(Config{URL: server.URL, Token: "t"})

	ctx := context.Background()
	memo, err := client.CreateMemo(ctx, "hi", "PRIVATE")
	if err != nil || memo.ID != "memos/new" {
		t.Fatalf("CreateMemo = %+v, %v", memo, err)
	}
	if err := client.UpdateMemo(ctx, "memos/new", "updated"); err != nil {
		t.Fatal(err)
	}
	if err := client.ArchiveMemo(ctx, "new"); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteMemo(ctx, "memos/new"); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 4 {
		t.Fatalf("requests = %d", len(requests))
	}
	if requests[0].method != "POST" || requests[0].body["content"] != "hi" || requests[0].body["visibility"] != "PRIVATE" {
		t.Fatalf("create request = %+v", requests[0])
	}
	if requests[1].method != "PATCH" || requests[1].path != "/api/v1/memos/new" || requests[1].body["content"] != "updated" {
		t.Fatalf("update request = %+v", requests[1])
	}
	if requests[2].method != "PATCH" || requests[2].body["state"] != "ARCHIVED" {
		t.Fatalf("archive request = %+v", requests[2])
	}
	if requests[3].method != "DELETE" || requests[3].path != "/api/v1/memos/new" {
		t.Fatalf("delete request = %+v", requests[3])
	}
}

func TestAPIErrorsAndOffline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/memos":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"bad token"}`)
		case "/badjson":
			_, _ = io.WriteString(w, `{bad`)
		case "/missing":
			_, _ = io.WriteString(w, `{"uid":"only"}`)
		}
	}))
	defer server.Close()
	client := newAPIClient(Config{URL: server.URL, Token: "t"})
	_, _, err := client.ListMemos(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	if isOffline(err) {
		t.Fatal("HTTP error marked offline")
	}
	var bad map[string]any
	if err := client.do(context.Background(), http.MethodGet, "/badjson", nil, nil, &bad); err == nil {
		t.Fatal("expected invalid JSON error")
	}
	if _, err := client.CreateMemo(context.Background(), "x", ""); err == nil {
		t.Fatal("expected create error on 401 server")
	}
	server.Close()
	_, _, err = client.ListMemos(context.Background(), "")
	if err == nil || !isOffline(err) {
		t.Fatalf("expected offline error, got %v", err)
	}
}

func TestAPIUploadAttachmentJSON(t *testing.T) {
	var got map[string]string
	var contentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/attachments" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		contentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = io.WriteString(w, `{"name":"attachments/abc123","filename":"photo one.png","contentType":"image/png"}`)
	}))
	defer server.Close()
	client := newAPIClient(Config{URL: server.URL, Token: "t"})
	data := []byte{0x89, 'P', 'N', 'G'}
	att, err := client.UploadAttachment(context.Background(), "source.png", "image/png", data)
	if err != nil {
		t.Fatalf("UploadAttachment: %v", err)
	}
	if !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("content type = %q", contentType)
	}
	if got["filename"] != "source.png" || got["type"] != "image/png" {
		t.Fatalf("payload = %+v", got)
	}
	decoded, err := base64.StdEncoding.DecodeString(got["content"])
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatalf("base64 payload mismatch: %q, %v", got["content"], err)
	}
	if att.ID != "abc123" || att.Filename != "photo one.png" {
		t.Fatalf("attachment = %+v", att)
	}
	if att.URL != "/file/attachments/abc123/photo%20one.png" {
		t.Fatalf("attachment URL = %q", att.URL)
	}
}

func TestAPIUploadAttachmentMissingName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"filename":"x.png"}`)
	}))
	defer server.Close()
	client := newAPIClient(Config{URL: server.URL, Token: "t"})
	if _, err := client.UploadAttachment(context.Background(), "x.png", "image/png", []byte("x")); err == nil {
		t.Fatal("expected missing name error")
	}
	if _, err := client.UploadAttachment(context.Background(), "x.png", "image/png", nil); err == nil {
		t.Fatal("expected empty image error")
	}
}

func TestAPIDownloadImage(t *testing.T) {
	var authSeen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/file/attachments/id/a.png":
			_, _ = w.Write([]byte("png-bytes"))
		case "/file/attachments/id/missing.png":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"not found"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := newAPIClient(Config{URL: server.URL, Token: "secret"})
	data, err := client.DownloadImage(context.Background(), "/file/attachments/id/a.png")
	if err != nil || string(data) != "png-bytes" {
		t.Fatalf("DownloadImage = %q, %v", data, err)
	}
	if authSeen != "Bearer secret" {
		t.Fatalf("relative download auth = %q", authSeen)
	}
	if _, err := client.DownloadImage(context.Background(), "/file/attachments/id/missing.png"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected 404, got %v", err)
	}
	if _, err := client.DownloadImage(context.Background(), ""); err == nil {
		t.Fatal("expected empty URL error")
	}
}

func TestAPIDownloadExternalDoesNotLeakToken(t *testing.T) {
	var externalAuth string
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("ok"))
	}))
	defer external.Close()
	client := newAPIClient(Config{URL: "http://127.0.0.1:1", Token: "secret"})
	data, err := client.DownloadImage(context.Background(), external.URL+"/image.png")
	if err != nil || string(data) != "ok" {
		t.Fatalf("external download = %q, %v", data, err)
	}
	if externalAuth != "" {
		t.Fatalf("leaked Authorization header: %q", externalAuth)
	}
}

func TestAPIMemoFormattingHelpers(t *testing.T) {
	if got := memoUID("memos/abc"); got != "abc" {
		t.Fatalf("memoUID = %q", got)
	}
	if got := memoUID(" abc "); got != "abc" {
		t.Fatalf("memoUID trimmed = %q", got)
	}
	if got := apiErrorMessage([]byte(`{"message":"oops"}`)); got != "oops" {
		t.Fatalf("apiErrorMessage = %q", got)
	}
	if got := apiErrorMessage([]byte(`plain`)); got != "plain" {
		t.Fatalf("apiErrorMessage plain = %q", got)
	}
	long := strings.Repeat("x", 350)
	if got := apiErrorMessage([]byte(long)); len(got) > 304 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long error not truncated: %d", len(got))
	}
	var apiErr apiError
	if apiErr.Error() != "request failed" {
		t.Fatalf("empty apiError = %q", apiErr.Error())
	}
	apiErr = apiError{Status: 500}
	if apiErr.Error() != "server returned 500" {
		t.Fatalf("status apiError = %q", apiErr.Error())
	}
	apiErr = apiError{Status: 500, Body: "boom"}
	if apiErr.Error() != fmt.Sprintf("server returned 500: boom") {
		t.Fatalf("body apiError = %q", apiErr.Error())
	}
	if !parseAPITime("").IsZero() || !parseAPITime("bad").IsZero() {
		t.Fatal("bad API time should be zero")
	}
}
