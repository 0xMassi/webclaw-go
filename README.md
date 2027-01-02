<p align="center">
  <a href="https://webclaw.io">
    <img src=".github/banner.png" alt="webclaw" width="760" />
  </a>
</p>

<p align="center">
  <strong>Go SDK for the Webclaw web extraction API</strong>
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/0xMassi/webclaw-go"><img src="https://shieldcn.dev/badge/Go-Reference.svg?variant=branded&logo=go" alt="Go Reference" /></a>
  <a href="https://github.com/0xMassi/webclaw-go/stargazers"><img src="https://shieldcn.dev/github/stars/0xMassi/webclaw-go.svg?variant=branded&logo=github" alt="Stars" /></a>
  <a href="https://github.com/0xMassi/webclaw-go/blob/main/LICENSE"><img src="https://shieldcn.dev/github/license/0xMassi/webclaw-go.svg?variant=branded" alt="License" /></a>
  <a href="https://go.dev"><img src="https://shieldcn.dev/badge/Go-1.23+.svg?variant=branded&logo=go" alt="Go 1.23+" /></a>
</p>

---

> **Note**: The webclaw Cloud API is public. Create an API key at [webclaw.io](https://webclaw.io) or use the [open-source CLI/MCP](https://github.com/0xMassi/webclaw) for local extraction.

---

## Installation

```bash
go get github.com/0xMassi/webclaw-go
```

## Quick Start

```go
package main

import (
    "context"
    "fmt"
    "os"

    webclaw "github.com/0xMassi/webclaw-go"
)

func main() {
    client := webclaw.NewClient(os.Getenv("WEBCLAW_API_KEY"))

    result, err := client.Scrape(context.Background(), &webclaw.ScrapeRequest{
        URL:     "https://example.com",
        Formats: []webclaw.Format{webclaw.FormatMarkdown},
    })
    if err != nil {
        panic(err)
    }
    fmt.Println(result.Markdown)
}
```

## Highlights

- Zero dependencies beyond `net/http`
- `context.Context` on every method for cancellation and timeouts
- Functional options pattern for client configuration
- Typed errors with helper functions (`IsRateLimited`, `IsAuthError`, `IsPaymentRequired`, `IsNotFound`, `IsForbidden`)
- Async polling helpers for crawl and research jobs

## Configuration

```go
client := webclaw.NewClient(
    os.Getenv("WEBCLAW_API_KEY"),
    webclaw.WithBaseURL("https://api.webclaw.io"),
    webclaw.WithHTTPClient(customHTTPClient),
    webclaw.WithTimeout(60 * time.Second),
)
```

| Option | Description |
|--------|-------------|
| `WithBaseURL(url)` | Override the default API base URL (`https://api.webclaw.io`). The API key is sent as a Bearer token to this URL, so use `https://` for anything but a local server and never build it from untrusted input. Requests to a plain `http://` URL on any other host fail |
| `WithTimeout(d)` | Set the HTTP client timeout (default: 30s). Applied to a copy, so a client passed to `WithHTTPClient` is not modified; pass it after `WithHTTPClient` |
| `WithHTTPClient(c)` | Replace the default `*http.Client` entirely |

## Endpoints

### Scrape

Extract content from a single URL.

```go
result, err := client.Scrape(ctx, &webclaw.ScrapeRequest{
    URL:              "https://example.com",
    Formats:          []webclaw.Format{webclaw.FormatMarkdown, webclaw.FormatText},
    IncludeSelectors: []string{"article", ".content"},
    ExcludeSelectors: []string{"nav", "footer"},
    OnlyMainContent:  true,
    NoCache:          true,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Markdown)
fmt.Println(result.Cache.Status) // "hit", "miss", or "bypass"
```

### Unified scrape formats (brand, summary, endpoints, diff, extract, multi-URL)

Combine multiple output formats in a single `POST /v1/scrape` call, or pass `URLs` for parallel multi-URL scraping:

```go
// Single fetch returning markdown, brand identity, LLM summary, and JS API endpoints
enriched, err := client.Scrape(ctx, &webclaw.ScrapeRequest{
    URL:          "https://example.com",
    Formats:      []webclaw.Format{webclaw.FormatMarkdown, webclaw.FormatBrand, webclaw.FormatSummary, webclaw.FormatEndpoints},
    MaxSentences: 2,
})
if err != nil { log.Fatal(err) }
fmt.Println(enriched.Summary, enriched.Endpoints.EndpointCount)

// Multi-URL batch mode via Scrape
multi, err := client.Scrape(ctx, &webclaw.ScrapeRequest{
    URLs:        []string{"https://example.com", "https://example.org"},
    Formats:     []webclaw.Format{webclaw.FormatMarkdown},
    Concurrency: 5,
})
if err != nil { log.Fatal(err) }
fmt.Println(len(multi.Results))
```

### Search

Web search with strict source filters, provider freshness/date/locale hints,
pagination, and optional scraping of results.

```go
scrape := false
autocorrect := false
resp, err := client.Search(ctx, &webclaw.SearchRequest{
    Query:              "website pain points",
    NumResults:         10,
    IncludeDomains:     []string{"reddit.com"},
    IncludeURLPrefixes: []string{"https://www.reddit.com/r/webdesign/comments/"},
    Freshness:          webclaw.SearchFreshnessMonth,
    Page:               1,
    Location:           "Austin, Texas, United States",
    Autocorrect:        &autocorrect,
    Scrape:             &scrape,
    Country:            "us",
    Lang:               "en",
    NoCache:            true,
})
if err != nil {
    log.Fatal(err)
}
for _, r := range resp.Results {
    fmt.Printf("%d. %s — %s\n", r.Position, r.Title, r.URL)
}
fmt.Println("Filtered:", resp.FilteredOutCount)
```

Use `PublishedAfter` / `PublishedBefore` (`YYYY-MM-DD`) instead of `Freshness`
when you need explicit provider discovery hints; `PublishedBefore` is
exclusive. These hints do not verify a result's actual publication date, so
inspect the source timestamp when correctness matters.

### Map

Discover URLs on a site via its sitemap.

```go
result, err := client.Map(ctx, &webclaw.MapRequest{
    URL: "https://example.com",
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Found %d URLs\n", result.Count)
for _, u := range result.URLs {
    fmt.Println(u)
}
```

### Endpoints

Discover API endpoints embedded in a page's inline JavaScript and linked `<script src>` bundles -- references a sitemap-based `Map` cannot reach.

```go
result, err := client.Endpoints(ctx, &webclaw.EndpointsRequest{
    URL:               "https://example.com",
    IncludeThirdParty: false, // first-party hosts only (default)
    MaxBundles:        20,    // cap external bundles scanned (max 20)
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Scanned %d bundles, found %d endpoints\n", result.BundlesScanned, result.EndpointCount)
for _, ep := range result.Endpoints {
    fmt.Printf("%s [%s] first_party=%v src=%s\n", ep.Value, ep.Kind, ep.FirstParty, ep.Source)
}
fmt.Println("Hosts:", result.Hosts)
if result.Truncated {
    fmt.Println("Results truncated -- raise MaxBundles or narrow the target")
}
```

`Kind` is one of `relative_path`, `absolute_url`, `graph_ql`, or `web_socket`.

### Batch

Scrape multiple URLs in parallel.

```go
result, err := client.Batch(ctx, &webclaw.BatchRequest{
    URLs:        []string{"https://a.com", "https://b.com", "https://c.com"},
    Formats:     []webclaw.Format{webclaw.FormatMarkdown},
    Concurrency: 5,
})
if err != nil {
    log.Fatal(err)
}
for _, item := range result.Results {
    if item.Error != "" {
        fmt.Printf("FAIL %s: %s\n", item.URL, item.Error)
        continue
    }
    fmt.Printf("OK   %s (%d bytes)\n", item.URL, len(item.Markdown))
}
```

### Extract

LLM-powered structured data extraction. Provide either a JSON schema or a natural-language prompt.

```go
// Schema-based extraction
result, err := client.Extract(ctx, &webclaw.ExtractRequest{
    URL:    "https://example.com/pricing",
    Schema: json.RawMessage(`{"type":"object","properties":{"plans":{"type":"array"}}}`),
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(string(result.Data))

// Prompt-based extraction
result, err = client.Extract(ctx, &webclaw.ExtractRequest{
    URL:    "https://example.com/pricing",
    Prompt: "Extract all pricing tiers with name, price, and features",
})
```

### Summarize

Generate a plain-text summary of a page.

```go
result, err := client.Summarize(ctx, &webclaw.SummarizeRequest{
    URL:          "https://example.com/blog/long-article",
    MaxSentences: 3,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Summary)
```

### Brand

Extract brand identity information (colors, fonts, logos) from a URL. The response is a flexible JSON object since the shape depends on the target site.

```go
result, err := client.Brand(ctx, &webclaw.BrandRequest{
    URL: "https://example.com",
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(string(result.Data))

// Decode into a custom struct
var brand struct {
    Name string `json:"name"`
    Colors []struct {
        Hex   string `json:"hex"`
        Usage string `json:"usage"`
        Count int    `json:"count"`
    } `json:"colors"`
}
if err := result.Decode(&brand); err != nil {
    log.Fatal(err)
}
fmt.Println(brand.Name, brand.Colors)
```

### Diff

Compare a page with your most recent cached extraction. Use the same API account for both calls; a missing or expired baseline returns an error.

```go
// Establish the cached baseline once, then check for changes later.
_, err := client.Scrape(ctx, &webclaw.ScrapeRequest{
    URL: "https://example.com", Formats: []webclaw.Format{webclaw.FormatJSON},
})
if err != nil {
    log.Fatal(err)
}
result, err := client.Diff(ctx, &webclaw.DiffRequest{URL: "https://example.com"})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Status) // Same, Changed, or New
if result.TextDiff != nil {
    fmt.Println(*result.TextDiff)
}
fmt.Println(result.MetadataChanges)
```

To compare against a saved baseline instead, decode its complete `Extraction` into `Previous`, including `metadata` and `content`. An arbitrary title/body object is not accepted.

### Research

Start an async research job and poll for results. Every research job runs in deep mode; jobs can take several minutes depending on the query and configuration.

```go
// Start the job
job, err := client.Research(ctx, &webclaw.ResearchRequest{
    Query:      "How do modern web crawlers handle JavaScript rendering?",
    MaxSources: 15,
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Research job started: %s\n", job.ID)

// Poll until complete (default: 2s interval, 20-minute timeout;
// opts.Timeout or an earlier ctx deadline changes the bound)
result, err := client.WaitForResearch(ctx, job.ID, nil)
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Report)
fmt.Printf("Sources: %d, Findings: %d\n", result.SourcesCount, result.FindingsCount)

// Or poll manually
status, err := client.GetResearchStatus(ctx, job.ID)

// Custom poll options
result, err = client.WaitForResearch(ctx, job.ID, &webclaw.ResearchPollOptions{
    Interval: 5 * time.Second,
    Timeout:  15 * time.Minute,
})
```

To get the result on your own server instead of waiting, start the job with a webhook:

```go
job, err := client.Research(ctx, &webclaw.ResearchRequest{
    Query:      "How do modern web crawlers handle JavaScript rendering?",
    WebhookURL: "https://your-server.com/webhooks/research",
})
if err != nil {
    log.Fatal(err)
}
saveSecret(job.ID, job.WebhookSecret) // returned once
```

Webclaw sends one POST when the job ends: `research.completed` with the report, or `research.failed` with the error. Check it before you trust it, with the raw request body:

```go
ok := webclaw.VerifyWebhookSignature(
    secret,
    r.Header.Get("X-Webclaw-Timestamp"),
    r.Header.Get("X-Webclaw-Signature"),
    body,
    5*time.Minute,
)
```

The `X-Webclaw-Job-Id` header names the job. In rare cases the same POST arrives twice, so use it to ignore a repeat.

### Crawl

Start an async crawl job and poll until completion.

```go
// Start the crawl
job, err := client.Crawl(ctx, &webclaw.CrawlRequest{
    URL:        "https://example.com",
    MaxDepth:   3,
    MaxPages:   100,
    UseSitemap: true,
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Crawl started: %s\n", job.ID)

// Poll until complete (default: 2s interval, 5-minute timeout;
// opts.Timeout or an earlier ctx deadline changes the bound)
status, err := client.WaitForCompletion(ctx, job.ID, nil)
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Crawled %d/%d pages (%d errors)\n", status.Completed, status.Total, status.Errors)
for _, page := range status.Pages {
    if page.Error != "" {
        fmt.Printf("FAIL %s: %s\n", page.URL, page.Error)
        continue
    }
    fmt.Printf("OK   %s (%d bytes)\n", page.URL, len(page.Markdown))
}

// Or poll manually
status, err = client.GetCrawl(ctx, job.ID)

// Custom poll options
status, err = client.WaitForCompletion(ctx, job.ID, &webclaw.CrawlPollOptions{
    Interval: 5 * time.Second,
    Timeout:  10 * time.Minute,
})
```

### Watch

Monitor URLs for changes over time. Create watches, list them, check them manually, and clean up.

**Create a watch**

```go
watch, err := client.WatchCreate(ctx, &webclaw.WatchCreateRequest{
    URL:             "https://example.com/pricing",
    Name:            "Pricing page",
    IntervalMinutes: 60,
    WebhookURL:      "https://hooks.example.com/webclaw",
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Watch created: %s (checks every %d min)\n", watch.ID, watch.IntervalMinutes)
```

**List watches**

```go
list, err := client.WatchList(ctx, 20, 0) // limit=20, offset=0
if err != nil {
    log.Fatal(err)
}
for _, w := range list.Watches {
    fmt.Printf("%s — %s (active: %v)\n", w.ID, w.URL, w.Active)
}
```

**Get watch details with snapshots**

```go
detail, err := client.WatchGet(ctx, "watch_id_here")
if err != nil {
    log.Fatal(err)
}
fmt.Printf("URL: %s, Last changed: %s\n", detail.URL, detail.LastChangedAt)
for _, snap := range detail.Snapshots {
    fmt.Printf("  %s — %d words (delta: %+d)\n", snap.CheckedAt, snap.WordCount, snap.WordCountDelta)
}
```

**Trigger a manual check**

```go
resp, err := client.WatchCheck(ctx, "watch_id_here")
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Status)
```

**Delete a watch**

```go
err := client.WatchDelete(ctx, "watch_id_here")
if err != nil {
    log.Fatal(err)
}
```

### X (Twitter) monitors

Monitor X (Twitter) profiles, searches, lists, or replies and fire a webhook when new matching tweets appear — the X analog of `Watch`. **Paid-only:** these methods return a 403 (`IsForbidden`) for free or lapsed accounts. Each check (automated or manual) is billed at your plan rate (Starter 5, Growth 3, Pro 2, Scale 1 credits), and a user may hold at most 50 monitors.

**Create a monitor**

```go
active := true
monitor, err := client.CreateXMonitor(ctx, &webclaw.XMonitorCreateRequest{
    Kind:            webclaw.XMonitorProfile, // profile | search | list | replies
    Target:          "@nasa",                 // leading @ is stripped
    Name:            "NASA posts",
    IntervalMinutes: 15,                       // default 15, clamped 2..10080
    WebhookURL:      "https://hooks.example.com/x", // Discord/Slack/generic
    IncludeRetweets: &active,                  // *bool: nil = server default (true)
    MinFaves:        100,                      // only match tweets with ≥100 likes
    Keyword:         "launch",                 // only match tweets containing this
})
if err != nil {
    if webclaw.IsForbidden(err) {
        log.Fatal("X monitors are a paid feature — upgrade your account")
    }
    log.Fatal(err)
}
fmt.Printf("Monitor created: %s (checks every %d min)\n", monitor.ID, monitor.IntervalMinutes)
```

`Target` is interpreted per `Kind`: a handle (`profile`), a search query (`search`), a list id (`list`), or a tweet id (`replies`). The `IncludeRetweets`/`IncludeReplies`/`IncludeQuotes` fields are `*bool` so you can send an explicit `false`; leave them `nil` to accept the server default of `true`.

**List monitors**

```go
list, err := client.ListXMonitors(ctx, 20, 0) // limit=20, offset=0
if err != nil {
    log.Fatal(err)
}
for _, m := range list.Monitors {
    fmt.Printf("%s — %s:%s (active: %v)\n", m.ID, m.Kind, m.Target, m.Active)
}
```

**Get a monitor**

```go
monitor, err := client.GetXMonitor(ctx, "monitor_id_here")
if err != nil {
    log.Fatal(err)
}
fmt.Printf("%s — last checked %s, last matched %s\n",
    monitor.Target, monitor.LastCheckedAt, monitor.LastMatchedAt)
```

**Update a monitor** (all fields optional — pause, rename, re-target the webhook, or change the interval)

```go
paused := false
newName := "NASA (paused)"
resp, err := client.UpdateXMonitor(ctx, "monitor_id_here", &webclaw.XMonitorUpdateRequest{
    Name:   &newName,
    Active: &paused,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Success)
```

**Trigger a manual check** (runs in the background; billed at your plan rate)

```go
resp, err := client.CheckXMonitor(ctx, "monitor_id_here")
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Status) // "checking"
```

**Delete a monitor**

```go
resp, err := client.DeleteXMonitor(ctx, "monitor_id_here")
if err != nil {
    log.Fatal(err)
}
fmt.Println(resp.Success)
```

When a monitor matches new tweets, webclaw POSTs your `WebhookURL`. Discord and Slack URLs receive native embed/text formatting; any other URL receives a generic JSON payload:

```json
{
  "event": "x.monitor.matched",
  "monitor_id": "...",
  "kind": "profile",
  "target": "nasa",
  "new_count": 2,
  "tweets": [
    {
      "id": "...", "screen_name": "NASA", "text": "...", "url": "...",
      "created_at": "...", "favorite_count": 1200, "retweet_count": 340,
      "reply_count": 55, "lang": "en",
      "is_retweet": false, "is_reply": false, "is_quote": false
    }
  ],
  "checked_at": "..."
}
```

### X (Twitter) audience export

Export the followers or following of an X account, cursor-paginated and metered. **Paid-only** (`IsForbidden` on free/lapsed accounts); each page fetched is billed at your plan rate (Starter 5, Growth 3, Pro 2, Scale 1 credits).

Provide either `Handle` (resolved once, unbilled) or a pre-resolved `UserID`. To walk a full audience, call repeatedly, passing back the returned `UserID` and `NextCursor`, until `NextCursor` is `nil`:

```go
req := &webclaw.XAudienceRequest{
    Handle:    "@jack",
    Direction: webclaw.XAudienceFollowers, // followers (default) | following
    MaxPages:  2,                          // default 2, clamped 1..10
}
for {
    page, err := client.ExportXAudience(ctx, req)
    if err != nil {
        if webclaw.IsForbidden(err) {
            log.Fatal("audience export is a paid feature")
        }
        log.Fatal(err)
    }
    for _, u := range page.Users {
        fmt.Printf("@%s (%d followers) — %s\n", u.ScreenName, u.Followers, u.Name)
    }
    fmt.Printf("page: %d users, %d pages fetched, %d credits\n",
        page.Count, page.PagesFetched, page.CreditsCharged)

    if page.NextCursor == nil {
        break // audience fully walked
    }
    req.UserID = page.UserID    // skip re-resolving the handle on later pages
    req.Cursor = *page.NextCursor
}
```

## Error Handling

All API errors are returned as `*webclaw.APIError` with the HTTP status code and message. Use the helper functions to check for common error types.

```go
result, err := client.Scrape(ctx, &webclaw.ScrapeRequest{URL: "https://example.com"})
if err != nil {
    if webclaw.IsRateLimited(err) {
        // Back off and retry
        log.Println("Rate limited, retrying after delay...")
    } else if webclaw.IsAuthError(err) {
        // Invalid or expired API key
        log.Fatal("Authentication failed. Check your WEBCLAW_API_KEY.")
    } else if webclaw.IsPaymentRequired(err) {
        log.Fatal("Out of credits.")
    } else if webclaw.IsNotFound(err) {
        log.Println("Resource not found")
    } else {
        // Generic API error
        var apiErr *webclaw.APIError
        if errors.As(err, &apiErr) {
            log.Printf("API error %d: %s (request id %q)\n", apiErr.StatusCode, apiErr.Message, apiErr.RequestID)
        } else {
            // Network or other non-API error
            log.Printf("Request failed: %v\n", err)
        }
    }
    return
}
```

`apiErr.RequestID` holds the server request id when there is one (from the `X-Request-Id` header, or `request_id` in the error body), and `err.Error()` ends with `(request id: ...)`. Log it and quote it when contacting support. Early rejections (400 validation, 401, 429) may have none, in which case it is `""`.

## All Methods

| Method | Signature | Description |
|--------|-----------|-------------|
| `Scrape` | `(ctx, *ScrapeRequest) (*ScrapeResponse, error)` | Extract content from a URL |
| `Search` | `(ctx, *SearchRequest) (*SearchResponse, error)` | Web search |
| `Map` | `(ctx, *MapRequest) (*MapResponse, error)` | Discover URLs via sitemap |
| `Endpoints` | `(ctx, *EndpointsRequest) (*EndpointsResponse, error)` | Discover API endpoints in page JS |
| `Batch` | `(ctx, *BatchRequest) (*BatchResponse, error)` | Multi-URL parallel scrape |
| `Extract` | `(ctx, *ExtractRequest) (*ExtractResponse, error)` | LLM structured extraction |
| `Summarize` | `(ctx, *SummarizeRequest) (*SummarizeResponse, error)` | Page summarization |
| `Brand` | `(ctx, *BrandRequest) (*BrandResponse, error)` | Brand identity extraction |
| `Diff` | `(ctx, *DiffRequest) (*DiffResponse, error)` | Content change detection |
| `Research` | `(ctx, *ResearchRequest) (*ResearchStartResponse, error)` | Start research job |
| `GetResearchStatus` | `(ctx, id) (*ResearchResponse, error)` | Poll research status |
| `WaitForResearch` | `(ctx, id, *ResearchPollOptions) (*ResearchResponse, error)` | Block until research completes |
| `Crawl` | `(ctx, *CrawlRequest) (*CrawlStartResponse, error)` | Start crawl job |
| `GetCrawl` | `(ctx, id) (*CrawlStatusResponse, error)` | Poll crawl status |
| `WaitForCompletion` | `(ctx, id, *CrawlPollOptions) (*CrawlStatusResponse, error)` | Block until crawl completes |
| `WatchCreate` | `(ctx, *WatchCreateRequest) (*WatchEntry, error)` | Create URL watch |
| `WatchList` | `(ctx, limit, offset) (*WatchListResponse, error)` | List watches |
| `WatchGet` | `(ctx, id) (*WatchDetail, error)` | Get watch with snapshots |
| `WatchDelete` | `(ctx, id) error` | Delete watch |
| `WatchCheck` | `(ctx, id) (*WatchCheckResponse, error)` | Trigger manual check |
| `CreateXMonitor` | `(ctx, *XMonitorCreateRequest) (*XMonitor, error)` | Create X (Twitter) monitor |
| `ListXMonitors` | `(ctx, limit, offset) (*XMonitorListResponse, error)` | List X monitors |
| `GetXMonitor` | `(ctx, id) (*XMonitor, error)` | Get one X monitor |
| `UpdateXMonitor` | `(ctx, id, *XMonitorUpdateRequest) (*XMonitorMutationResponse, error)` | Update an X monitor |
| `DeleteXMonitor` | `(ctx, id) (*XMonitorMutationResponse, error)` | Delete an X monitor |
| `CheckXMonitor` | `(ctx, id) (*XMonitorCheckResponse, error)` | Trigger an immediate X monitor check |
| `ExportXAudience` | `(ctx, *XAudienceRequest) (*XAudienceResponse, error)` | Export X followers/following (metered) |

## License

MIT
