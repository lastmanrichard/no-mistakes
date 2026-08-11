package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOppositeReviewerSelection(t *testing.T) {
	tests := []struct {
		implementation ProviderFamily
		provider       ProviderFamily
		model          string
	}{
		{ProviderOpenAI, ProviderAnthropic, "opus"},
		{ProviderAnthropic, ProviderOpenAI, "gpt-5.6-sol"},
	}
	for _, tt := range tests {
		entry, err := OppositeReviewer(tt.implementation)
		if err != nil {
			t.Fatalf("OppositeReviewer(%q): %v", tt.implementation, err)
		}
		if entry.Provider != tt.provider || entry.Model != tt.model {
			t.Fatalf("OppositeReviewer(%q) = %q/%q, want %q/%q", tt.implementation, entry.Provider, entry.Model, tt.provider, tt.model)
		}
	}
}

func TestParseProviderFamilyRejectsUnknown(t *testing.T) {
	for _, value := range []string{"", "claude", "OpenAI", "gemini"} {
		if _, err := ParseProviderFamily(value); err == nil {
			t.Fatalf("ParseProviderFamily(%q) succeeded", value)
		}
	}
}

func TestCheckReviewerAuthenticationDoesNotExposeProbeOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviewer-auth")
	content := "#!/bin/sh\nprintf 'email=secret@example.com token=credential' >&2\nexit 1\n"
	if runtime.GOOS == "windows" {
		path += ".bat"
		content = "@echo off\r\necho email=secret@example.com token=credential 1>&2\r\nexit /b 1\r\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	entry, _ := OppositeReviewer(ProviderOpenAI)
	err := CheckReviewerAuthentication(context.Background(), entry, path)
	if err == nil || !strings.Contains(err.Error(), "not authenticated") {
		t.Fatalf("authentication error = %v", err)
	}
	if strings.Contains(err.Error(), "secret@example.com") || strings.Contains(err.Error(), "credential") {
		t.Fatalf("authentication error exposed probe output: %v", err)
	}
}

func TestReviewerCatalogMatchesObservedIdentity(t *testing.T) {
	anthropic, _ := OppositeReviewer(ProviderOpenAI)
	if !anthropic.MatchesObservation("anthropic", "claude-opus-5-0") {
		t.Fatal("catalog rejected supported Opus 5 observation")
	}
	if anthropic.MatchesObservation("openai", "claude-opus-5-0") || anthropic.MatchesObservation("anthropic", "claude-sonnet-5") {
		t.Fatal("catalog accepted selected-versus-observed mismatch")
	}

	openai, _ := OppositeReviewer(ProviderAnthropic)
	if !openai.MatchesObservation("openai", "gpt-5.6-sol") {
		t.Fatal("catalog rejected supported GPT-5.6 Sol observation")
	}
	if openai.MatchesObservation("openai", "gpt-5.6") {
		t.Fatal("catalog accepted wrong OpenAI model")
	}
}
