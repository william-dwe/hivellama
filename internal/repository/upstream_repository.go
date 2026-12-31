package repository

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"time"
)

// UpstreamRepository sends one inference request to a worker or to Ollama.
type UpstreamRepository interface {
	Send(ctx context.Context, baseURL, path, key string, body []byte) (*http.Response, error)
}

type UpstreamRepositoryImpl struct{ client *http.Client }

func NewUpstreamRepository() *UpstreamRepositoryImpl {
	return &UpstreamRepositoryImpl{client: NewHTTPClient(0)}
}

// NewHTTPClient never uses a proxy or follows a redirect, so a key only goes
// to the address it was meant for.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:       nil,
			DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			// Long, because the first reply waits for the model to load.
			ResponseHeaderTimeout: 10 * time.Minute,
			MaxIdleConnsPerHost:   8,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (r *UpstreamRepositoryImpl) Send(ctx context.Context, baseURL, path, key string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return r.client.Do(req)
}
