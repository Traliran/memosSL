// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type apiMemo struct {
	Name        string `json:"name"`
	UID         string `json:"uid"`
	Content     string `json:"content"`
	Visibility  string `json:"visibility"`
	State       string `json:"state"`
	CreateTime  string `json:"createTime"`
	UpdateTime  string `json:"updateTime"`
	DisplayTime string `json:"displayTime"`
}

type apiClient struct {
	baseURL string
	token   string
	http    *http.Client
}

type apiError struct {
	Status int
	Body   string
	Err    error
}

func (e *apiError) Error() string {
	switch {
	case e.Status > 0:
		if e.Body != "" {
			return fmt.Sprintf("server returned %d: %s", e.Status, e.Body)
		}
		return fmt.Sprintf("server returned %d", e.Status)
	case e.Err != nil:
		return e.Err.Error()
	default:
		return "request failed"
	}
}

func (e *apiError) Unwrap() error {
	return e.Err
}

func newAPIClient(cfg Config) *apiClient {
	return &apiClient{
		baseURL: strings.TrimRight(cfg.URL, "/"),
		token:   cfg.Token,
		http:    &http.Client{Timeout: 15 * time.Second},
	}
}

// isOffline reports whether an error came from the network rather than an HTTP response.
func isOffline(err error) bool {
	var apiErr *apiError
	if errors.As(err, &apiErr) {
		return apiErr.Status == 0
	}
	return false
}

func parseAPITime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (m apiMemo) toMemo() Memo {
	id := strings.TrimSpace(m.Name)
	if id == "" {
		id = strings.TrimSpace(m.UID)
	}
	created := parseAPITime(m.CreateTime)
	if created.IsZero() {
		created = parseAPITime(m.DisplayTime)
	}
	if created.IsZero() {
		created = parseAPITime(m.UpdateTime)
	}
	visibility := strings.ToUpper(strings.TrimSpace(m.Visibility))
	if visibility == "" {
		visibility = "PRIVATE"
	}
	state := strings.ToUpper(strings.TrimSpace(m.State))
	if state == "" {
		state = "NORMAL"
	}
	return Memo{
		ID:         id,
		Content:    m.Content,
		Visibility: visibility,
		State:      state,
		CreateTime: created,
		UpdateTime: parseAPITime(m.UpdateTime),
	}
}

func apiErrorMessage(data []byte) string {
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &payload); err == nil && strings.TrimSpace(payload.Message) != "" {
		return strings.TrimSpace(payload.Message)
	}
	msg := strings.TrimSpace(string(data))
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}

func (c *apiClient) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return &apiError{Err: err}
		}
		reader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return &apiError{Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return &apiError{Err: err}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return &apiError{Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &apiError{Status: resp.StatusCode, Body: apiErrorMessage(data)}
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return &apiError{Status: resp.StatusCode, Body: "invalid JSON response", Err: err}
		}
	}
	return nil
}

func memoUID(id string) string {
	return strings.TrimPrefix(strings.TrimSpace(id), "memos/")
}

func (c *apiClient) memoPath(id string) string {
	return "/api/v1/memos/" + url.PathEscape(memoUID(id))
}

// Test checks connectivity and credentials with a minimal listing request.
func (c *apiClient) Test(ctx context.Context) error {
	query := url.Values{}
	query.Set("pageSize", "1")
	return c.do(ctx, http.MethodGet, "/api/v1/memos", query, nil, nil)
}

// ListMemos fetches one page of memos.
func (c *apiClient) ListMemos(ctx context.Context, pageToken string) ([]Memo, string, error) {
	query := url.Values{}
	query.Set("pageSize", "30")
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	var response struct {
		Memos         []apiMemo `json:"memos"`
		NextPageToken string    `json:"nextPageToken"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/memos", query, nil, &response); err != nil {
		return nil, "", err
	}
	memos := make([]Memo, 0, len(response.Memos))
	for _, item := range response.Memos {
		memos = append(memos, item.toMemo())
	}
	return memos, response.NextPageToken, nil
}

// CreateMemo creates a new memo.
func (c *apiClient) CreateMemo(ctx context.Context, content, visibility string) (Memo, error) {
	var response apiMemo
	payload := map[string]string{
		"content":    content,
		"visibility": visibility,
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/memos", nil, payload, &response); err != nil {
		return Memo{}, err
	}
	memo := response.toMemo()
	if memo.ID == "" {
		return Memo{}, &apiError{Status: http.StatusInternalServerError, Body: "create response missing memo name"}
	}
	return memo, nil
}

// UpdateMemo updates the content of an existing memo.
func (c *apiClient) UpdateMemo(ctx context.Context, id, content string) error {
	payload := map[string]string{"content": content}
	return c.do(ctx, http.MethodPatch, c.memoPath(id), nil, payload, nil)
}

// ArchiveMemo marks a memo as archived.
func (c *apiClient) ArchiveMemo(ctx context.Context, id string) error {
	payload := map[string]string{"state": "ARCHIVED"}
	return c.do(ctx, http.MethodPatch, c.memoPath(id), nil, payload, nil)
}

// DeleteMemo deletes a memo.
func (c *apiClient) DeleteMemo(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, c.memoPath(id), nil, nil, nil)
}
