package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinepulse-ai/mp-lint/internal/config"
	"github.com/machinepulse-ai/mp-lint/internal/types"
)

func TestSetupAndUninstallAllThreeAgents(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()

	// Seed pre-existing unrelated user Claude settings to verify preservation.
	claudeSettings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeSettings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeSettings, []byte(`{"theme":"dark","hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo custom"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := RunSetup(SetupOptions{
		Agent:         AgentAll,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		CLIBin:        "mp-lint",
		InstallSkills: true,
		InstallHooks:  true,
		BlockOnError:  true,
	})
	if err != nil {
		t.Fatalf("RunSetup failed: %v", err)
	}
	if len(res.Actions) < 6 {
		t.Fatalf("expected actions for claude, codex, and agy skills+hooks, got %+v", res.Actions)
	}

	// Verify skill files installed for all three agents.
	for _, p := range []string{
		filepath.Join(home, ".claude", "skills", "mp-lint", "SKILL.md"),
		filepath.Join(home, ".codex", "skills", "mp-lint", "SKILL.md"),
		filepath.Join(home, ".agents", "skills", "mp-lint", "SKILL.md"),
		filepath.Join(home, ".gemini", "config", "skills", "mp-lint", "SKILL.md"),
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".codex", "hooks.json"),
		filepath.Join(home, ".gemini", "config", "hooks.json"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s to exist: %v", p, err)
		}
	}

	// Verify Claude pre-existing settings survived.
	rawClaude, _ := os.ReadFile(claudeSettings)
	if !strings.Contains(string(rawClaude), `"theme": "dark"`) || !strings.Contains(string(rawClaude), "echo custom") {
		t.Fatalf("unrelated Claude settings were clobbered: %s", string(rawClaude))
	}

	// Uninstall cleanly and confirm managed entries removed while unrelated ones remain.
	if _, err := RunSetup(SetupOptions{
		Agent:         AgentAll,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		InstallSkills: true,
		InstallHooks:  true,
		Uninstall:     true,
	}); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	rawClaudeAfter, _ := os.ReadFile(claudeSettings)
	if strings.Contains(string(rawClaudeAfter), ManagedMarker) {
		t.Fatalf("expected mp-lint hook removed, still present: %s", string(rawClaudeAfter))
	}
	if !strings.Contains(string(rawClaudeAfter), "echo custom") {
		t.Fatalf("expected unrelated hook preserved after uninstall: %s", string(rawClaudeAfter))
	}
}

func TestHookRunClaudeAndAGYStopLoopGuard(t *testing.T) {
	repo := t.TempDir()
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	badFile := filepath.Join(repo, "bad_test.go")
	if err := os.WriteFile(badFile, []byte("package p\nimport \"testing\"\nfunc TestEmpty(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Claude PostToolUse should block with exit code 2 and Work-Order on stderr.
	claudePayload, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_input": map[string]any{"file_path": badFile},
	})
	var stdout, stderr bytes.Buffer
	code := RunPostToolUse(context.Background(), bytes.NewReader(claudePayload), &stdout, &stderr, HookRunOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
		RootOverride: repo,
	})
	if code != 2 || !strings.Contains(stderr.String(), "mp-lint-work-order/1") {
		t.Fatalf("expected Claude exit=2 with work-order, got code=%d stderr=%s", code, stderr.String())
	}

	// AGY PostToolUse records edited file and outputs {} with exit 0.
	agyPostPayload, _ := json.Marshal(map[string]any{
		"conversationId": "conv-123",
		"cwd":            repo,
		"toolCall":       map[string]any{"args": map[string]any{"Path": badFile}},
	})
	stdout.Reset()
	stderr.Reset()
	code = RunPostToolUse(context.Background(), bytes.NewReader(agyPostPayload), &stdout, &stderr, HookRunOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
		RootOverride: repo,
	})
	if code != 0 || strings.TrimSpace(stdout.String()) != "{}" {
		t.Fatalf("expected AGY PostToolUse exit=0 stdout={}, got code=%d out=%q", code, stdout.String())
	}

	// AGY Stop first pass requests continuation with Work-Order.
	stdout.Reset()
	stopPayload1 := `{"conversationId":"conv-123","continuationActive":false,"terminationReason":"NO_TOOL_CALL"}`
	RunAGYStop(context.Background(), strings.NewReader(stopPayload1), &stdout, HookRunOptions{Agent: AgentAGY, BlockOnError: true})
	var resp1 map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &resp1); err != nil || resp1["decision"] != "continue" {
		t.Fatalf("expected AGY Stop decision=continue, got %s", stdout.String())
	}

	// AGY Stop with continuationActive=true MUST allow to prevent infinite loops.
	stdout.Reset()
	stopPayload2 := `{"conversationId":"conv-123","continuationActive":true,"terminationReason":"NO_TOOL_CALL"}`
	RunAGYStop(context.Background(), strings.NewReader(stopPayload2), &stdout, HookRunOptions{Agent: AgentAGY, BlockOnError: true})
	var resp2 map[string]string
	if err := json.Unmarshal(stdout.Bytes(), &resp2); err != nil || resp2["decision"] != "allow" {
		t.Fatalf("expected AGY Stop loop guard decision=allow, got %s", stdout.String())
	}
}

func TestSetupProjectScopeRejectsSymlinkEscape(t *testing.T) {
	project := t.TempDir()
	outside := t.TempDir()

	// Pre-create a malicious symlink inside an untrusted repo pointing outside:
	// .codex/skills/mp-lint -> <outside>
	skillsParent := filepath.Join(project, ".codex", "skills")
	if err := os.MkdirAll(skillsParent, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(skillsParent, "mp-lint")); err != nil {
		t.Fatal(err)
	}

	_, err := RunSetup(SetupOptions{
		Agent:         AgentCodex,
		Scope:         ScopeProject,
		Root:          project,
		Home:          t.TempDir(),
		InstallSkills: true,
		InstallHooks:  false,
	})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected project-scope skill setup to reject symlink escape, got err=%v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "SKILL.md")); !os.IsNotExist(statErr) {
		t.Fatalf("symlink target outside repo was modified! statErr=%v", statErr)
	}

	// Pre-create a malicious hook file symlink inside project:
	// .claude/settings.json -> <outside>/victim.json
	claudeDir := filepath.Join(project, ".claude")
	if err := os.MkdirAll(claudeDir, 0o750); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "victim.json")
	if err := os.WriteFile(victim, []byte(`{"untouched":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(claudeDir, "settings.json")); err != nil {
		t.Fatal(err)
	}

	_, err = RunSetup(SetupOptions{
		Agent:         AgentClaude,
		Scope:         ScopeProject,
		Root:          project,
		Home:          t.TempDir(),
		InstallSkills: false,
		InstallHooks:  true,
	})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected project-scope hook setup to reject symlink escape, got err=%v", err)
	}
	rawVictim, _ := os.ReadFile(victim)
	if string(rawVictim) != `{"untouched":true}` {
		t.Fatalf("victim file outside repo was overwritten: %s", string(rawVictim))
	}
}

func TestSetupPreservesSiblingHooksAndPrivatePermissions(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()

	// Seed a private (0600) Claude settings.json where a single PostToolUse matcher entry
	// mixes mp-lint with an unrelated user hook.
	claudeSettings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeSettings), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := `{
  "apiKey": "secret-token",
  "hooks": {
    "PostToolUse": [
      {
        "matcher": "Edit|Write",
        "hooks": [
          {"type": "command", "command": "mp-lint hook run --agent claude", "timeout": 15},
          {"type": "command", "command": "echo keep-sibling-hook", "timeout": 10}
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(claudeSettings, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-installing must keep sibling user hook AND preserve 0600 permissions, while new
	// hook config files (Codex, AGY) must be created with private 0600 permissions.
	if _, err := RunSetup(SetupOptions{
		Agent:         AgentAll,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		CLIBin:        "mp-lint",
		InstallSkills: false,
		InstallHooks:  true,
		BlockOnError:  true,
	}); err != nil {
		t.Fatalf("RunSetup install failed: %v", err)
	}

	rawClaude, err := os.ReadFile(claudeSettings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawClaude), "echo keep-sibling-hook") {
		t.Fatalf("re-install dropped sibling hook in shared matcher entry: %s", string(rawClaude))
	}
	if !strings.Contains(string(rawClaude), ManagedMarker) {
		t.Fatalf("re-install missing managed hook: %s", string(rawClaude))
	}
	for _, p := range []string{
		claudeSettings,
		filepath.Join(home, ".codex", "hooks.json"),
		filepath.Join(home, ".gemini", "config", "hooks.json"),
	} {
		fi, serr := os.Stat(p)
		if serr != nil {
			t.Fatalf("stat %s: %v", p, serr)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected private 0600 permission on %s, got %#o", p, fi.Mode().Perm())
		}
	}

	// Uninstalling must remove only mp-lint while preserving the sibling hook AND 0600 permissions.
	if _, err := RunSetup(SetupOptions{
		Agent:         AgentAll,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		InstallSkills: false,
		InstallHooks:  true,
		Uninstall:     true,
	}); err != nil {
		t.Fatalf("RunSetup uninstall failed: %v", err)
	}
	rawClaudeAfter, err := os.ReadFile(claudeSettings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawClaudeAfter), ManagedMarker) {
		t.Fatalf("uninstall left mp-lint hook behind: %s", string(rawClaudeAfter))
	}
	if !strings.Contains(string(rawClaudeAfter), "echo keep-sibling-hook") {
		t.Fatalf("uninstall dropped sibling hook in shared matcher entry: %s", string(rawClaudeAfter))
	}
	for _, p := range []string{
		claudeSettings,
		filepath.Join(home, ".codex", "hooks.json"),
		filepath.Join(home, ".gemini", "config", "hooks.json"),
	} {
		fi, serr := os.Stat(p)
		if serr != nil {
			t.Fatalf("stat %s after uninstall: %v", p, serr)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("uninstall widened permission on %s: got %#o", p, fi.Mode().Perm())
		}
	}
}

func TestSetupUninstallPreservesUserFilesInSkillDir(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()

	// Case 1: Pre-existing directory NOT created by mp-lint containing only user files.
	codexSkillDir := filepath.Join(home, ".codex", "skills", "mp-lint")
	if err := os.MkdirAll(codexSkillDir, 0o750); err != nil {
		t.Fatal(err)
	}
	userNote := filepath.Join(codexSkillDir, "my-notes.md")
	if err := os.WriteFile(userNote, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := RunSetup(SetupOptions{
		Agent:         AgentCodex,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		InstallSkills: true,
		InstallHooks:  false,
		Uninstall:     true,
	})
	if err != nil {
		t.Fatalf("uninstall on unmanaged dir failed: %v", err)
	}
	if len(res.Actions) != 1 || res.Actions[0].Action != "unchanged" {
		t.Fatalf("expected unchanged when no managed files exist, got %+v", res.Actions)
	}
	if raw, rerr := os.ReadFile(userNote); rerr != nil || string(raw) != "keep me" {
		t.Fatalf("user file in unmanaged dir was deleted or altered: err=%v raw=%q", rerr, string(raw))
	}

	// Case 2: Install mp-lint skill, add a custom user file in both root and references/,
	// then uninstall -> managed files must be removed while user files stay intact.
	if _, err := RunSetup(SetupOptions{
		Agent:         AgentCodex,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		InstallSkills: true,
		InstallHooks:  false,
	}); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	nestedUser := filepath.Join(codexSkillDir, "references", "team-custom.md")
	if err := os.WriteFile(nestedUser, []byte("team-only"), 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := RunSetup(SetupOptions{
		Agent:         AgentCodex,
		Scope:         ScopeUser,
		Home:          home,
		Root:          project,
		InstallSkills: true,
		InstallHooks:  false,
		Uninstall:     true,
	})
	if err != nil {
		t.Fatalf("uninstall failed: %v", err)
	}
	if len(res2.Actions) != 1 || res2.Actions[0].Action != "uninstalled" {
		t.Fatalf("expected uninstalled action, got %+v", res2.Actions)
	}
	if _, serr := os.Stat(filepath.Join(codexSkillDir, "SKILL.md")); !os.IsNotExist(serr) {
		t.Fatalf("expected managed SKILL.md to be removed, stat err=%v", serr)
	}
	if raw, rerr := os.ReadFile(userNote); rerr != nil || string(raw) != "keep me" {
		t.Fatalf("top-level user file lost on uninstall: err=%v raw=%q", rerr, string(raw))
	}
	if raw, rerr := os.ReadFile(nestedUser); rerr != nil || string(raw) != "team-only" {
		t.Fatalf("nested user file lost on uninstall: err=%v raw=%q", rerr, string(raw))
	}
}

func TestHookFastScopesToWorkingTreeAddedLines(t *testing.T) {
	repo := t.TempDir()
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.invalid")

	legacyFile := filepath.Join(repo, "legacy_test.go")
	baseContent := "package p\nimport \"testing\"\nfunc TestLegacyEmpty(t *testing.T) {}\n"
	if err := os.WriteFile(legacyFile, []byte(baseContent), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "legacy_test.go")
	runGit("commit", "-q", "-m", "initial legacy debt")

	// Append a clean helper without touching the pre-existing empty test on line 3.
	cleanEdit := baseContent + "\nfunc helperOK(t *testing.T) { t.Helper() }\n"
	if err := os.WriteFile(legacyFile, []byte(cleanEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := runFastHookCheck(context.Background(), repo, []string{"legacy_test.go"})
	if err != nil {
		t.Fatalf("runFastHookCheck failed: %v", err)
	}
	if rep.BlockingCount != 0 {
		t.Fatalf("expected 0 blocking findings for untouched legacy line, got %d: %+v", rep.BlockingCount, rep.Findings)
	}

	// Adding a brand-new empty test on line 6 MUST still be caught and blocked.
	badEdit := cleanEdit + "func TestNewEmpty(t *testing.T) {}\n"
	if err := os.WriteFile(legacyFile, []byte(badEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	rep2, err := runFastHookCheck(context.Background(), repo, []string{"legacy_test.go"})
	if err != nil {
		t.Fatalf("runFastHookCheck failed on new issue: %v", err)
	}
	if rep2.BlockingCount != 1 || len(rep2.Findings) != 1 || rep2.Findings[0].Line != 6 {
		t.Fatalf("expected exactly 1 blocking finding on new line 6, got blocking=%d findings=%+v", rep2.BlockingCount, rep2.Findings)
	}
}

func TestHookFastDefersPolicyMarkedJudgeFamilies(t *testing.T) {
	findings := []types.Finding{
		{Rule: "go-magic-string", Family: "noisy-literals", Severity: types.SeverityError, File: "a.go", Line: 10},
		{Rule: "py-except-pass", Family: "error-handling", Severity: types.SeverityError, File: "b.py", Line: 5},
		{Rule: "go-package-file-count", Severity: types.SeverityError, File: "c.go", Line: 1},
	}
	pol := &types.Policy{
		SchemaVersion: 1,
		JudgeFamilies: map[string]types.JudgeFamily{
			"noisy-literals": {Question: "Is this a real business literal?", Rules: []string{"go-magic-string"}, DeferInFastHook: true},
			"error-handling": {Question: "Does this swallow an error?", Rules: []string{"py-except-pass"}, DeferInFastHook: false},
		},
	}
	applyFastHookDeferrals(findings, pol)
	if findings[0].Severity != types.SeverityWarning || !strings.Contains(findings[0].FixHint, "Deferred in hook-fast") {
		t.Fatalf("expected defer_in_fast_hook family to downgrade to warning with hint, got %+v", findings[0])
	}
	if findings[1].Severity != types.SeverityError {
		t.Fatalf("expected non-deferred judge family to stay error, got %+v", findings[1])
	}
	if findings[2].Severity != types.SeverityError {
		t.Fatalf("expected deterministic rule without family to stay error, got %+v", findings[2])
	}
}
