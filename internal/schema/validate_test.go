package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExportAllSchemas(t *testing.T) {
	for _, kind := range []string{"config", "policy", "rules", "boundaries"} {
		raw, err := Export(kind)
		if err != nil {
			t.Fatalf("Export(%q) failed: %v", kind, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("Export(%q) returned invalid JSON: %v", kind, err)
		}
		if doc["$schema"] == nil {
			t.Fatalf("Export(%q) missing $schema", kind)
		}
	}
	if _, err := Export("unknown"); err == nil {
		t.Fatal("expected error for unknown schema kind")
	}
}

func TestValidatePolicyRaw(t *testing.T) {
	validJSON := []byte(`{
		"schema_version": 1,
		"noise_below_permille": {"default": 150, "error-handling": 200},
		"gate_overrides": {"large-linear-function": "warning"},
		"max_questions_per_request": 250,
		"max_cost_usd_per_run": 0.5,
		"judge_families": {
			"noisy-style": {
				"rules": ["go-magic-string"],
				"question": "Is this literal an unextracted business constant?",
				"defer_in_fast_hook": true
			}
		}
	}`)
	pol, err := ValidatePolicyRaw(validJSON, true)
	if err != nil {
		t.Fatalf("expected valid policy, got: %v", err)
	}
	if pol.NoiseBelowPermille["error-handling"] != 200 {
		t.Fatalf("unexpected bound: %d", pol.NoiseBelowPermille["error-handling"])
	}
	if !pol.JudgeFamilies["noisy-style"].DeferInFastHook {
		t.Fatalf("expected judge_families.noisy-style.defer_in_fast_hook=true, got %+v", pol.JudgeFamilies["noisy-style"])
	}

	invalidCases := []struct {
		name string
		raw  string
		want string
	}{
		{"unknown field", `{"schema_version": 1, "evil": true}`, "unknown field"},
		{"out of range permille", `{"schema_version": 1, "noise_below_permille": {"default": 1001}}`, "out of range"},
		{"negative permille", `{"schema_version": 1, "noise_below_permille": {"default": -1}}`, "out of range"},
		{"fractional permille", `{"schema_version": 1, "noise_below_permille": {"default": 12.5}}`, "finite integer"},
		{"yaml non-finite inf", "schema_version: 1\nmax_cost_usd_per_run: .inf\n", "finite number"},
		{"yaml non-finite nan", "schema_version: 1\nmax_cost_usd_per_run: .nan\n", "finite number"},
		{"invalid gate", `{"schema_version": 1, "gate_overrides": {"r1": "ignore"}}`, "must be one of"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidatePolicyRaw([]byte(tc.raw), false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestValidateRulePackAndBoundaries(t *testing.T) {
	validRules := `
schema_version: 1
rules:
  - id: no-eval
    kind: regex
    severity: error
    languages: [python]
    pattern: '\beval\('
    message: "Do not call eval."
  - id: custom-judge-rule
    kind: judge
    severity: warning
    languages: [go]
    pattern: 'fallback'
    judge:
      family: silent-fallback
      question: "Does this line hide a real error?"
      default_bound_permille: 200
    message: "Check silent fallback."
`
	pack, err := ValidateRulePackRaw([]byte(validRules), "test.yml")
	if err != nil {
		t.Fatalf("expected valid rule pack, got: %v", err)
	}
	if len(pack.Rules) != 2 {
		t.Fatalf("expected 2 rules, got %d", len(pack.Rules))
	}

	dupRules := `
schema_version: 1
rules:
  - id: dup-id
    kind: regex
    severity: error
    pattern: 'foo'
    message: "Rule one."
  - id: dup-id
    kind: regex
    severity: error
    pattern: 'bar'
    message: "Rule two."
`
	if _, err := ValidateRulePackRaw([]byte(dupRules), "dup.yml"); err == nil {
		t.Fatal("expected duplicate rule id error")
	}

	validBounds := `
schema_version: 1
rules:
  - id: domain-clean
    language: go
    from: ["internal/domain/**"]
    forbid_imports: ["net/http"]
    message: "Keep domain transport-free."
`
	bp, err := ValidateBoundaryPackRaw([]byte(validBounds))
	if err != nil || len(bp.Rules) != 1 {
		t.Fatalf("expected valid boundary pack, got err=%v", err)
	}
}
