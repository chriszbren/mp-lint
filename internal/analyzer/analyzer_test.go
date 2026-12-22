package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinepulse-ai/mp-lint/internal/types"
)

func TestAnalyzeAIQualityGoAndCleanCode(t *testing.T) {
	badGoTest := `package sample

import (
	"testing"
	"time"
)

func TestEmpty(t *testing.T) {
}

func TestTautology(t *testing.T) {
	if 1 == 1 {
		t.Log("always")
	}
	time.Sleep(2 * time.Second)
}
`
	findings := AnalyzeAIQuality("pkg/sample_test.go", "go", badGoTest, 150)
	got := map[string]bool{}
	for _, f := range findings {
		got[f.Rule] = true
	}
	for _, want := range []string{"test-empty-body", "test-tautological-assertion", "test-sleepy-wait"} {
		if !got[want] {
			t.Errorf("expected rule %q on bad Go test, got findings: %+v", want, findings)
		}
	}

	cleanGoTest := `package sample

import "testing"

func TestAdd(t *testing.T) {
	got := 2 + 2
	if got != 4 {
		t.Fatalf("expected 4, got %d", got)
	}
}
`
	if clean := AnalyzeAIQuality("pkg/clean_test.go", "go", cleanGoTest, 150); len(clean) != 0 {
		t.Errorf("expected 0 findings on clean Go test, got: %+v", clean)
	}

	// Verify signature-aware go-return-nil-on-error:
	// `return nil, err` and non-error helper `return nil` must NOT fire;
	// `return nil, nil` inside an error-returning function MUST fire.
	goErrSrc := `package sample

func goodPropagate() (*int, error) {
	err := doWork()
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func goodHelper() *int {
	err := doWork()
	if err != nil {
		return nil
	}
	return nil
}

func badSwallow() (*int, error) {
	err := doWork()
	if err != nil {
		return nil, nil
	}
	return nil, nil
}
`
	errFindings := AnalyzeAIQuality("pkg/err.go", "go", goErrSrc, 150)
	if len(errFindings) != 1 || errFindings[0].Rule != "go-return-nil-on-error" {
		t.Errorf("expected exactly 1 go-return-nil-on-error finding, got: %+v", errFindings)
	}

	// Verify native go-errorf-without-wrap catches %v/%s without %w and allows %w.
	wrapSrc := `package sample
import "fmt"
func badWrap(err error) error { return fmt.Errorf("failed: %v", err) }
func goodWrap(err error) error { return fmt.Errorf("failed: %w", err) }
`
	wrapFindings := AnalyzeAIQuality("pkg/wrap.go", "go", wrapSrc, 150)
	if len(wrapFindings) != 1 || wrapFindings[0].Rule != "go-errorf-without-wrap" {
		t.Errorf("expected exactly 1 go-errorf-without-wrap finding, got: %+v", wrapFindings)
	}

	// Verify Go test delegating assertions to helper(t, ...), multiline Python test def, and TS expectTypeOf produce 0 false positives.
	goHelperTest := "package p\nimport \"testing\"\nfunc TestWithHelper(t *testing.T) {\n\tcheckRequests(t, \"/a\")\n}\n"
	if got := AnalyzeAIQuality("pkg/h_test.go", "go", goHelperTest, 150); len(got) != 0 {
		t.Errorf("expected 0 findings for Go helper-delegated test, got: %+v", got)
	}
	pyMultilineTest := "def test_multiline(\n    arg: str,\n) -> None:\n    assert len(arg) > 0\n"
	if got := AnalyzeAIQuality("tests/test_multi.py", "python", pyMultilineTest, 150); len(got) != 0 {
		t.Errorf("expected 0 findings for multiline Python test def, got: %+v", got)
	}
	tsTypeTest := "it('infers type', () => {\n  expectTypeOf<string>().toEqualTypeOf<string>()\n})\n"
	if got := AnalyzeAIQuality("src/types.test.ts", "typescript", tsTypeTest, 150); len(got) != 0 {
		t.Errorf("expected 0 findings for TS expectTypeOf test, got: %+v", got)
	}
}

func TestAnalyzeAIQualityPythonAndTypeScript(t *testing.T) {
	badPy := `def compute_invoice(order_id):
    raise NotImplementedError("TODO")

def test_broken():
    assert True
`
	pyFindings := AnalyzeAIQuality("tests/test_invoice.py", "python", badPy, 150)
	pyRules := map[string]bool{}
	for _, f := range pyFindings {
		pyRules[f.Rule] = true
	}
	if !pyRules["test-tautological-assertion"] {
		t.Errorf("expected test-tautological-assertion on Python test, got %+v", pyFindings)
	}

	badPyProd := `def charge(user):
    pass
`
	prodFindings := AnalyzeAIQuality("billing/charge.py", "python", badPyProd, 150)
	if len(prodFindings) == 0 || prodFindings[0].Rule != "hollow-stub-body" {
		t.Errorf("expected hollow-stub-body on Python stub, got %+v", prodFindings)
	}

	badTS := `export function save(x: string) {
  try {
    doWrite(x);
  } catch (err) {
    return { ok: true };
  }
}
`
	tsFindings := AnalyzeAIQuality("src/save.ts", "typescript", badTS, 150)
	foundFakeSuccess := false
	for _, f := range tsFindings {
		if f.Rule == "failure-as-success" {
			foundFakeSuccess = true
		}
	}
	if !foundFakeSuccess {
		t.Errorf("expected failure-as-success on TS catch block, got %+v", tsFindings)
	}
}

func TestDirectivesBoundariesAndCustomRules(t *testing.T) {
	known := map[string]bool{"hollow-stub-body": true}
	src := `package p
// lint-excepiton: hollow-stub-body reason: typo
// lint-exception: hollow-stub-body reason: intentional interface hook
func Stub() {
	panic("TODO")
}
`
	exs, dirFindings := ParseDirectives("p/stub.go", "go", src, known)
	if len(dirFindings) != 1 || dirFindings[0].Rule != "unknown-lint-directive" {
		t.Fatalf("expected 1 unknown-lint-directive, got %+v", dirFindings)
	}
	if len(exs) != 1 || exs[0].RuleID != "hollow-stub-body" {
		t.Fatalf("expected 1 valid exception, got %+v", exs)
	}

	pack := &types.BoundaryPack{
		SchemaVersion: 1,
		Rules: []types.BoundaryRule{
			{
				ID:            "domain-no-http",
				Language:      "go",
				Severity:      types.SeverityError,
				From:          []string{"internal/domain/**"},
				ExcludeFrom:   []string{"**/*_test.go"},
				ForbidImports: []string{"net/http"},
				Message:       "Keep domain free of net/http.",
			},
		},
	}
	goFile := "package domain\nimport \"net/http\"\nvar _ = http.StatusOK\n"
	bHits := CheckBoundaries(pack, "internal/domain/order.go", "go", goFile)
	if len(bHits) != 1 || bHits[0].Rule != "layer-import-boundary" {
		t.Fatalf("expected boundary violation, got %+v", bHits)
	}
	if skipped := CheckBoundaries(pack, "internal/domain/order_test.go", "go", goFile); len(skipped) != 0 {
		t.Fatalf("expected excluded test file to pass, got %+v", skipped)
	}

	// Custom rule pack + fixture self-test.
	tmp := t.TempDir()
	rulesDir := filepath.Join(tmp, ".mp-lint", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ruleYAML := `schema_version: 1
rules:
  - id: no-console-log
    kind: regex
    severity: error
    languages: [typescript]
    pattern: '\bconsole\.log\('
    message: "No console.log."
    examples:
      valid:
        - 'logger.info("ok")'
      invalid:
        - 'console.log("debug")'
`
	if err := os.WriteFile(filepath.Join(rulesDir, "custom.yml"), []byte(ruleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	compiled, err := LoadCustomRules([]string{rulesDir})
	if err != nil || len(compiled) != 1 {
		t.Fatalf("LoadCustomRules failed: %v", err)
	}
	testRes := TestCustomRules(compiled)
	if len(testRes) != 1 || !testRes[0].Passed {
		t.Fatalf("expected custom rule examples to pass, got %+v", testRes)
	}
}

func TestHardeningRegressions(t *testing.T) {
	// 1. Bare len() inside a Go test must NOT count as a real assertion.
	hollowGo := "package p\nimport \"testing\"\nfunc TestHollowLen(t *testing.T) {\n\tx := []int{1}\n\t_ = len(x)\n}\n"
	goHits := AnalyzeAIQuality("p/hollow_test.go", "go", hollowGo, 150)
	foundEmpty := false
	for _, h := range goHits {
		if h.Rule == "test-empty-body" {
			foundEmpty = true
		}
	}
	if !foundEmpty {
		t.Fatalf("expected bare len(x) Go test to fail test-empty-body, got %+v", goHits)
	}

	// 2. Anchored generated-file detection must NOT trigger on string literal "@generated".
	nonGen := "package p\nconst tag = \"@generated\"\n"
	if IsGenerated(nonGen) {
		t.Fatal("string literal @generated must not mark file as generated")
	}
	if !IsGenerated("// Code generated by mockgen. DO NOT EDIT.\npackage p\n") {
		t.Fatal("anchored Go Code generated header should be recognized")
	}

	// 3. Tab-indented Python sibling functions must not merge into one span.
	tabPy := "def a():\n\treturn 1\n\ndef b():\n\tpass\n"
	pyHits := AnalyzeAIQuality("pkg/mod.py", "python", tabPy, 150)
	foundStub := false
	for _, h := range pyHits {
		if h.Rule == "hollow-stub-body" {
			foundStub = true
		}
	}
	if !foundStub {
		t.Fatalf("expected tab-indented Python sibling stub to trigger hollow-stub-body, got %+v", pyHits)
	}

	// 4. Scoped custom rule with paths: must still test its examples.
	tmp := t.TempDir()
	rulesDir := filepath.Join(tmp, "rules")
	if err := os.MkdirAll(rulesDir, 0o750); err != nil {
		t.Fatal(err)
	}
	scopedYAML := "schema_version: 1\nrules:\n  - id: scoped-no-todo\n    kind: regex\n    severity: error\n    languages: [go]\n    paths: ['backend/**/*.go']\n    pattern: 'FIXME_NOW'\n    message: 'No FIXME_NOW'\n    examples:\n      valid: ['ok := 1']\n      invalid: ['x := \"FIXME_NOW\"']\n"
	if err := os.WriteFile(filepath.Join(rulesDir, "scoped.yml"), []byte(scopedYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	compiled, err := LoadCustomRules([]string{rulesDir})
	if err != nil {
		t.Fatalf("LoadCustomRules failed: %v", err)
	}
	res := TestCustomRules(compiled)
	if len(res) != 1 || !res[0].Passed {
		t.Fatalf("expected scoped custom rule examples to pass, got %+v", res)
	}

	// 5. Symlink escape outside repository root must be rejected by scanner.
	repo := t.TempDir()
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "leak.go")
	if err := os.WriteFile(secretFile, []byte("package p\nfunc Bad() { panic(\"TODO\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(repo, "link.go")); err != nil {
		t.Fatal(err)
	}
	canonRepo, _ := filepath.EvalSymlinks(repo)
	if isSafeRepoPath(repo, canonRepo, "link.go") {
		t.Fatal("expected symlink escaping repo root to be rejected")
	}

	// 6. Python PEP 420 namespace package (google.cloud.storage -> google-cloud-storage).
	cat := &ImportCatalog{
		RepoRoot:      repo,
		HasPyManifest: true,
		PyDeclared:    map[string]bool{"google_cloud_storage": true},
	}
	nsHits := CheckHallucinatedImports(cat, "app.py", "python", "from google.cloud.storage import Client\n")
	if len(nsHits) != 0 {
		t.Fatalf("expected namespace package google.cloud.storage to match google-cloud-storage, got %+v", nsHits)
	}
}

func TestIsGeneratedHeaderDetection(t *testing.T) {
	const apacheBlockHeader = `/*
 * Copyright 2025 Example Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
`
	slashHeader20 := strings.Repeat("// Copyright 2025 Example Authors. License text line.\n", 20)
	hashHeader20 := strings.Repeat("# Copyright 2025 Example Authors. License text line.\n", 20)
	sqlHeader20 := strings.Repeat("-- Copyright 2025 Example Authors. License text line.\n", 20)
	oversizedHeader := strings.Repeat("// license comment line\n", maxGeneratedHeaderLines)

	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{
			name:    "kitex pb.go with 15-line Apache 2.0 block license and line 17 marker",
			content: apacheBlockHeader + "\n// Code generated by Kitex v0.16.3. DO NOT EDIT.\n\npackage page\n",
			want:    true,
		},
		{
			name:    "go file with 20-line slash license header",
			content: slashHeader20 + "\n// Code generated by protoc-gen-go. DO NOT EDIT.\npackage p\n",
			want:    true,
		},
		{
			name:    "python file with 20-line hash license header",
			content: hashHeader20 + "\n# Generated by the protocol buffer compiler.  DO NOT EDIT!\nx = 1\n",
			want:    true,
		},
		{
			name:    "sql file with 20-line dash license header",
			content: sqlHeader20 + "\n-- DO NOT EDIT. This file was autogenerated by sqlc.\nSELECT 1;\n",
			want:    true,
		},
		{
			name:    "block comment containing @generated continuation line",
			content: "/*\n * Copyright 2025\n *\n * @generated\n */\nexport const v = 1;\n",
			want:    true,
		},
		{
			name:    "utf8 bom and crlf with apache license header",
			content: "\uFEFF" + strings.ReplaceAll(apacheBlockHeader+"\n// Code generated by Kitex v0.16.3. DO NOT EDIT.\npackage page\n", "\n", "\r\n"),
			want:    true,
		},
		{
			name:    "single-line block comment followed by generated line comment",
			content: "/* license */ // Code generated by mockgen. DO NOT EDIT.\npackage p\n",
			want:    true,
		},
		{
			name:    "non-generated marker after package statement",
			content: "package p\n// Code generated by foo. DO NOT EDIT.\n",
			want:    false,
		},
		{
			name:    "non-generated string literal @generated",
			content: "package p\nconst tag = \"@generated\"\n",
			want:    false,
		},
		{
			name:    "non-generated single-line block comment followed by code on same line",
			content: "/* license */ package p\n// Code generated by foo. DO NOT EDIT.\n",
			want:    false,
		},
		{
			name:    "non-generated multiline block comment followed by code on closing line",
			content: "/*\n * Copyright 2025\n */ package p\n// Code generated by foo. DO NOT EDIT.\n",
			want:    false,
		},
		{
			name:    "non-generated doc comment mentioning @generated mid-sentence",
			content: "/*\n * This package detects @generated headers.\n */\npackage p\n",
			want:    false,
		},
		{
			name:    "non-generated marker beyond header line bound",
			content: oversizedHeader + "// Code generated by foo. DO NOT EDIT.\npackage p\n",
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsGenerated(tc.content); got != tc.want {
				t.Fatalf("IsGenerated() = %v, want %v", got, tc.want)
			}
		})
	}
}
