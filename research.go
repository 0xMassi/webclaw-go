package webclaw

import (
	"context"
	"fmt"
	"time"
)

// ResearchRequest configures an async research job.
type ResearchRequest struct {
	Query string `json:"query"`
	// Deprecated: research always runs in deep mode; this flag is ignored by the API.
	Deep          bool   `json:"deep,omitempty"`
	MaxSources    int    `json:"max_sources,omitempty"`
	MaxIterations int    `json:"max_iterations,omitempty"`
	Topic         string `json:"topic,omitempty"`
	// WebhookURL gets one signed POST when the job ends. Ports 80, 443, 8080
	// and 8443 are allowed.
	WebhookURL string `json:"webhook_url,omitempty"`
	// WebhookSecret signs the POST. Left empty, the API creates one and
	// returns it once in ResearchStartResponse.
	WebhookSecret string `json:"webhook_secret,omitempty"`
}

// ResearchStartResponse is returned when a research job is started.
type ResearchStartResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// WebhookSecret is set only when the job has a webhook. The API returns it
	// once; pass it to VerifyWebhookSignature.
	WebhookSecret string `json:"webhook_secret,omitempty"`
}

// ResearchSource represents a source found during research.
type ResearchSource struct {
	Words         int    `json:"words"`
	Excerpt       string `json:"excerpt"`
	RetrievedAt   string `json:"retrieved_at"`
	Truncated     bool   `json:"truncated"`
	ContentSHA256 string `json:"content_sha256"`
	URL           string `json:"url"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
}

// ResearchFinding represents a finding from research.
type ResearchEvidence struct {
	SourceURL string `json:"source_url"`
	Quote     string `json:"quote"`
}

type ResearchFinding struct {
	Fact       string             `json:"fact"`
	SourceURL  string             `json:"source_url"`
	Confidence string             `json:"confidence"`
	Evidence   []ResearchEvidence `json:"evidence,omitempty"`
	// Deprecated: older servers only; use Fact, SourceURL, Confidence and Evidence.
	Claim     string  `json:"claim"`
	Source    string  `json:"source"`
	Relevance float64 `json:"relevance"`
}

// ResearchResponse contains the full results of a completed research job.
type ResearchResponse struct {
	TotalPagesAnalyzed int               `json:"total_pages_analyzed"`
	CreatedAt          string            `json:"created_at"`
	Error              string            `json:"error,omitempty"`
	ID                 string            `json:"id"`
	Query              string            `json:"query"`
	Status             string            `json:"status"`
	Report             string            `json:"report,omitempty"`
	Sources            []ResearchSource  `json:"sources,omitempty"`
	Findings           []ResearchFinding `json:"findings,omitempty"`
	SourcesCount       int               `json:"sources_count,omitempty"`
	FindingsCount      int               `json:"findings_count,omitempty"`
	Iterations         int               `json:"iterations,omitempty"`
	ElapsedMs          int64             `json:"elapsed_ms,omitempty"`
	WebhookURL         string            `json:"webhook_url,omitempty"`
	// WebhookStatus is pending, delivered or failed.
	WebhookStatus string `json:"webhook_status,omitempty"`
	// Deprecated: research always runs in deep mode; this flag is ignored by the API.
	Deep bool `json:"deep,omitempty"`
}

// Research starts an async research job and returns the job ID.
func (c *Client) Research(ctx context.Context, req *ResearchRequest) (*ResearchStartResponse, error) {
	var resp ResearchStartResponse
	if err := c.do(ctx, "POST", "/v1/research", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetResearchStatus retrieves the status and results of a research job.
func (c *Client) GetResearchStatus(ctx context.Context, id string) (*ResearchResponse, error) {
	var resp ResearchResponse
	if err := c.do(ctx, "GET", fmt.Sprintf("/v1/research/%s", pathSegment(id)), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ResearchPollOptions configures polling behavior for WaitForResearch.
type ResearchPollOptions struct {
	Interval time.Duration
	Timeout  time.Duration
}

// WaitForResearch polls a research job until it reaches a terminal state
// (completed or failed) or the context is cancelled. Pass nil for defaults:
// 2s interval and a 20-minute timeout, matching the JS and Python SDKs.
// Set opts.Timeout to change the bound.
func (c *Client) WaitForResearch(ctx context.Context, id string, opts *ResearchPollOptions) (*ResearchResponse, error) {
	interval := 2 * time.Second
	timeout := 20 * time.Minute
	if opts != nil {
		if opts.Interval > 0 {
			interval = opts.Interval
		}
		if opts.Timeout > 0 {
			timeout = opts.Timeout
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		status, err := c.GetResearchStatus(ctx, id)
		if err != nil {
			return nil, err
		}
		if status.Status == "completed" || status.Status == "failed" {
			return status, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}
