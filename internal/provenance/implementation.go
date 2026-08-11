// Package provenance owns the bounded, immutable description of how a
// submitted change was implemented.
//
// It exists so implementation identity can be joined against evidence the
// pipeline already records (findings and fixes, review rounds, agent
// invocations, duration and token cost, test and CI outcome) using the run ID
// that already links those tables - not so a second analytics channel can grow
// here. Every value is therefore deliberately low-cardinality metadata: short,
// canonicalized, and drawn from a restricted character set.
//
// The model-provider family stays with internal/agent: it is the authoritative
// reviewer-routing input, and this package must never become a second place
// where that vocabulary is decided.
package provenance

import (
	"fmt"
	"strings"
)

// MaxValueLen bounds each descriptor. It is short on purpose: these fields
// name a harness, a model, and an effort setting, so anything longer is a
// caller trying to log free text through provenance.
const MaxValueLen = 64

// Implementation is caller-supplied provenance for the harness that produced a
// change. It is optional in whole and in part: a zero value means the caller
// declared nothing, which is exactly how every run recorded before this
// existed reads back.
//
// It carries no prompts, model output, credentials, command arguments, or
// paths, and the validated character set makes those unrepresentable rather
// than merely discouraged.
type Implementation struct {
	// Harness is the tool the implementer drove (for example "pi" or
	// "claude-code").
	Harness string
	// Model is the implementing model's identifier (for example "opus" or
	// "gpt-5.6-sol"). It is descriptive metadata and never selects an agent.
	Model string
	// Effort is the reasoning-effort setting the implementer ran at (for
	// example "high").
	Effort string
}

// IsZero reports whether the caller declared no implementation provenance.
func (i Implementation) IsZero() bool {
	return i.Harness == "" && i.Model == "" && i.Effort == ""
}

// Fields returns the descriptors in a stable order with their field names, for
// rendering and for per-field comparison.
func (i Implementation) Fields() []Field {
	return []Field{
		{Name: "harness", Value: i.Harness},
		{Name: "model", Value: i.Model},
		{Name: "effort", Value: i.Effort},
	}
}

// Field is one named descriptor of an Implementation.
type Field struct {
	Name  string
	Value string
}

// New validates and canonicalizes caller-supplied descriptors. An empty value
// stays empty (the descriptor was not declared); a present value is trimmed and
// lowercased so the same harness reported two ways groups as one identity.
func New(harness, model, effort string) (Implementation, error) {
	var out Implementation
	var err error
	if out.Harness, err = parseValue("implementation harness", harness); err != nil {
		return Implementation{}, err
	}
	if out.Model, err = parseValue("implementation model", model); err != nil {
		return Implementation{}, err
	}
	if out.Effort, err = parseValue("implementation effort", effort); err != nil {
		return Implementation{}, err
	}
	return out, nil
}

// parseValue enforces the whole bound: length, and a character set that has no
// path separator, no scheme or credential punctuation, and no whitespace. That
// is what keeps a path, a URL, a secret, or a multi-value push option from
// being representable as provenance in the first place.
func parseValue(label, value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", nil
	}
	runes := []rune(value)
	if len(runes) > MaxValueLen {
		return "", fmt.Errorf("%s is longer than %d characters; pass a short identifier, not free text", label, MaxValueLen)
	}
	for _, r := range runes {
		if isAlphanumeric(r) || r == '.' || r == '_' || r == '-' || r == '+' {
			continue
		}
		return "", fmt.Errorf("%s may contain only letters, digits, and . _ - +", label)
	}
	if !isAlphanumeric(runes[0]) {
		return "", fmt.Errorf("%s must start with a letter or digit", label)
	}
	return value, nil
}

func isAlphanumeric(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

// Reconcile returns the provenance a reattached or rerun run must carry.
//
// Provenance is history, so the recorded bundle always wins: a run that already
// declared one keeps it, and a caller who supplies a different one is refused
// rather than silently rewriting what was recorded. Supplying nothing is always
// allowed - a caller reattaching to their own run should not have to repeat
// immutable input - and a run that recorded nothing accepts the supplied bundle,
// because a rerun creates a new run rather than editing the old one.
func Reconcile(recorded, supplied Implementation) (Implementation, error) {
	if recorded.IsZero() {
		return supplied, nil
	}
	if supplied.IsZero() {
		return recorded, nil
	}
	if err := conflict(recorded, supplied); err != nil {
		return Implementation{}, err
	}
	return recorded, nil
}

// Verify refuses a declaration that does not match what a run already recorded.
//
// It is the reattach rule, and it is deliberately stricter than Reconcile:
// reattaching joins an existing run rather than creating one, so declaring a
// descriptor that run does not carry would be adding provenance after the fact,
// not describing it. Declaring nothing always verifies, so a caller reattaching
// to their own run never has to repeat immutable input.
func Verify(recorded, supplied Implementation) error {
	if supplied.IsZero() {
		return nil
	}
	return conflict(recorded, supplied)
}

// conflict returns an error naming the first descriptor where two bundles
// disagree, or nil when they are identical.
func conflict(recorded, supplied Implementation) error {
	recordedFields, suppliedFields := recorded.Fields(), supplied.Fields()
	for i := range recordedFields {
		if recordedFields[i].Value == suppliedFields[i].Value {
			continue
		}
		return fmt.Errorf("implementation %s %q conflicts with the immutable recorded value %q; retry with the original provenance",
			recordedFields[i].Name, displayValue(suppliedFields[i].Value), displayValue(recordedFields[i].Value))
	}
	return nil
}

func displayValue(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

// Identity is the joined implementation identity used to group local evidence:
// the reviewer-routing provider family plus the declared descriptors. It is the
// group key for reports, never an input to any pipeline decision.
type Identity struct {
	Provider string
	Implementation
}

// Label renders the identity as a stable, sortable key. Undeclared parts render
// as "-" so a partially declared identity is visibly distinct from a fully
// declared one rather than silently collapsing into it.
func (i Identity) Label() string {
	parts := []string{displayIdentityPart(i.Provider)}
	for _, field := range i.Fields() {
		parts = append(parts, displayIdentityPart(field.Value))
	}
	return strings.Join(parts, "/")
}

// IsZero reports whether nothing at all was declared for this identity.
func (i Identity) IsZero() bool {
	return i.Provider == "" && i.Implementation.IsZero()
}

func displayIdentityPart(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
