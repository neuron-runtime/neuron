package main

import (
	"net/url"
	"testing"
)

func TestProjectConfigUsesFixedDescriptorAndPublicAllowlistedEndpoint(t *testing.T) {
	config := projectConfig()

	descriptor, ok := config["descriptor"].(map[string]any)
	if !ok {
		t.Fatal("release descriptor configuration is missing")
	}
	if descriptor["path"] != "fixtures/release.json" || descriptor["operation"] != "read" || descriptor["format"] != "text" {
		t.Fatalf("unexpected descriptor configuration: %#v", descriptor)
	}

	upstream, ok := config["upstream"].(map[string]any)
	if !ok {
		t.Fatal("upstream request configuration is missing")
	}
	endpoint, ok := upstream["url"].(string)
	if !ok {
		t.Fatal("upstream request URL is missing")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		t.Fatalf("parse request URL: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "api.github.com" {
		t.Fatalf("unexpected request endpoint: %s", endpoint)
	}
	if upstream["method"] != "GET" || upstream["format"] != "json" || upstream["timeout"] != "15s" {
		t.Fatalf("unexpected request policy: %#v", upstream)
	}
	headers, ok := upstream["headers"].(map[string]string)
	if !ok || headers["User-Agent"] == "" || headers["Accept"] != "application/vnd.github+json" {
		t.Fatalf("unexpected request headers: %#v", upstream["headers"])
	}
}
