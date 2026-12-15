package moe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrTitlerUnavailable = errors.New("Titler is not enabled for the configured Ruta client")

// SuggestTitle asks the configured provider, never a URL supplied by the huddle.
func (b *Backend) SuggestTitle(ctx context.Context, text string) (string, error) {
	if b.apiKey == "" {
		return "", ErrTitlerUnavailable
	}
	const maxLength = 60 // Ruta counts Unicode code points.
	body, err := json.Marshal(struct {
		Messages  []map[string]string `json:"messages"`
		MaxLength int                 `json:"max_length"`
	}{[]map[string]string{{"role": "user", "content": text}}, maxLength})
	if err != nil {
		return "", err
	}
	// Keep the interactive operation inside the PWK client's default timeout.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.base.String()+"/tools/titler", bytes.NewReader(body))
	if err != nil {
		return "", errors.New("could not create Titler request")
	}
	req.Header.Set("Authorization", "Bearer "+b.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := providerClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("Titler request failed")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable:
		return "", ErrTitlerUnavailable
	case http.StatusGatewayTimeout:
		return "", context.DeadlineExceeded
	default:
		return "", errors.New("Titler request failed")
	}
	const limit = 4 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var result struct {
		Title string `json:"title"`
	}
	if err != nil || len(data) > limit || json.Unmarshal(data, &result) != nil {
		return "", errors.New("invalid Titler response")
	}
	title := strings.TrimSpace(result.Title)
	if title == "" || utf8.RuneCountInString(title) > maxLength || strings.ContainsFunc(title, unicode.IsControl) {
		return "", errors.New("invalid Titler title")
	}
	return title, nil
}
