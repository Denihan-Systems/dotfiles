package routes

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net"
	"net/http"
	"time"
)

// Only a validated Serve login is shared. Never send credentials or snapshots.
func authorize(ctx context.Context, socket, login string) bool {
	if socket == "" {
		return true
	}
	payload, err := json.Marshal(map[string]string{"login": login})
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/dotfiles/authorize", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 4096, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusNoContent
}
