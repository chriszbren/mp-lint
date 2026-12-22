package analyzer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/machinepulse-ai/mp-lint/internal/types"
)

func TestEngineeringRulesGoModAndGo(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/demo\n\ngo 1.25\n\nreplace (\n\texample.com/other => ../local-other\n)\n",
		"pkg/constants.go": `package pkg

const SharedHeaderName = "X-Custom-Session"

func Handle() string { return "ok" }
`,
		"pkg/service.go": `package pkg

import (
	bad_alias "fmt"
	"strings"
)

func HandleV2() string {
	_ = bad_alias.Sprint("a")
	a := "X-Custom-Session"
	b := "repeated_token_value"
	c := "repeated_token_value"
	d := "repeated_token_value"
	return strings.Join([]string{a, b, c, d}, ",")
}
`,
		"pkg/service_test.go": `package pkg

import (
	"strings"
	"testing"
)

func TestBrittleContains(t *testing.T) {
	out := "hello world foo bar"
	if !strings.Contains(out, "hello") || !strings.Contains(out, "world") ||
		!strings.Contains(out, "foo") || !strings.Contains(out, "bar") {
		t.Fatal("missing")
	}
}
`,
		"migrations/001_init.sql": `-- create table without pk or timestamps
CREATE TABLE demo_items (
  name TEXT NOT NULL CHECK (length(name) > 2),
  parent_id BIGINT REFERENCES parent_items(id)
);
`,
	}
	var rels []string
	added := make(map[string]map[int]bool)
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		rels = append(rels, rel)
		added[rel] = nil
	}

	pol := &types.Policy{
		SchemaVersion:      1,
		NoiseBelowPermille: map[string]int{"default": 150},
		GateOverrides: map[string]string{
			"sql-foreign-key":    "error",
			"sql-business-check": "error",
		},
		RuleParams: types.RuleParams{
			GoPackageMaxFiles:      1,
			TestStringsContainsMax: 4,
			LiteralRepeatThreshold: 3,
		},
	}

	res, err := RunDetailed(context.Background(), Options{
		Root:       dir,
		Files:      rels,
		AddedLines: added,
		Policy:     pol,
	})
	if err != nil {
		t.Fatalf("RunDetailed failed: %v", err)
	}

	got := make(map[string]bool)
	for _, f := range res.Findings {
		got[f.Rule] = true
	}
	expected := []string{
		"go-mod-local-replace",
		"go-import-alias-case",
		"go-test-strings-contains-chain",
		"go-package-file-count",
		"literal-duplicates-constant",
		"literal-repeated-in-change",
		"identifier-v2-beside-original",
		"sql-table-primary-key",
		"sql-table-timestamps",
		"sql-foreign-key",
		"sql-business-check",
	}
	for _, want := range expected {
		if !got[want] {
			t.Errorf("expected finding for rule %q; got rules=%v", want, got)
		}
	}
}

func TestKnownExternalRulesPreventsFalseUnknownDirective(t *testing.T) {
	dir := t.TempDir()
	src := `package demo

// lint-exception: S1 operator watermark query intentionally scans narrow partition
func Query() string {
	// lint-exception: definitely-fake-rule should still be rejected
	return "ok"
}
`
	rel := "demo.go"
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := RunDetailed(context.Background(), Options{
		Root:               dir,
		Files:              []string{rel},
		KnownExternalRules: []string{"S1"},
	})
	if err != nil {
		t.Fatalf("RunDetailed failed: %v", err)
	}

	var unknownLines []int
	for _, f := range res.Findings {
		if f.Rule == "unknown-lint-directive" {
			unknownLines = append(unknownLines, f.Line)
		}
	}
	if len(unknownLines) != 1 || unknownLines[0] != 5 {
		t.Fatalf("expected only line 5 unknown-lint-directive (S1 accepted); got lines=%v findings=%+v", unknownLines, res.Findings)
	}
}

func TestExternalPluginProtocolAndFailClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test skipped on windows")
	}
	dir := t.TempDir()
	src := `package demo

const MaxItems = 500 // lint-exception: custom-limit documented protocol cap
const OtherLimit = 900
`
	if err := os.WriteFile(filepath.Join(dir, "limit.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	pluginDir := t.TempDir()
	goodPlugin := filepath.Join(pluginDir, "good-plugin.sh")
	goodScript := `#!/bin/sh
cat >/dev/null
cat <<'JSON'
{
  "schema_version": 1,
  "plugin": "demo-limits",
  "declared_rules": ["custom-limit"],
  "self_filtered": true,
  "findings": [
    {"rule": "custom-limit", "severity": "error", "file": "limit.go", "line": 3, "message": "limit on line 3"},
    {"rule": "custom-limit", "severity": "error", "file": "limit.go", "line": 4, "message": "limit on line 4"}
  ]
}
JSON
`
	if err := os.WriteFile(goodPlugin, []byte(goodScript), 0o700); err != nil {
		t.Fatal(err)
	}

	res, err := RunDetailed(context.Background(), Options{
		Root:    dir,
		Files:   []string{"limit.go"},
		Fast:    true,
		Plugins: []string{goodPlugin},
	})
	if err != nil {
		t.Fatalf("RunDetailed failed: %v", err)
	}
	if len(res.PluginErrors) != 0 {
		t.Fatalf("unexpected plugin errors: %v", res.PluginErrors)
	}
	if len(res.PluginsUsed) != 1 || res.PluginsUsed[0] != "demo-limits" {
		t.Fatalf("unexpected PluginsUsed: %v", res.PluginsUsed)
	}

	var blocking, exempt, unknownDir int
	for _, f := range res.Findings {
		if f.Rule == "unknown-lint-directive" {
			unknownDir++
		}
		if f.Rule == "custom-limit" {
			if f.File != "limit.go" {
				t.Fatalf("unexpected finding file: %+v", f)
			}
			if f.Exception != "" {
				exempt++
			} else if f.IsBlocking() {
				blocking++
			}
		}
	}
	if unknownDir != 0 {
		t.Fatalf("expected 0 unknown-lint-directive for plugin-declared rule; got %d", unknownDir)
	}
	if exempt != 1 || blocking != 1 {
		t.Fatalf("expected 1 exempt and 1 blocking custom-limit finding; got exempt=%d blocking=%d findings=%+v", exempt, blocking, res.Findings)
	}

	// Verify fail-closed schema validation rejects path traversal and invalid severity.
	malformedPlugin := filepath.Join(pluginDir, "malformed-plugin.sh")
	malformedScript := `#!/bin/sh
cat >/dev/null
cat <<'JSON'
{
  "schema_version": 1,
  "plugin": "bad-schema",
  "findings": [
    {"rule": "custom-limit", "severity": "critical", "file": "limit.go", "line": 1, "message": "bad sev"},
    {"rule": "custom-limit", "severity": "error", "file": "../escape.go", "line": 1, "message": "traversal"}
  ]
}
JSON
`
	if err := os.WriteFile(malformedPlugin, []byte(malformedScript), 0o700); err != nil {
		t.Fatal(err)
	}
	malRes, err := RunDetailed(context.Background(), Options{
		Root:    dir,
		Files:   []string{"limit.go"},
		Plugins: []string{malformedPlugin},
	})
	if err != nil {
		t.Fatalf("RunDetailed unexpected err: %v", err)
	}
	if len(malRes.PluginErrors) != 2 {
		t.Fatalf("expected 2 fail-closed schema errors (invalid severity + traversal), got %v", malRes.PluginErrors)
	}

	// Verify fail-closed behavior on broken plugin.
	badPlugin := filepath.Join(pluginDir, "bad-plugin.sh")
	if err := os.WriteFile(badPlugin, []byte("#!/bin/sh\necho 'boom' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	badRes, err := RunDetailed(context.Background(), Options{
		Root:    dir,
		Files:   []string{"limit.go"},
		Plugins: []string{badPlugin},
	})
	if err != nil {
		t.Fatalf("RunDetailed unexpected fatal err: %v", err)
	}
	if len(badRes.PluginErrors) == 0 || !strings.Contains(badRes.PluginErrors[0], "bad-plugin.sh") {
		t.Fatalf("expected fail-closed plugin error, got %v", badRes.PluginErrors)
	}
}

func TestRepeatedLiteralSkipsTSXImportsExportsAndGoImportBlocks(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"web/a.tsx": `import {
  Alpha,
  Beta,
} from "./contract";
import type {
  ButtonProps,
} from "@acme/ui/semi";
export {
  Alpha,
} from "./contract";
export * from "./constants";
const lazyA = () => import("./constants");
const modA = require("./constants");
export function renderA(status: string) {
  if (status === "pending_review") return "pending_review";
  return status;
}
`,
		"web/b.tsx": `import {
  Gamma,
} from "./contract";
import {
  Tag,
} from "@acme/ui/semi";
export type {
  Delta,
} from "./contract";
export function renderB(status: string) {
  return status === "pending_review" ? "ok" : "no";
}
`,
		"web/c.tsx": `import {
  Epsilon,
} from "./contract";
import {
  Modal,
} from "@acme/ui/semi";
export function renderC() {
  return "pending_review";
}
`,
		"pkg/a.go": `package sample

import (
	"github.com/example/shared/contract"
)

var _ = contract.Version
`,
		"pkg/b.go": `package sample

import (
	"github.com/example/shared/contract"
)

var _ = contract.Version
`,
		"pkg/c.go": `package sample

import (
	"github.com/example/shared/contract"
)

var _ = contract.Version
`,
	}

	validTargets := make([]string, 0, len(files))
	addedLines := make(map[string]map[int]bool, len(files))
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		validTargets = append(validTargets, rel)
		lineSet := make(map[int]bool)
		for i := range strings.Split(content, "\n") {
			lineSet[i+1] = true
		}
		addedLines[rel] = lineSet
	}

	findings := AnalyzeEngineeringBatch(dir, dir, validTargets, files, addedLines, nil)
	var repeated []string
	for _, f := range findings {
		if f.Rule == "literal-repeated-in-change" {
			repeated = append(repeated, f.Message)
		}
	}
	if len(repeated) != 1 || !strings.Contains(repeated[0], `"pending_review"`) {
		t.Fatalf("expected only business literal pending_review to trigger literal-repeated-in-change, got: %v", repeated)
	}
}

func TestBuildImportCatalogDiscoversNestedMonorepoManifests(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"frontend/apps/web/package.json": `{
  "name": "@acme/web",
  "dependencies": {
    "lucide-react": "^0.500.0",
    "@tanstack/react-query": "^5.0.0"
  }
}`,
		"frontend/packages/ui/package.json": `{
  "name": "@acme/ui"
}`,
		"frontend/apps/web/tsconfig.json": `{
  "compilerOptions": {
    "paths": {
      "@/*": ["./src/*"]
    }
  }
}`,
		"services/worker/pyproject.toml": `[project]
dependencies = ["httpx>=0.27.0"]
`,
		"frontend/apps/web/node_modules/ignored-pkg/package.json": `{
  "name": "should-be-ignored-from-node-modules"
}`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cat := BuildImportCatalog(dir)
	tsSrc := `import { Search } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { Button } from "@acme/ui";
import { api } from "@/lib/api";
import { ghost } from "should-be-ignored-from-node-modules";
import { fake } from "definitely-not-declared";
`
	tsFindings := CheckHallucinatedImports(cat, "frontend/apps/web/src/page.tsx", "tsx", tsSrc)
	gotTS := make([]string, 0, len(tsFindings))
	for _, f := range tsFindings {
		gotTS = append(gotTS, f.Message)
	}
	if len(gotTS) != 2 || !strings.Contains(strings.Join(gotTS, "\n"), "definitely-not-declared") || !strings.Contains(strings.Join(gotTS, "\n"), "should-be-ignored-from-node-modules") {
		t.Fatalf("expected only undeclared/node_modules packages to warn, got: %v", gotTS)
	}

	pySrc := "import httpx\nimport nonexistent_hallucinated_lib\n"
	pyFindings := CheckHallucinatedImports(cat, "services/worker/main.py", "python", pySrc)
	if len(pyFindings) != 1 || !strings.Contains(pyFindings[0].Message, "nonexistent_hallucinated_lib") {
		t.Fatalf("expected only nonexistent_hallucinated_lib to warn, got: %+v", pyFindings)
	}
}

func TestGeneratedFileWithApacheLicenseHeaderSkipped(t *testing.T) {
	dir := t.TempDir()
	const apacheHeader = `/*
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
	const repeatedBody = `package page

func GetStatus() []string {
	return []string{
		"repeated_proto_enum_label",
		"repeated_proto_enum_label",
		"repeated_proto_enum_label",
		"repeated_proto_enum_label",
	}
}
`
	generatedPB := apacheHeader + "\n// Code generated by Kitex v0.16.3. DO NOT EDIT.\n\n" + repeatedBody
	spoofedGo := "/* license */ package page\n// Code generated by foo. DO NOT EDIT.\n" + `
func FakeStatus() []string {
	return []string{
		"spoofed_repeated_literal",
		"spoofed_repeated_literal",
		"spoofed_repeated_literal",
	}
}
`
	files := map[string]string{
		"kitex_gen/page/page.pb.go": generatedPB,
		"pkg/spoofed.go":            spoofedGo,
	}

	var rels []string
	added := make(map[string]map[int]bool, len(files))
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		rels = append(rels, rel)
		lineSet := make(map[int]bool)
		for idx := range strings.Split(body, "\n") {
			lineSet[idx+1] = true
		}
		added[rel] = lineSet
	}

	ruleDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ruleDir, "magic.yml"), []byte(astGrepLiteralRules), 0o600); err != nil {
		t.Fatalf("write rule: %v", err)
	}

	pol := &types.Policy{
		SchemaVersion:      1,
		NoiseBelowPermille: map[string]int{"default": 150},
		RuleParams: types.RuleParams{
			LiteralRepeatThreshold: 3,
		},
	}

	sgBin, _ := ResolveAstGrep("")
	res, err := RunDetailed(context.Background(), Options{
		Root:          dir,
		Files:         rels,
		AddedLines:    added,
		Policy:        pol,
		AstGrepBin:    sgBin,
		ExtraRuleDirs: []string{ruleDir},
	})
	if err != nil {
		t.Fatalf("RunDetailed failed: %v", err)
	}

	var pbFindings []types.Finding
	foundSpoofedRepeat := false
	for _, f := range res.Findings {
		if f.File == "kitex_gen/page/page.pb.go" {
			pbFindings = append(pbFindings, f)
		}
		if f.File == "pkg/spoofed.go" && f.Rule == "literal-repeated-in-change" {
			foundSpoofedRepeat = true
		}
	}
	if len(pbFindings) != 0 {
		t.Fatalf("expected 0 findings for Apache-licensed generated page.pb.go, got %+v", pbFindings)
	}
	if !foundSpoofedRepeat {
		t.Fatalf("expected spoofed non-generated file to still emit literal-repeated-in-change, got %+v", res.Findings)
	}
}
