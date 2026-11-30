// Package hookclient forwards a hook payload from a harness to the sidecar.
//
// It runs inside the agent's hook path, once per event, so it must be fast
// and must never get in the way: it never prints, and failures are reported
// to the caller only so they can be ignored deliberately.
package hookclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// NewHTTPClient returns a client that never follows redirects: a hook
// payload carries prompts and tool output, and must reach the sidecar's hook
// receiver or nowhere.
func NewHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Send posts payload to url, giving up after timeout.
func Send(ctx context.Context, client *http.Client, url string, payload []byte, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("hook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("hook send: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("hook send: status %d", resp.StatusCode)
	}
	return nil
}
