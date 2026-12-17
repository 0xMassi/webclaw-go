package webclaw

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestClientDoesNotExposeRetiredMethods(t *testing.T) {
	clientType := reflect.TypeOf((*Client)(nil))
	for _, name := range []string{
		"Lead", "LeadBatch", "GetLeadBatch", "WaitForLeadBatch",
		"ListExtractors", "ScrapeVertical",
	} {
		if _, exists := clientType.MethodByName(name); exists {
			t.Errorf("retired method %s is still exposed", name)
		}
	}
}

func TestScrapeUnifiedFormatsAndBatchURLs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/scrape" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, isBatch := body["urls"]; isBatch {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"url": "https://example.com", "markdown": "hi"},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"url":       "https://example.com",
			"markdown":  "# Example",
			"summary":   "Short summary.",
			"brand":     map[string]any{"name": "Example"},
			"endpoints": map[string]any{"endpoint_count": 1, "bundles_scanned": 0, "endpoints": []any{}, "hosts": []string{}},
		})
	}))
	defer srv.Close()

	client := NewClient("wc_test", WithBaseURL(srv.URL))
	resp, err := client.Scrape(context.Background(), &ScrapeRequest{
		URL:               "https://example.com",
		Formats:           []Format{FormatMarkdown, FormatBrand, FormatSummary, FormatEndpoints},
		MaxSentences:      2,
		IncludeThirdParty: true,
	})
	if err != nil {
		t.Fatalf("Scrape failed: %v", err)
	}
	if resp.Summary != "Short summary." || resp.Endpoints == nil || resp.Endpoints.EndpointCount != 1 {
		t.Fatalf("unexpected unified scrape response: %+v", resp)
	}

	batchResp, err := client.Scrape(context.Background(), &ScrapeRequest{
		URLs:        []string{"https://example.com"},
		Formats:     []Format{FormatMarkdown},
		Concurrency: 3,
	})
	if err != nil {
		t.Fatalf("Scrape batch urls failed: %v", err)
	}
	if len(batchResp.Results) != 1 || batchResp.Results[0].URL != "https://example.com" {
		t.Fatalf("unexpected batch scrape response: %+v", batchResp)
	}
}
