package main

import (
	"net/url"
	"testing"
)

func TestRequestConfigUsesFixedPublicAllowlistedEndpoint(t *testing.T) {
	config := requestConfig()
	endpoint, ok := config["url"].(string)
	if !ok {
		t.Fatal("request URL is missing")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatalf("parse request URL: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "api.github.com" {
		t.Fatalf("unexpected request endpoint: %s", endpoint)
	}
	if config["method"] != "GET" || config["format"] != "json" || config["timeout"] != "15s" {
		t.Fatalf("unexpected request policy: %#v", config)
	}
	headers, ok := config["headers"].(map[string]string)
	if !ok || headers["User-Agent"] == "" || headers["Accept"] != "application/vnd.github+json" {
		t.Fatalf("unexpected request headers: %#v", config["headers"])
	}
}
