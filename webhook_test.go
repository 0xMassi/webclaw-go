package webclaw

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
	"time"
)

func TestBaseURLRejectsNonLoopbackHTTP(t *testing.T) {
	c := NewClient("wc_test", WithBaseURL("http://api.example.com"))
	_, err := c.Scrape(context.Background(), &ScrapeRequest{URL: "https://example.com"})
	if err == nil {
		t.Fatal("expected error for non-loopback http base URL")
	}
	if err := validateBaseURL("http://localhost:3000"); err != nil {
		t.Fatalf("expected localhost http to be allowed: %v", err)
	}
	if err := validateBaseURL("http://127.0.0.1:3000"); err != nil {
		t.Fatalf("expected 127.0.0.1 http to be allowed: %v", err)
	}
	if err := validateBaseURL("http://[::1]:3000"); err != nil {
		t.Fatalf("expected [::1] http to be allowed: %v", err)
	}
	if err := validateBaseURL("https://api.webclaw.io"); err != nil {
		t.Fatalf("expected https to be allowed: %v", err)
	}
}

func TestVerifyWebhookSignature(t *testing.T) {
	secret := "whsec_test_secret"
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	payload := []byte(`{"event":"crawl.completed","id":"123"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyWebhookSignature(secret, ts, sig, payload, 5*time.Minute) {
		t.Fatal("expected valid signature to verify")
	}
	if VerifyWebhookSignature(secret, ts, sig, []byte(`{"tampered":true}`), 5*time.Minute) {
		t.Fatal("expected tampered payload to fail verification")
	}
	if VerifyWebhookSignature("wrong_secret", ts, sig, payload, 5*time.Minute) {
		t.Fatal("expected wrong secret to fail verification")
	}
	oldTS := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	oldMac := hmac.New(sha256.New, []byte(secret))
	oldMac.Write([]byte(oldTS + "."))
	oldMac.Write(payload)
	oldSig := "sha256=" + hex.EncodeToString(oldMac.Sum(nil))
	if VerifyWebhookSignature(secret, oldTS, oldSig, payload, 5*time.Minute) {
		t.Fatal("expected stale timestamp to fail verification")
	}
}
