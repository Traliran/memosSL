// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// UploadedAttachment describes an attachment stored on the Memos server.
type UploadedAttachment struct {
	ID          string
	Filename    string
	ContentType string
	URL         string
}

// PendingAttachment is an image waiting in the offline queue.
type PendingAttachment struct {
	Filename string `json:"filename"`
	Type     string `json:"type"`
	Data     []byte `json:"data"`
}

type imageRef struct {
	Alt string
	URL string
}

var reImage = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)`)

func extractImageRefs(content string) []imageRef {
	matches := reImage.FindAllStringSubmatch(content, -1)
	refs := make([]imageRef, 0, len(matches))
	seen := make(map[string]bool, len(matches))
	for _, match := range matches {
		if len(match) < 3 {
			continue
		}
		rawURL := strings.TrimSpace(match[2])
		if rawURL == "" || seen[rawURL] {
			continue
		}
		seen[rawURL] = true
		refs = append(refs, imageRef{Alt: match[1], URL: rawURL})
	}
	return refs
}

func stripImageMarkdown(content string) string {
	stripped := reImage.ReplaceAllString(content, "")
	for strings.Contains(stripped, "\n\n\n") {
		stripped = strings.ReplaceAll(stripped, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(stripped)
}

func imageMarkdown(filename, rawURL string) string {
	alt := strings.NewReplacer("[", "", "]", "", "\n", " ", "\r", " ").Replace(filename)
	if alt == "" {
		alt = "image"
	}
	return fmt.Sprintf("![%s](%s)", alt, rawURL)
}

func appendAttachmentMarkdown(content string, markdowns []string) string {
	if len(markdowns) == 0 {
		return content
	}
	joined := strings.Join(markdowns, "\n")
	if strings.TrimSpace(content) == "" {
		return joined
	}
	return strings.TrimRight(content, "\n") + "\n\n" + joined
}

func attachmentURLFromName(name, filename string) (string, error) {
	name = strings.TrimSpace(name)
	id := strings.TrimPrefix(name, "attachments/")
	id = strings.Trim(id, "/")
	if id == "" {
		return "", errors.New("attachment response missing name")
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		filename = "image"
	}
	return "/file/attachments/" + url.PathEscape(id) + "/" + url.PathEscape(filename), nil
}

func attachmentIDFromName(name string) string {
	id := strings.TrimPrefix(strings.TrimSpace(name), "attachments/")
	return strings.Trim(id, "/")
}

func detectImageType(filename string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("image is empty")
	}
	contentType := http.DetectContentType(data)
	if idx := strings.IndexByte(contentType, ';'); idx >= 0 {
		contentType = strings.TrimSpace(contentType[:idx])
	}
	if strings.HasPrefix(contentType, "image/") {
		return contentType, nil
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".png":
		return "image/png", nil
	case ".jpg", ".jpeg":
		return "image/jpeg", nil
	case ".gif":
		return "image/gif", nil
	case ".webp":
		return "image/webp", nil
	}
	return "", fmt.Errorf("unsupported image type: %s", contentType)
}

func resolveAttachmentURL(baseURL, rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	lower := strings.ToLower(rawURL)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return rawURL
	}
	base := strings.TrimRight(baseURL, "/")
	if strings.HasPrefix(rawURL, "/") {
		return base + rawURL
	}
	return base + "/" + rawURL
}

func imageCachePath(rawURL string) (string, error) {
	dir, err := dataDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(rawURL))
	return filepath.Join(dir, "images", hex.EncodeToString(sum[:])+".img"), nil
}

func readCachedImage(rawURL string) ([]byte, bool) {
	path, err := imageCachePath(rawURL)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

func writeCachedImage(rawURL string, data []byte) error {
	if len(data) == 0 || strings.TrimSpace(rawURL) == "" {
		return errors.New("empty image cache entry")
	}
	path, err := imageCachePath(rawURL)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// UploadAttachment uploads an image using the Memos 0.30 JSON attachment API.
func (c *apiClient) UploadAttachment(ctx context.Context, filename, contentType string, data []byte) (UploadedAttachment, error) {
	if len(data) == 0 {
		return UploadedAttachment{}, errors.New("image is empty")
	}
	payload := struct {
		Filename string `json:"filename"`
		Type     string `json:"type"`
		Content  string `json:"content"`
	}{
		Filename: filename,
		Type:     contentType,
		Content:  base64.StdEncoding.EncodeToString(data),
	}
	var response struct {
		Name        string `json:"name"`
		UID         string `json:"uid"`
		Filename    string `json:"filename"`
		ContentType string `json:"contentType"`
		Type        string `json:"type"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/attachments", nil, payload, &response); err != nil {
		return UploadedAttachment{}, err
	}
	respName := strings.TrimSpace(response.Name)
	if respName == "" {
		respName = strings.TrimSpace(response.UID)
	}
	if response.Filename == "" {
		response.Filename = filename
	}
	link, err := attachmentURLFromName(respName, response.Filename)
	if err != nil {
		return UploadedAttachment{}, &apiError{Status: http.StatusInternalServerError, Body: err.Error()}
	}
	respType := response.ContentType
	if respType == "" {
		respType = response.Type
	}
	if respType == "" {
		respType = contentType
	}
	return UploadedAttachment{
		ID:          attachmentIDFromName(respName),
		Filename:    response.Filename,
		ContentType: respType,
		URL:         link,
	}, nil
}

// DownloadImage fetches an image, sending credentials only to the configured server.
func (c *apiClient) DownloadImage(ctx context.Context, rawURL string) ([]byte, error) {
	target := resolveAttachmentURL(c.baseURL, rawURL)
	if target == "" {
		return nil, &apiError{Err: errors.New("empty image URL")}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &apiError{Err: err}
	}
	req.Header.Set("Accept", "image/*,*/*")
	base := strings.TrimRight(c.baseURL, "/")
	if target == base || strings.HasPrefix(target, base+"/") {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &apiError{Err: err}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, &apiError{Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &apiError{Status: resp.StatusCode, Body: apiErrorMessage(data)}
	}
	if len(data) == 0 {
		return nil, &apiError{Status: http.StatusBadGateway, Body: "empty image response"}
	}
	return data, nil
}
