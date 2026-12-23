package webclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.webclaw.io"
	defaultTimeout = 30 * time.Second

	// maxErrBodyLen caps how many bytes of a raw, unparseable upstream
	// response body are copied into an APIError message.
	maxErrBodyLen           = 512
	maxResponseBodyLen      = 64 << 20
	maxErrorResponseBodyLen = 64 << 10
	maxGETRetries           = 2
)

func pathSegment(value string) string { return url.PathEscape(value) }

// truncate returns s shortened to at most max bytes, appending an ellipsis
// marker when content was dropped.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "… (truncated)"
}

// Client communicates with the webclaw API.
type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the default API base URL. The API key is sent as a
// Bearer token to this URL, so use https for anything but a local server.
func WithBaseURL(url string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(url, "/")
	}
}

// WithTimeout sets the HTTP client timeout on a copy of the client set so
// far, so an http.Client passed to WithHTTPClient is never modified. Pass it
// after WithHTTPClient, which replaces the client.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		hc := *c.http
		hc.Timeout = d
		c.http = &hc
	}
}

// WithHTTPClient replaces the default HTTP client entirely. A nil argument is
// ignored so the client always keeps a usable (non-nil) http.Client.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc == nil {
			return
		}
		c.http = hc
	}
}

// NewClient creates a webclaw API client.
// The apiKey is sent as a Bearer token on every request.
func NewClient(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:  apiKey,
		baseURL: defaultBaseURL,
		http:    &http.Client{Timeout: defaultTimeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// do executes an HTTP request, decoding the JSON response into dst.
// It handles auth headers and API error responses.
func validateBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("webclaw: invalid base URL %q", raw)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(parsed.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil
		}
		return fmt.Errorf("webclaw: base URL must use https (got %q)", raw)
	default:
		return fmt.Errorf("webclaw: unsupported base URL scheme %q", parsed.Scheme)
	}
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any) error {
	if err := validateBaseURL(c.baseURL); err != nil {
		return err
	}
	var bodyBytes []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("webclaw: marshal request: %w", err)
		}
		bodyBytes = b
	}

	for attempt := 0; ; attempt++ {
		var reqBody io.Reader
		if bodyBytes != nil {
			reqBody = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
		if err != nil {
			return fmt.Errorf("webclaw: build request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.http.Do(req)
		if err != nil {
			// Cancellation must have the same result before and during dispatch.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if method == http.MethodGet && attempt < maxGETRetries && ctx.Err() == nil {
				if err := waitForRetry(ctx, retryDelay(attempt, "")); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("webclaw: request failed: %w", err)
		}

		if method == http.MethodGet && attempt < maxGETRetries &&
			(resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if err := waitForRetry(ctx, retryDelay(attempt, resp.Header.Get("Retry-After"))); err != nil {
				return err
			}
			continue
		}

		return decodeResponse(resp, dst)
	}
}

func retryDelay(attempt int, retryAfter string) time.Duration {
	if seconds, err := strconv.ParseUint(strings.TrimSpace(retryAfter), 10, 64); err == nil {
		// Clamp the untrusted header before converting it to time.Duration.
		// Converting a very large second count first can overflow to a negative
		// duration and accidentally turn a requested delay into an immediate retry.
		if seconds > 5 {
			return 5 * time.Second
		}
		return time.Duration(seconds) * time.Second
	}
	return time.Duration(1<<attempt) * 100 * time.Millisecond
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func readBodyWithLimit(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response body exceeds %d bytes", limit)
	}
	return body, nil
}

func decodeResponse(resp *http.Response, dst any) error {
	defer resp.Body.Close()
	limit := int64(maxResponseBodyLen)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		limit = maxErrorResponseBodyLen
	}
	respBody, err := readBodyWithLimit(resp.Body, limit)
	if err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &APIError{StatusCode: resp.StatusCode, Message: err.Error(), RequestID: resp.Header.Get("X-Request-Id")}
		}
		return fmt.Errorf("webclaw: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{StatusCode: resp.StatusCode, RequestID: resp.Header.Get("X-Request-Id")}
		var errResp struct {
			Message   string `json:"message"`
			Error     string `json:"error"`
			RequestID string `json:"request_id"`
		}
		decoded := json.Unmarshal(respBody, &errResp) == nil
		if apiErr.RequestID == "" && decoded {
			apiErr.RequestID = errResp.RequestID
		}
		if decoded && (errResp.Message != "" || errResp.Error != "") {
			if errResp.Message != "" {
				apiErr.Message = errResp.Message
			} else {
				apiErr.Message = errResp.Error
			}
		} else if len(respBody) > 0 {
			apiErr.Message = truncate(string(respBody), maxErrBodyLen)
		} else {
			apiErr.Message = http.StatusText(resp.StatusCode)
		}
		return apiErr
	}

	if dst != nil {
		if err := json.Unmarshal(respBody, dst); err != nil {
			return fmt.Errorf("webclaw: decode response: %w", err)
		}
	}
	return nil
}
