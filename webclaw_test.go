package webclaw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestServer returns an httptest.Server and a Client pointed at it.
func newTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Client) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := NewClient("test-key", WithBaseURL(srv.URL))
	return srv, client
}

// assertAuth checks that the request carries the expected Bearer token.
func assertAuth(t *testing.T, r *http.Request) {
	t.Helper()
	want := "Bearer test-key"
	if got := r.Header.Get("Authorization"); got != want {
		t.Errorf("auth header = %q, want %q", got, want)
	}
}

// --- Client construction ---

func TestNewClient_Defaults(t *testing.T) {
	c := NewClient("key123")
	if c.baseURL != defaultBaseURL {
		t.Errorf("baseURL = %q, want %q", c.baseURL, defaultBaseURL)
	}
	if c.http.Timeout != defaultTimeout {
		t.Errorf("timeout = %v, want %v", c.http.Timeout, defaultTimeout)
	}
	if c.apiKey != "key123" {
		t.Errorf("apiKey = %q, want %q", c.apiKey, "key123")
	}
}

func TestNewClient_WithOptions(t *testing.T) {
	c := NewClient("key", WithBaseURL("https://custom.io/"), WithTimeout(10*time.Second))
	if c.baseURL != "https://custom.io" {
		t.Errorf("baseURL = %q, want trailing slash stripped", c.baseURL)
	}
	if c.http.Timeout != 10*time.Second {
		t.Errorf("timeout = %v, want 10s", c.http.Timeout)
	}
}

// --- Scrape ---

func TestScrape_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.URL.Path != "/v1/scrape" || r.Method != "POST" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}

		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		want := map[string]any{
			"url":     "https://example.com",
			"formats": []any{"markdown", "text"},
		}
		if !reflect.DeepEqual(req, want) {
			t.Errorf("request body = %#v, want %#v", req, want)
		}

		fmt.Fprint(w, `{"url":"https://example.com","markdown":"# Hello","text":"Hello","cache":{"status":"miss"}}`)
	})

	resp, err := client.Scrape(context.Background(), &ScrapeRequest{
		URL:     "https://example.com",
		Formats: []Format{FormatMarkdown, FormatText},
	})
	if err != nil {
		t.Fatalf("Scrape: %v", err)
	}
	if resp.Markdown != "# Hello" {
		t.Errorf("Markdown = %q", resp.Markdown)
	}
	if resp.Cache.Status != CacheMiss {
		t.Errorf("Cache.Status = %q", resp.Cache.Status)
	}
}

func TestScrape_WithSelectors(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.URL.Path != "/v1/scrape" || r.Method != "POST" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		want := map[string]any{
			"url":               "https://example.com",
			"include_selectors": []any{"main"},
			"exclude_selectors": []any{"nav"},
			"only_main_content": true,
			"no_cache":          true,
		}
		if !reflect.DeepEqual(req, want) {
			t.Errorf("request body = %#v, want %#v", req, want)
		}

		fmt.Fprint(w, `{"url":"https://example.com","cache":{"status":"bypass"}}`)
	})

	resp, err := client.Scrape(context.Background(), &ScrapeRequest{
		URL:              "https://example.com",
		IncludeSelectors: []string{"main"},
		ExcludeSelectors: []string{"nav"},
		OnlyMainContent:  true,
		NoCache:          true,
	})
	if err != nil {
		t.Fatalf("Scrape: %v", err)
	}
	if resp.Cache.Status != CacheBypass {
		t.Errorf("Cache.Status = %q, want bypass", resp.Cache.Status)
	}
}

// --- Crawl ---

func TestCrawl_StartAndPoll(t *testing.T) {
	var pollCount atomic.Int32

	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)

		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/crawl":
			json.NewEncoder(w).Encode(CrawlStartResponse{ID: "job-123", Status: CrawlStatusRunning})

		case r.Method == "GET" && r.URL.Path == "/v1/crawl/job-123":
			n := pollCount.Add(1)
			if n < 3 {
				json.NewEncoder(w).Encode(CrawlStatusResponse{
					ID: "job-123", Status: CrawlStatusRunning,
					Total: 5, Completed: int(n),
				})
			} else {
				json.NewEncoder(w).Encode(CrawlStatusResponse{
					ID: "job-123", Status: CrawlStatusCompleted,
					Total: 5, Completed: 5,
					Pages: []CrawlPage{
						{URL: "https://example.com", Markdown: "# Home"},
						{URL: "https://example.com/about", Markdown: "# About"},
					},
				})
			}

		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})

	start, err := client.Crawl(context.Background(), &CrawlRequest{
		URL:      "https://example.com",
		MaxDepth: 2,
		MaxPages: 50,
	})
	if err != nil {
		t.Fatalf("Crawl: %v", err)
	}
	if start.ID != "job-123" {
		t.Errorf("ID = %q", start.ID)
	}

	result, err := client.WaitForCompletion(context.Background(), start.ID, &CrawlPollOptions{
		Interval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("WaitForCompletion: %v", err)
	}
	if result.Status != CrawlStatusCompleted {
		t.Errorf("Status = %q", result.Status)
	}
	if len(result.Pages) != 2 {
		t.Errorf("Pages count = %d", len(result.Pages))
	}
}

func TestWaitForCompletion_ContextCancelled(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		// Always return running -- we'll cancel the context.
		json.NewEncoder(w).Encode(CrawlStatusResponse{ID: "job-1", Status: CrawlStatusRunning})
	})

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, err := client.WaitForCompletion(ctx, "job-1", &CrawlPollOptions{
		Interval: 30 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected context error")
	}
	if err != context.DeadlineExceeded {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestWaitForCompletion_NilOptions(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(CrawlStatusResponse{
			ID: "job-nil", Status: CrawlStatusCompleted,
			Total: 1, Completed: 1,
		})
	})

	result, err := client.WaitForCompletion(context.Background(), "job-nil", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Status != CrawlStatusCompleted {
		t.Errorf("Status = %q, want completed", result.Status)
	}
}

func TestWaitForCompletion_WithTimeout(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(CrawlStatusResponse{ID: "job-slow", Status: CrawlStatusRunning})
	})

	_, err := client.WaitForCompletion(context.Background(), "job-slow", &CrawlPollOptions{
		Interval: 30 * time.Millisecond,
		Timeout:  100 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if err != context.DeadlineExceeded {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestWaitForCompletion_FailedJob(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(CrawlStatusResponse{
			ID: "job-fail", Status: CrawlStatusFailed,
			Total: 3, Completed: 1, Errors: 2,
		})
	})

	result, err := client.WaitForCompletion(context.Background(), "job-fail", &CrawlPollOptions{
		Interval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Status != CrawlStatusFailed {
		t.Errorf("Status = %q, want failed", result.Status)
	}
	if result.Errors != 2 {
		t.Errorf("Errors = %d, want 2", result.Errors)
	}
}

func TestGetCrawl_NotFound(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"message": "crawl not found"})
	})

	_, err := client.GetCrawl(context.Background(), "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsNotFound(err) {
		t.Errorf("expected not found, got: %v", err)
	}
}

// --- Map ---

func TestMap_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.URL.Path != "/v1/map" {
			t.Errorf("path = %q", r.URL.Path)
		}
		json.NewEncoder(w).Encode(MapResponse{
			URLs:  []string{"https://example.com", "https://example.com/about"},
			Count: 2,
		})
	})

	resp, err := client.Map(context.Background(), &MapRequest{URL: "https://example.com"})
	if err != nil {
		t.Fatalf("Map: %v", err)
	}
	if resp.Count != 2 {
		t.Errorf("Count = %d", resp.Count)
	}
	if len(resp.URLs) != 2 {
		t.Errorf("URLs = %v", resp.URLs)
	}
}

// --- Endpoints ---

func TestEndpoints_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.URL.Path != "/v1/endpoints" || r.Method != "POST" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}

		var req EndpointsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if req.URL != "https://example.com" {
			t.Errorf("req.URL = %q", req.URL)
		}

		json.NewEncoder(w).Encode(EndpointsResponse{
			URL:            "https://example.com",
			BundlesScanned: 4,
			EndpointCount:  3,
			Endpoints: []DiscoveredEndpoint{
				{Value: "/api/users", Kind: EndpointKindRelativePath, FirstParty: true, Source: "inline"},
				{Value: "https://api.example.com/v2", Kind: EndpointKindAbsoluteURL, FirstParty: true, Source: "app.js"},
				{Value: "wss://live.example.com/socket", Kind: EndpointKindWebSocket, FirstParty: false, Source: "app.js"},
			},
			Hosts:     []string{"api.example.com", "live.example.com"},
			Truncated: false,
		})
	})

	resp, err := client.Endpoints(context.Background(), &EndpointsRequest{
		URL: "https://example.com",
	})
	if err != nil {
		t.Fatalf("Endpoints: %v", err)
	}
	if resp.BundlesScanned != 4 {
		t.Errorf("BundlesScanned = %d", resp.BundlesScanned)
	}
	if resp.EndpointCount != 3 || len(resp.Endpoints) != 3 {
		t.Errorf("EndpointCount = %d, len(Endpoints) = %d", resp.EndpointCount, len(resp.Endpoints))
	}
	if resp.Endpoints[0].Kind != EndpointKindRelativePath {
		t.Errorf("Endpoints[0].Kind = %q", resp.Endpoints[0].Kind)
	}
	if resp.Endpoints[2].Kind != EndpointKindWebSocket || resp.Endpoints[2].FirstParty {
		t.Errorf("Endpoints[2] = %+v", resp.Endpoints[2])
	}
	if len(resp.Hosts) != 2 {
		t.Errorf("Hosts = %v", resp.Hosts)
	}
}

func TestEndpoints_Params(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		var req EndpointsRequest
		json.NewDecoder(r.Body).Decode(&req)

		if !req.IncludeThirdParty {
			t.Error("IncludeThirdParty should be true")
		}
		if req.MaxBundles != 20 {
			t.Errorf("MaxBundles = %d, want 20", req.MaxBundles)
		}

		json.NewEncoder(w).Encode(EndpointsResponse{
			URL:           req.URL,
			EndpointCount: 0,
			Endpoints:     []DiscoveredEndpoint{},
			Truncated:     true,
		})
	})

	resp, err := client.Endpoints(context.Background(), &EndpointsRequest{
		URL:               "https://example.com",
		IncludeThirdParty: true,
		MaxBundles:        20,
	})
	if err != nil {
		t.Fatalf("Endpoints: %v", err)
	}
	if !resp.Truncated {
		t.Error("Truncated should be true")
	}
}

func TestEndpoints_BadRequest(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": "url is required"})
	})

	_, err := client.Endpoints(context.Background(), &EndpointsRequest{URL: ""})
	if err == nil {
		t.Fatal("expected error")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.StatusCode != 400 {
		t.Errorf("StatusCode = %d, want 400", apiErr.StatusCode)
	}
	if apiErr.Message != "url is required" {
		t.Errorf("Message = %q, want 'url is required'", apiErr.Message)
	}
}

// --- Batch ---

func TestBatch_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		var req BatchRequest
		json.NewDecoder(r.Body).Decode(&req)

		if len(req.URLs) != 2 {
			t.Errorf("URLs = %v", req.URLs)
		}
		if req.Concurrency != 3 {
			t.Errorf("Concurrency = %d", req.Concurrency)
		}

		json.NewEncoder(w).Encode(BatchResponse{
			Results: []BatchResult{
				{URL: req.URLs[0], Markdown: "# Page 1"},
				{URL: req.URLs[1], Error: "timeout"},
			},
		})
	})

	resp, err := client.Batch(context.Background(), &BatchRequest{
		URLs:        []string{"https://a.com", "https://b.com"},
		Formats:     []Format{FormatMarkdown},
		Concurrency: 3,
	})
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("Results = %d", len(resp.Results))
	}
	if resp.Results[0].Markdown != "# Page 1" {
		t.Errorf("result[0].Markdown = %q", resp.Results[0].Markdown)
	}
	if resp.Results[1].Error != "timeout" {
		t.Errorf("result[1].Error = %q", resp.Results[1].Error)
	}
}

// --- Extract ---

func TestExtract_WithPrompt(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		var req ExtractRequest
		json.NewDecoder(r.Body).Decode(&req)

		if req.Prompt != "get the title" {
			t.Errorf("Prompt = %q", req.Prompt)
		}

		json.NewEncoder(w).Encode(ExtractResponse{
			Data: json.RawMessage(`{"title":"Example"}`),
		})
	})

	resp, err := client.Extract(context.Background(), &ExtractRequest{
		URL:    "https://example.com",
		Prompt: "get the title",
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	var data struct{ Title string }
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if data.Title != "Example" {
		t.Errorf("Title = %q", data.Title)
	}
}

func TestExtract_WithSchema(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"price":{"type":"number"}}}`)

	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req ExtractRequest
		json.NewDecoder(r.Body).Decode(&req)

		if req.Schema == nil {
			t.Error("Schema should not be nil")
		}

		json.NewEncoder(w).Encode(ExtractResponse{
			Data: json.RawMessage(`{"price":29.99}`),
		})
	})

	resp, err := client.Extract(context.Background(), &ExtractRequest{
		URL:    "https://shop.com",
		Schema: schema,
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}

	var data struct{ Price float64 }
	json.Unmarshal(resp.Data, &data)
	if data.Price != 29.99 {
		t.Errorf("Price = %f", data.Price)
	}
}

// --- Summarize ---

func TestSummarize_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		var req SummarizeRequest
		json.NewDecoder(r.Body).Decode(&req)

		if req.MaxSentences != 3 {
			t.Errorf("MaxSentences = %d", req.MaxSentences)
		}

		json.NewEncoder(w).Encode(SummarizeResponse{
			Summary: "This is a summary.",
		})
	})

	resp, err := client.Summarize(context.Background(), &SummarizeRequest{
		URL:          "https://example.com",
		MaxSentences: 3,
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if resp.Summary != "This is a summary." {
		t.Errorf("Summary = %q", resp.Summary)
	}
}

func TestDiff_CapturedResponse(t *testing.T) {
	response, err := os.ReadFile("testdata/diff-changed.json")
	if err != nil {
		t.Fatal(err)
	}
	previousJSON, err := os.ReadFile("testdata/diff-previous.json")
	if err != nil {
		t.Fatal(err)
	}
	var previous map[string]interface{}
	if err := json.Unmarshal(previousJSON, &previous); err != nil {
		t.Fatal(err)
	}
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.Method != "POST" || r.URL.Path != "/v1/diff" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if !reflect.DeepEqual(body, map[string]interface{}{"url": "https://example.com", "previous": previous}) {
			t.Errorf("unexpected request: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(response)
	})
	result, err := client.Diff(context.Background(), &DiffRequest{URL: "https://example.com", Previous: previous})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "Changed" || result.TextDiff == nil || !strings.Contains(*result.TextDiff, "-# Previous fixture") || result.WordCountDelta != 13 {
		t.Fatalf("lost diff content: %+v", result)
	}
	if len(result.LinksAdded) != 1 || result.LinksAdded[0].Href != "https://iana.org/domains/example" || len(result.LinksRemoved) != 0 {
		t.Errorf("lost links: %+v", result)
	}
	if len(result.MetadataChanges) != 1 || result.MetadataChanges[0].Old == nil || *result.MetadataChanges[0].Old != "Previous fixture" || result.MetadataChanges[0].New == nil || *result.MetadataChanges[0].New != "Example Domain" {
		t.Errorf("lost metadata: %+v", result)
	}
}

// --- Brand ---

func TestBrand_Success(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"Acme","logo_url":"https://acme.com/logo.png","colors":[{"hex":"#ffffff","usage":"Background","count":2}]}`)
	})

	resp, err := client.Brand(context.Background(), &BrandRequest{URL: "https://acme.com"})
	if err != nil {
		t.Fatalf("Brand: %v", err)
	}

	var brand struct {
		Name   string `json:"name"`
		Logo   string `json:"logo_url"`
		Colors []struct {
			Hex   string `json:"hex"`
			Usage string `json:"usage"`
			Count int    `json:"count"`
		} `json:"colors"`
	}
	if err := resp.Decode(&brand); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if brand.Name != "Acme" {
		t.Errorf("Name = %q", brand.Name)
	}
	if len(brand.Colors) != 1 || brand.Colors[0].Hex != "#ffffff" || brand.Colors[0].Usage != "Background" || brand.Colors[0].Count != 2 {
		t.Errorf("Colors = %v", brand.Colors)
	}
}

// --- Search ---

func TestSearch_WithFilters(t *testing.T) {
	scrape := false
	autocorrect := false

	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/search" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}

		var req SearchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if req.Query != "reddit pain points" || req.NumResults != 10 {
			t.Errorf("query/count = %q/%d", req.Query, req.NumResults)
		}
		if req.Scrape == nil || *req.Scrape {
			t.Errorf("Scrape = %v, want explicit false", req.Scrape)
		}
		if req.Autocorrect == nil || *req.Autocorrect {
			t.Errorf("Autocorrect = %v, want explicit false", req.Autocorrect)
		}
		if len(req.IncludeDomains) != 1 || req.IncludeDomains[0] != "reddit.com" {
			t.Errorf("IncludeDomains = %v", req.IncludeDomains)
		}
		if len(req.ExcludeDomains) != 1 || req.ExcludeDomains[0] != "example.com" {
			t.Errorf("ExcludeDomains = %v", req.ExcludeDomains)
		}
		if len(req.IncludeURLPrefixes) != 1 || req.IncludeURLPrefixes[0] != "https://www.reddit.com/r/golang/comments/" {
			t.Errorf("IncludeURLPrefixes = %v", req.IncludeURLPrefixes)
		}
		if req.Freshness != SearchFreshnessMonth || req.Page != 2 {
			t.Errorf("Freshness/Page = %q/%d", req.Freshness, req.Page)
		}
		if req.Location != "Austin, Texas, United States" || !req.NoCache || req.MaxCacheAge != 300 {
			t.Errorf("location/cache fields = %q/%t/%d", req.Location, req.NoCache, req.MaxCacheAge)
		}

		json.NewEncoder(w).Encode(SearchResponse{
			Query: "reddit pain points",
			Results: []SearchResult{{
				Title: "Post", URL: "https://www.reddit.com/r/golang/comments/abc/post/", Position: 1,
			}},
			Scrape: false,
			AppliedFilters: &SearchAppliedFilters{
				IncludeDomains:     []string{"reddit.com"},
				ExcludeDomains:     []string{"example.com"},
				IncludeURLPrefixes: []string{"https://www.reddit.com/r/golang/comments/"},
				Freshness:          SearchFreshnessMonth,
				Location:           "Austin, Texas, United States",
				Autocorrect:        &autocorrect,
			},
			FilteredOutCount: 4,
			Page:             2,
		})
	})

	resp, err := client.Search(context.Background(), &SearchRequest{
		Query:              "reddit pain points",
		NumResults:         10,
		Scrape:             &scrape,
		Formats:            []Format{FormatMarkdown},
		Country:            "us",
		Lang:               "en",
		IncludeDomains:     []string{"reddit.com"},
		ExcludeDomains:     []string{"example.com"},
		IncludeURLPrefixes: []string{"https://www.reddit.com/r/golang/comments/"},
		Freshness:          SearchFreshnessMonth,
		Page:               2,
		Location:           "Austin, Texas, United States",
		Autocorrect:        &autocorrect,
		NoCache:            true,
		MaxCacheAge:        300,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Position != 1 {
		t.Fatalf("Results = %+v", resp.Results)
	}
	if resp.AppliedFilters == nil || resp.AppliedFilters.Freshness != SearchFreshnessMonth {
		t.Fatalf("AppliedFilters = %+v", resp.AppliedFilters)
	}
	if resp.FilteredOutCount != 4 || resp.Page != 2 {
		t.Errorf("filtered/page = %d/%d", resp.FilteredOutCount, resp.Page)
	}
}

func TestSearch_PublishedBounds(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req SearchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if req.PublishedAfter != "2026-07-01" || req.PublishedBefore != "2026-07-31" {
			t.Errorf("publication bounds = %q/%q", req.PublishedAfter, req.PublishedBefore)
		}
		json.NewEncoder(w).Encode(SearchResponse{Query: req.Query, Results: []SearchResult{}})
	})

	_, err := client.Search(context.Background(), &SearchRequest{
		Query:           "q",
		PublishedAfter:  "2026-07-01",
		PublishedBefore: "2026-07-31",
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
}

// --- Error handling ---

func TestAPIError_401(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"message": "invalid api key"})
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	if err == nil {
		t.Fatal("expected error")
	}

	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.StatusCode != 401 {
		t.Errorf("StatusCode = %d", apiErr.StatusCode)
	}
	if apiErr.Message != "invalid api key" {
		t.Errorf("Message = %q", apiErr.Message)
	}
	if !IsAuthError(err) {
		t.Error("IsAuthError should be true")
	}
	if IsRateLimited(err) {
		t.Error("IsRateLimited should be false")
	}
}

func TestAPIError_429(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		json.NewEncoder(w).Encode(map[string]string{"message": "rate limited"})
	})

	_, err := client.Map(context.Background(), &MapRequest{URL: "https://x.com"})
	if !IsRateLimited(err) {
		t.Errorf("expected rate limit error, got: %v", err)
	}
}

func TestAPIError_402(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(402)
		json.NewEncoder(w).Encode(map[string]string{"error": "out of credits"})
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	if !IsPaymentRequired(err) {
		t.Errorf("expected payment required error, got: %v", err)
	}
	if IsPaymentRequired(fmt.Errorf("wrapped: %w", &APIError{StatusCode: 403})) {
		t.Error("IsPaymentRequired should be false for 403")
	}
}

func TestAPIError_500_NoBody(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	// Should fall back to http.StatusText when body is empty/not JSON.
	if apiErr.Message != "Internal Server Error" {
		t.Errorf("Message = %q", apiErr.Message)
	}
}

func TestAPIError_ErrorFieldFallback(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": "bad request body"})
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	apiErr := err.(*APIError)
	if apiErr.Message != "bad request body" {
		t.Errorf("Message = %q, want 'bad request body'", apiErr.Message)
	}
}

func TestAPIError_String(t *testing.T) {
	e := &APIError{StatusCode: 403, Message: "forbidden"}
	want := "webclaw: HTTP 403 — forbidden"
	if got := e.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// --- Helper function tests ---

func TestIsHelpers_NonAPIError(t *testing.T) {
	err := fmt.Errorf("not an api error")
	if IsAuthError(err) {
		t.Error("IsAuthError should return false for non-APIError")
	}
	if IsRateLimited(err) {
		t.Error("IsRateLimited should return false for non-APIError")
	}
	if IsNotFound(err) {
		t.Error("IsNotFound should return false for non-APIError")
	}
}

func TestIsHelpers_WrappedAPIError(t *testing.T) {
	wrapped := fmt.Errorf("call failed: %w", &APIError{StatusCode: 401})
	if !IsAuthError(wrapped) {
		t.Error("IsAuthError should unwrap and match a wrapped *APIError")
	}
	if IsNotFound(wrapped) {
		t.Error("IsNotFound should not match a wrapped 401")
	}
}

func TestAPIError_RawBodyTruncated(t *testing.T) {
	// Non-JSON body longer than the cap must not be copied verbatim.
	huge := strings.Repeat("A", 5000)
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		w.Write([]byte(huge))
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if len(apiErr.Message) > maxErrBodyLen+len("… (truncated)") {
		t.Errorf("Message length = %d, expected capped near %d", len(apiErr.Message), maxErrBodyLen)
	}
	if !strings.HasSuffix(apiErr.Message, "(truncated)") {
		t.Errorf("expected truncation marker, got tail %q", apiErr.Message[len(apiErr.Message)-20:])
	}
}

// --- Context cancellation ---

func TestScrape_ContextErrorDuringActiveRequest(t *testing.T) {
	tests := []struct {
		name       string
		newContext func() (context.Context, context.CancelFunc)
		cancelNow  bool
		want       error
	}{
		{
			name: "cancelled",
			newContext: func() (context.Context, context.CancelFunc) {
				return context.WithCancel(context.Background())
			},
			cancelNow: true,
			want:      context.Canceled,
		},
		{
			name: "deadline exceeded",
			newContext: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), time.Second)
			},
			want: context.DeadlineExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
			})

			ctx, cancel := tt.newContext()
			defer cancel()
			errCh := make(chan error, 1)
			go func() {
				_, err := client.Scrape(ctx, &ScrapeRequest{URL: "https://example.com"})
				errCh <- err
			}()

			defer close(release)
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request did not reach the server")
			}
			if tt.cancelNow {
				cancel()
			}
			var err error
			select {
			case err = <-errCh:
			case <-time.After(5 * time.Second):
				t.Fatal("request did not stop after context cancellation")
			}
			if err != tt.want {
				t.Fatalf("err = %v, want exact %v", err, tt.want)
			}
		})
	}
}

// --- WithHTTPClient ---

func TestWithHTTPClient(t *testing.T) {
	custom := &http.Client{Timeout: 99 * time.Second}
	c := NewClient("k", WithHTTPClient(custom))
	if c.http != custom {
		t.Error("expected custom HTTP client to be used")
	}
}

func TestReadBodyWithLimit(t *testing.T) {
	body, err := readBodyWithLimit(strings.NewReader("1234"), 4)
	if err != nil || string(body) != "1234" {
		t.Fatalf("bounded read = %q, %v", body, err)
	}
	if _, err := readBodyWithLimit(strings.NewReader("12345"), 4); err == nil {
		t.Fatal("expected oversized response body to fail")
	}
}

func TestRetryDelayClampsBeforeDurationConversion(t *testing.T) {
	if got := retryDelay(0, "10000000000"); got != 5*time.Second {
		t.Fatalf("oversized Retry-After delay = %s, want 5s", got)
	}
}

func TestGetRetriesTransientFailureAndEscapesID(t *testing.T) {
	var calls atomic.Int32
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.EscapedPath(); got != "/v1/crawl/job%2Fwith%20space" {
			t.Errorf("escaped path = %q", got)
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(CrawlStatusResponse{
			ID: "job/with space", Status: CrawlStatusCompleted,
		})
	})

	resp, err := client.GetCrawl(context.Background(), "job/with space")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != CrawlStatusCompleted || calls.Load() != 2 {
		t.Fatalf("response = %#v, calls = %d", resp, calls.Load())
	}
}

// --- BrandResponse.Decode edge case ---

func TestBrandResponse_Decode_NilData(t *testing.T) {
	resp := &BrandResponse{Data: nil}
	var dst struct{}
	if err := resp.Decode(&dst); err == nil {
		t.Error("expected error for nil data")
	}
}

// --- Example functions for godoc ---

func ExampleClient_Scrape() {
	client := NewClient("your-api-key")
	resp, err := client.Scrape(context.Background(), &ScrapeRequest{
		URL:     "https://example.com",
		Formats: []Format{FormatMarkdown},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(resp.Markdown)
}

func ExampleClient_Crawl() {
	client := NewClient("your-api-key")
	start, err := client.Crawl(context.Background(), &CrawlRequest{
		URL:      "https://example.com",
		MaxDepth: 2,
		MaxPages: 10,
	})
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.WaitForCompletion(context.Background(), start.ID, &CrawlPollOptions{
		Interval: 2 * time.Second,
		Timeout:  5 * time.Minute,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Crawled %d pages\n", result.Completed)
}

func ExampleClient_Endpoints() {
	client := NewClient("your-api-key")
	resp, err := client.Endpoints(context.Background(), &EndpointsRequest{
		URL:               "https://example.com",
		IncludeThirdParty: false,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, ep := range resp.Endpoints {
		fmt.Printf("%s (%s)\n", ep.Value, ep.Kind)
	}
}

func ExampleClient_Search() {
	client := NewClient("your-api-key")
	resp, err := client.Search(context.Background(), &SearchRequest{
		Query:      "golang web scraping",
		NumResults: 5,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range resp.Results {
		fmt.Printf("%d. %s - %s\n", r.Position, r.Title, r.URL)
	}
}

func TestScrapeJSONExtraction(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"url":"https://example.com","metadata":{},"extraction":{"content":{"markdown":"# Example"}},"cache":{"status":"bypass"}}`))
	})
	result, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://example.com", Formats: []Format{FormatJSON}})
	if err != nil {
		t.Fatal(err)
	}
	var extraction map[string]any
	if err := json.Unmarshal(result.Extraction, &extraction); err != nil {
		t.Fatal(err)
	}
	if extraction["content"].(map[string]any)["markdown"] != "# Example" {
		t.Fatalf("missing extraction: %s", result.Extraction)
	}
}

func TestScrape_MixedExtraction(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req["extract"].(map[string]any)["prompt"] != "Use the page heading" {
			t.Error("missing extract options")
		}
		fmt.Fprint(w, `{"url":"https://example.com","markdown":"# Example","extract":{"title":"Example"}}`)
	})
	resp, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://example.com", Formats: []Format{FormatMarkdown, Format("extract")}, Extract: &ExtractOptions{Prompt: "Use the page heading"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Markdown != "# Example" || resp.Extract.(map[string]any)["title"] != "Example" {
		t.Errorf("mixed output lost: %#v", resp)
	}
}

func TestMapCursorAndScrapeOptions(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		switch r.URL.Path {
		case "/v1/map":
			if body["cursor"] != "page/2" || body["search"] != "docs" || body["limit"] != float64(1) {
				t.Errorf("map request: %v", body)
			}
			fmt.Fprint(w, `{"urls":["https://example.com/docs"],"count":1,"next_cursor":"page/3","total_indexed":4,"cached":true}`)
		case "/v1/scrape":
			if body["mobile"] != true || body["max_cache_age"] != float64(0) {
				t.Errorf("scrape request: %v", body)
			}
			fmt.Fprint(w, `{"url":"https://example.com","rawHtml":"<a>Docs</a>","attributes":[{"selector":"a","attribute":"href","values":["/docs"]}],"engine":{"engine":"http"},"mobile":true}`)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
		}
	})
	page, err := client.Map(context.Background(), &MapRequest{URL: "https://example.com", Search: "docs", Limit: 1, Cursor: "page/2"})
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor == nil || *page.NextCursor != "page/3" || page.TotalIndexed != 4 || !page.Cached {
		t.Fatalf("map data lost: %+v", page)
	}
	zero := uint64(0)
	scrape, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://example.com", Formats: []Format{FormatRawHTML, FormatAttributes}, Mobile: true, MaxCacheAge: &zero, AttributeSelectors: []AttributeSelector{{Selector: "a", Attribute: "href"}}})
	if err != nil {
		t.Fatal(err)
	}
	if scrape.RawHTML != "<a>Docs</a>" || len(scrape.Attributes) != 1 || string(scrape.Engine) != `{"engine":"http"}` {
		t.Fatalf("scrape data lost: %+v", scrape)
	}
}

func TestResearchEvidenceAndInterruptedCrawl(t *testing.T) {
	var polls atomic.Int32
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/crawl/") {
			polls.Add(1)
			fmt.Fprint(w, `{"id":"c1","status":"interrupted","pages":[]}`)
			return
		}
		fmt.Fprint(w, `{"id":"r1","status":"completed","report":"Saved","sources":[{"url":"https://example.com","title":"Example","words":12,"excerpt":"Example Domain","retrieved_at":"today","truncated":false,"content_sha256":"hash"}],"findings":[{"fact":"Example","source_url":"https://example.com","confidence":"high","evidence":[{"source_url":"https://example.com","quote":"Example Domain"}]}],"total_pages_analyzed":1,"created_at":"today"}`)
	})
	result, err := client.WaitForCompletion(context.Background(), "c1", &CrawlPollOptions{Interval: time.Millisecond, Timeout: 50 * time.Millisecond})
	if err != nil || result.Status != CrawlStatusInterrupted || polls.Load() != 1 {
		t.Fatalf("interrupted crawl did not terminate: %v", err)
	}
	report, err := client.GetResearchStatus(context.Background(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if report.Findings[0].Fact != "Example" || report.Findings[0].Evidence[0].Quote != "Example Domain" || report.Sources[0].ContentSHA256 != "hash" || report.TotalPagesAnalyzed != 1 {
		t.Fatalf("research data lost: %+v", report)
	}
}

func TestWatchContract(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/watch":
			fmt.Fprint(w, `{"watches":[{"id":"watch_1","url":"https://example.com","active":true,"last_checked_at":null}]}`)
		case "/v1/watch/watch_1":
			fmt.Fprint(w, `{"id":"watch_1","url":"https://example.com","active":true,"last_changed_at":null,"snapshots":[{"id":"snap_1","links_added":2,"links_removed":1}]}`)
		case "/v1/watch/watch_1/check":
			fmt.Fprint(w, `{"status":"checking"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	list, err := client.WatchList(context.Background(), 10, 0)
	if err != nil || len(list.Watches) != 1 || !list.Watches[0].Active {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	detail, err := client.WatchGet(context.Background(), list.Watches[0].ID)
	if err != nil || len(detail.Snapshots) != 1 || detail.Snapshots[0].LinksAdded != 2 || detail.LastChangedAt != "" {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	check, err := client.WatchCheck(context.Background(), detail.ID)
	if err != nil || check.Status != "checking" {
		t.Fatalf("check=%+v err=%v", check, err)
	}
}

func TestGetXMonitorRetainsSavedChecks(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertAuth(t, r)
		if r.URL.Path != "/v1/x/monitors/monitor-1" {
			t.Errorf("path = %q", r.URL.Path)
		}
		fmt.Fprint(w, `{"id":"monitor-1","checks":[{"id":"check-1","result":{"baseline":true}}]}`)
	})
	monitor, err := client.GetXMonitor(context.Background(), "monitor-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(monitor.Checks) != 1 || monitor.Checks[0]["id"] != "check-1" {
		t.Fatalf("saved checks were lost: %#v", monitor.Checks)
	}
}

func TestScrapeResponseDecodesActionResults(t *testing.T) {
	var resp ScrapeResponse
	body := `{"url":"https://example.com","actions_performed":[{"action":"click","success":true},{"action":"waitForSelector","success":false,"error":"timeout"}]}`
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := []ActionResult{{Action: "click", Success: true}, {Action: "waitForSelector", Success: false, Error: "timeout"}}
	if !reflect.DeepEqual(resp.ActionsPerformed, want) {
		t.Fatalf("ActionsPerformed = %+v, want %+v", resp.ActionsPerformed, want)
	}
}

func TestAPIError_RequestIDFromHeader(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "hdr-id")
		w.WriteHeader(500)
		json.NewEncoder(w).Encode(map[string]string{"error": "boom", "request_id": "body-id"})
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.RequestID != "hdr-id" {
		t.Errorf("RequestID = %q, want hdr-id", apiErr.RequestID)
	}
	if want := "webclaw: HTTP 500 — boom (request id: hdr-id)"; apiErr.Error() != want {
		t.Errorf("Error() = %q, want %q", apiErr.Error(), want)
	}
}

func TestAPIError_RequestIDFromBody(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"error": "gone", "request_id": "body-id"})
	})

	_, err := client.Scrape(context.Background(), &ScrapeRequest{URL: "https://x.com"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T", err)
	}
	if apiErr.RequestID != "body-id" {
		t.Errorf("RequestID = %q, want body-id", apiErr.RequestID)
	}
	if apiErr.Message != "gone" {
		t.Errorf("Message = %q", apiErr.Message)
	}
}

func TestAPIError_RequestIDAbsent(t *testing.T) {
	e := &APIError{StatusCode: 400, Message: "bad"}
	if want := "webclaw: HTTP 400 — bad"; e.Error() != want {
		t.Errorf("Error() = %q, want %q", e.Error(), want)
	}
}

type deadlineRecorder struct {
	body     string
	deadline time.Duration
}

func (d *deadlineRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	if dl, ok := r.Context().Deadline(); ok {
		d.deadline = time.Until(dl)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(d.body)), Request: r}, nil
}

func TestWaitForCompletion_DefaultsToFiveMinuteTimeout(t *testing.T) {
	rec := &deadlineRecorder{body: `{"id":"c","status":"completed"}`}
	client := NewClient("test-key", WithHTTPClient(&http.Client{Transport: rec}))
	if _, err := client.WaitForCompletion(context.Background(), "c", nil); err != nil {
		t.Fatal(err)
	}
	if rec.deadline <= 4*time.Minute || rec.deadline > 5*time.Minute {
		t.Fatalf("deadline = %v, want about 5m", rec.deadline)
	}
}

func TestResearchSendsWebhookAndReturnsSecret(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if got := strings.TrimSpace(string(body)); got != `{"query":"q","webhook_url":"https://hooks.example.com/r"}` {
			t.Errorf("body = %s", got)
		}
		fmt.Fprint(w, `{"id":"r9","status":"processing","webhook_secret":"whsec_x"}`)
	})
	job, err := client.Research(context.Background(), &ResearchRequest{Query: "q", WebhookURL: "https://hooks.example.com/r"})
	if err != nil || job.ID != "r9" || job.WebhookSecret != "whsec_x" {
		t.Fatalf("job = %+v, err = %v", job, err)
	}
}

func TestWaitForResearch_DefaultsToTwentyMinuteTimeout(t *testing.T) {
	rec := &deadlineRecorder{body: `{"id":"r","status":"completed"}`}
	client := NewClient("test-key", WithHTTPClient(&http.Client{Transport: rec}))
	if _, err := client.WaitForResearch(context.Background(), "r", &ResearchPollOptions{Interval: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if rec.deadline <= 19*time.Minute || rec.deadline > 20*time.Minute {
		t.Fatalf("deadline = %v, want about 20m", rec.deadline)
	}
}

func TestWatchList_OmitsNonPositiveLimit(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("limit") {
			t.Errorf("limit sent: %q", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"watches":[]}`)
	})
	if _, err := client.WatchList(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
}

func TestListXMonitors_OmitsNonPositiveLimit(t *testing.T) {
	_, client := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("limit") {
			t.Errorf("limit sent: %q", r.URL.RawQuery)
		}
		fmt.Fprint(w, `{"monitors":[]}`)
	})
	if _, err := client.ListXMonitors(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
}

func TestWithTimeout_DoesNotMutateCallerClient(t *testing.T) {
	hc := &http.Client{Timeout: time.Minute}
	c := NewClient("key", WithHTTPClient(hc), WithTimeout(5*time.Second))
	if hc.Timeout != time.Minute {
		t.Errorf("caller client timeout = %v, want 1m", hc.Timeout)
	}
	if c.http.Timeout != 5*time.Second {
		t.Errorf("client timeout = %v, want 5s", c.http.Timeout)
	}
}
