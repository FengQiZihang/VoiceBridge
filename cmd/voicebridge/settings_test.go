package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateSettingsAndOverrides(t *testing.T) {
	t.Setenv("VOICEBRIDGE_RELAY", "")
	t.Setenv("VOICEBRIDGE_ACCESS_KEY", "")
	if _, err := loadSettings("", ""); err == nil {
		t.Fatal("unconfigured client should not connect anywhere")
	}
	path := filepath.Join(t.TempDir(), "client.json")
	config := clientSettings{Relay: "https://relay.example/voicebridge", AccessKey: strings.Repeat("k", 64)}
	data, _ := json.Marshal(config)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := loadSettings(path, "")
	if err != nil || got != config {
		t.Fatalf("config not loaded: %v", err)
	}
	got, err = loadSettings(path, "https://other.example/voicebridge")
	if err != nil || got.Relay != "https://other.example/voicebridge" {
		t.Fatalf("override failed: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"relay":"https://relay.example","access_key":"too-short"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(path, ""); err == nil {
		t.Fatal("short access key accepted")
	}
}
