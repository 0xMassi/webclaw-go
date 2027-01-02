# Changelog

## 1.1.0 - 2027-01-02

- `ResearchRequest` takes `WebhookURL` and an optional `WebhookSecret`. Webclaw sends one signed POST when the job ends. `ResearchStartResponse` returns the secret once, and `VerifyWebhookSignature` checks the POST.

## 1.0.0 - 2026-12-27

The first stable release, made for Webclaw 1.0.

- **Breaking:** `ListExtractors` and `ScrapeVertical` are removed, because the API no longer has site extractors. Scrape the page with `Scrape`, or ask for the fields you want with `Extract`.
- `Scrape` takes the formats `brand`, `summary`, `endpoints` and `diff` next to the existing ones, and a list of pages in `URLs`.
- New `VerifyWebhookSignature` checks that a webhook really came from Webclaw.
- **Breaking:** requests fail when the base URL is plain `http://` to a host other than localhost, `127.0.0.1` or `::1`, because the API key would travel unencrypted.
- `WaitForCompletion` now defaults to a 5-minute timeout and `WaitForResearch` to 20 minutes when `opts.Timeout` is unset, matching the JS and Python SDKs. Before, with a context that had no deadline, they polled forever. A caller that relied on unbounded waits must set `opts.Timeout`.
- New `IsPaymentRequired(err)` helper for the 402 the API returns when the account is out of credits.
- `WatchList` omits `limit` when it is 0 or less, so the server default applies; `WatchList(ctx, 0, 0)` returned a single watch. `WithTimeout` now sets the timeout on a copy and no longer modifies an `http.Client` passed to `WithHTTPClient`.

## 0.7.0 - 2026-11-23

- `APIError` now has `RequestID string`, read from the `X-Request-Id` response header or the error body's `request_id`. When set, `Error()` ends with `(request id: <id>)`. This changes the error text: code that compares error strings exactly, or snapshot tests of them, needs updating.
- **Fix:** `ScrapeResponse.ActionsPerformed` is now `[]ActionResult` (`Action`, `Success`, `Error`). It was an `int`, so decoding any scrape response that used browser actions failed.
- **Breaking:** Lead enrichment retired. `Lead`, `LeadBatch`, `GetLeadBatch`, `WaitForLeadBatch` and their `Lead*` request/response types are removed. Use `Extract` with your own schema for structured page extraction.
