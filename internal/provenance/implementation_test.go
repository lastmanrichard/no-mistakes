package provenance

import (
	"strings"
	"testing"
)

func TestNewCanonicalizesDeclaredDescriptors(t *testing.T) {
	got, err := New("  Pi  ", "GPT-5.6-Sol", "High")
	if err != nil {
		t.Fatal(err)
	}
	want := Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}
	if got != want {
		t.Fatalf("New = %#v, want %#v", got, want)
	}
}

func TestNewTreatsAbsentDescriptorsAsUndeclared(t *testing.T) {
	got, err := New("", "   ", "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsZero() {
		t.Fatalf("absent descriptors produced %#v, want the zero value", got)
	}
}

// Provenance must stay bounded, low-cardinality metadata. Each rejected value
// below is a way the field could otherwise become a free-text logging channel
// or carry something that must never be stored.
func TestNewRefusesUnboundedOrSecretBearingValues(t *testing.T) {
	cases := map[string]string{
		"filesystem path":     "/users/someone/.config/keys",
		"windows path":        `c:\users\someone`,
		"url with credential": "https://user:token@example.com/repo.git",
		"credential pair":     "token:s3cr3t",
		"whitespace phrase":   "opus with extended thinking",
		"newline injection":   "pi\nno-mistakes.implementation-model=other",
		"push option pair":    "harness=pi",
		"shell substitution":  "$(cat /etc/passwd)",
		"leading dash":        "-pi",
		"too long":            strings.Repeat("a", MaxValueLen+1),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(value, "", ""); err == nil {
				t.Fatalf("harness %q was accepted as provenance", value)
			}
			if _, err := New("", value, ""); err == nil {
				t.Fatalf("model %q was accepted as provenance", value)
			}
			if _, err := New("", "", value); err == nil {
				t.Fatalf("effort %q was accepted as provenance", value)
			}
		})
	}
}

func TestNewErrorNamesTheOffendingDescriptor(t *testing.T) {
	_, err := New("pi", "opus", "very high effort")
	if err == nil {
		t.Fatal("invalid effort was accepted")
	}
	if !strings.Contains(err.Error(), "implementation effort") {
		t.Fatalf("error does not name the field: %v", err)
	}
}

func TestReconcileKeepsRecordedProvenanceAndRefusesAConflict(t *testing.T) {
	recorded := Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}

	kept, err := Reconcile(recorded, Implementation{})
	if err != nil {
		t.Fatalf("rerun without repeating immutable input failed: %v", err)
	}
	if kept != recorded {
		t.Fatalf("inherited provenance = %#v, want %#v", kept, recorded)
	}

	same, err := Reconcile(recorded, recorded)
	if err != nil || same != recorded {
		t.Fatalf("repeating the recorded provenance failed: %#v, %v", same, err)
	}

	if _, err := Reconcile(recorded, Implementation{Harness: "claude-code", Model: "gpt-5.6-sol", Effort: "high"}); err == nil {
		t.Fatal("a conflicting harness silently rewrote recorded provenance")
	}
	// A partially declared bundle still conflicts: dropping a descriptor the
	// run recorded would rewrite history just as surely as changing one.
	if _, err := Reconcile(recorded, Implementation{Harness: "pi"}); err == nil {
		t.Fatal("a partial declaration silently dropped recorded descriptors")
	}
}

func TestReconcileAcceptsProvenanceWhenTheSelectedRunRecordedNone(t *testing.T) {
	supplied := Implementation{Harness: "claude-code", Model: "opus"}
	got, err := Reconcile(Implementation{}, supplied)
	if err != nil {
		t.Fatal(err)
	}
	if got != supplied {
		t.Fatalf("rerun of an undeclared run = %#v, want %#v", got, supplied)
	}
}

// Verify is the reattach rule and is stricter than Reconcile: joining an
// existing run can never add provenance it does not already carry.
func TestVerifyRefusesAddingProvenanceToAnExistingRun(t *testing.T) {
	recorded := Implementation{Harness: "pi", Model: "gpt-5.6-sol"}
	if err := Verify(recorded, Implementation{}); err != nil {
		t.Fatalf("reattach without repeating immutable input failed: %v", err)
	}
	if err := Verify(recorded, recorded); err != nil {
		t.Fatalf("reattach repeating the recorded provenance failed: %v", err)
	}
	if err := Verify(recorded, Implementation{Harness: "claude-code", Model: "gpt-5.6-sol"}); err == nil {
		t.Fatal("reattach rewrote the recorded harness")
	}
	if err := Verify(Implementation{}, Implementation{Harness: "pi"}); err == nil {
		t.Fatal("reattach added provenance to a run that declared none")
	}
}

func TestIdentityLabelDistinguishesUndeclaredParts(t *testing.T) {
	full := Identity{Provider: "openai", Implementation: Implementation{Harness: "pi", Model: "gpt-5.6-sol", Effort: "high"}}
	if got := full.Label(); got != "openai/pi/gpt-5.6-sol/high" {
		t.Fatalf("Label = %q", got)
	}
	partial := Identity{Implementation: Implementation{Harness: "pi"}}
	if got := partial.Label(); got != "-/pi/-/-" {
		t.Fatalf("partial Label = %q", got)
	}
	if !(Identity{}).IsZero() {
		t.Fatal("an undeclared identity did not report itself as zero")
	}
	if full.IsZero() {
		t.Fatal("a declared identity reported itself as zero")
	}
}
