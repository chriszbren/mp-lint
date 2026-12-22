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
)

func TestExtractGitPushTargets(t *testing.T) {
	baseCWD := "/workspace/default"

	cases := []struct {
		name       string
		cmd        string
		wantCount  int
		wantDir    string
		wantBranch string
	}{
		{
			name:      "simple git push",
			cmd:       "git push -u origin HEAD",
			wantCount: 1,
			wantDir:   baseCWD,
		},
		{
			name:       "chained cd commit and push",
			cmd:        "cd /workspace/repo-a && git add -A && git commit -m \"feat: update\" && git push -u origin HEAD:dev",
			wantCount:  1,
			wantDir:    "/workspace/repo-a",
			wantBranch: "dev",
		},
		{
			name:      "git -C worktree push with env prefix",
			cmd:       "GIT_SSH_COMMAND='ssh -i key' git -C /workspace/wt push --force-with-lease origin feature/x",
			wantCount: 1,
			wantDir:   "/workspace/wt",
		},
		{
			name:      "ignore quoted echo mentioning git push",
			cmd:       `echo "please run git push origin main"`,
			wantCount: 0,
		},
		{
			name:      "ignore git commit message mentioning git push",
			cmd:       `git commit -m "add git push hard block hook"`,
			wantCount: 0,
		},
		{
			name:      "ignore heredoc body mentioning git push",
			cmd:       "cat <<'EOF'\ngit push origin main\nEOF\necho done",
			wantCount: 0,
		},
		{
			name:      "ignore shell comment mentioning git push",
			cmd:       "# git push origin dev\ngit status",
			wantCount: 0,
		},
		{
			name:      "ignore dry-run push",
			cmd:       "git push --dry-run origin HEAD",
			wantCount: 0,
		},
		{
			name:      "ignore branch deletion with --delete",
			cmd:       "git push --delete origin old-branch",
			wantCount: 0,
		},
		{
			name:      "ignore branch deletion with colon refspec",
			cmd:       "git push origin :old-branch",
			wantCount: 0,
		},
		{
			name:      "ignore tags-only push",
			cmd:       "git push --tags origin",
			wantCount: 0,
		},
		{
			name:       "do not bypass when --tags combined with explicit refspec",
			cmd:        "git push --tags origin HEAD:main",
			wantCount:  1,
			wantDir:    baseCWD,
			wantBranch: "main",
		},
		{
			name:       "detect nested bash -lc git push",
			cmd:        `bash -lc 'cd /workspace/nested && git push origin HEAD:dev'`,
			wantCount:  1,
			wantDir:    "/workspace/nested",
			wantBranch: "dev",
		},
		{
			name:       "detect nested sh -c git push",
			cmd:        `sh -c "git push origin main"`,
			wantCount:  1,
			wantDir:    baseCWD,
			wantBranch: "main",
		},
		{
			name:      "detect eval git push",
			cmd:       `eval "git push origin HEAD"`,
			wantCount: 1,
			wantDir:   baseCWD,
		},
		{
			name:       "detect bash -O extglob -c git push",
			cmd:        `bash -O extglob -o errexit -c 'git push origin HEAD:main'`,
			wantCount:  1,
			wantDir:    baseCWD,
			wantBranch: "main",
		},
		{
			name: "detect deeply nested 7-level sh -c wrappers without fail-open",
			cmd: func() string {
				s := "git push origin HEAD"
				for i := 0; i < 7; i++ {
					s = "sh -c " + shellQuoteArg(s)
				}
				return s
			}(),
			wantCount: 1,
			wantDir:   baseCWD,
		},
		{
			name:      "same nested sh -c script across two different cwds yields both targets",
			cmd:       `cd /workspace/clean && sh -c 'git push origin HEAD' && cd /workspace/dirty && sh -c 'git push origin HEAD'`,
			wantCount: 2,
			wantDir:   "/workspace/clean",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractGitPushTargets(tc.cmd, baseCWD)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d targets (%+v), want %d", len(got), got, tc.wantCount)
			}
			if tc.wantCount > 0 {
				if got[0].Dir != tc.wantDir {
					t.Fatalf("got dir %q, want %q", got[0].Dir, tc.wantDir)
				}
				if tc.wantBranch != "" && got[0].TargetBranch != tc.wantBranch {
					t.Fatalf("got targetBranch %q, want %q", got[0].TargetBranch, tc.wantBranch)
				}
			}
		})
	}
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestDetectPushBaseRefPrefersNearestRemoteBranch(t *testing.T) {
	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "a.txt")
	runGitTest(t, repo, "commit", "-m", "initial")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")

	// Advance dev 3 commits ahead of main.
	runGitTest(t, repo, "checkout", "-b", "dev")
	for _, v := range []string{"d1", "d2", "d3"} {
		if err := os.WriteFile(filepath.Join(repo, "dev.txt"), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "dev.txt")
		runGitTest(t, repo, "commit", "-m", v)
	}
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/dev", "HEAD")

	// Branch off dev -> must select origin/dev.
	runGitTest(t, repo, "checkout", "-b", "feat/dev-work")
	if err := os.WriteFile(filepath.Join(repo, "feat.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "feat.txt")
	runGitTest(t, repo, "commit", "-m", "feat")
	if got := DetectPushBaseRef(repo, ""); got != "origin/dev" {
		t.Fatalf("branch off dev selected %q, want origin/dev", got)
	}

	// Branch off main -> must select origin/main.
	runGitTest(t, repo, "checkout", "-b", "hotfix/main-work", "origin/main")
	if err := os.WriteFile(filepath.Join(repo, "fix.txt"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "fix.txt")
	runGitTest(t, repo, "commit", "-m", "fix")
	if got := DetectPushBaseRef(repo, ""); got != "origin/main" {
		t.Fatalf("branch off main selected %q, want origin/main", got)
	}
}

func TestRunPrePushHookBlocksBadAndAllowsCleanAcrossAllThreeAgents(t *testing.T) {
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "dev")
	if err := os.WriteFile(filepath.Join(repo, "ok.go"), []byte("package demo\n\nfunc Ok() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "ok.go")
	runGitTest(t, repo, "commit", "-m", "init")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/dev", "HEAD")
	runGitTest(t, repo, "checkout", "-b", "feat/prepush-test")

	// Commit a blocking violation (empty test function -> error severity in built-in AI quality rules).
	badPath := filepath.Join(repo, "empty_test.go")
	if err := os.WriteFile(badPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestEmpty(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "empty_test.go")
	runGitTest(t, repo, "commit", "-m", "add empty test")

	// 1. Claude PreToolUse must emit permissionDecision=deny on git push.
	claudeIn, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "git push -u origin HEAD"},
	})
	var out, errBuf bytes.Buffer
	code := RunPrePushHook(context.Background(), bytes.NewReader(claudeIn), &out, &errBuf, PrePushOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "empty_test.go") {
		t.Fatalf("expected Claude PreToolUse deny referencing empty_test.go, got code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}

	// 2. Codex PreToolUse must emit permissionDecision=deny on git push.
	out.Reset()
	errBuf.Reset()
	codexIn, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "git push origin HEAD"},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(codexIn), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Fatalf("expected Codex PreToolUse deny, got code=%d out=%s", code, out.String())
	}

	// 3. AGY PreToolUse must emit {"decision":"deny","reason":...} on git push.
	out.Reset()
	errBuf.Reset()
	agyIn, _ := json.Marshal(map[string]any{
		"cwd":      repo,
		"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "git push -u origin HEAD"}},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(agyIn), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || !strings.Contains(out.String(), `"decision":"deny"`) || !strings.Contains(out.String(), "empty_test.go") {
		t.Fatalf("expected AGY PreToolUse deny, got code=%d out=%s", code, out.String())
	}

	// 4. Non-push shell command must be allowed immediately even while bad commit exists.
	out.Reset()
	agyNonPush, _ := json.Marshal(map[string]any{
		"cwd":      repo,
		"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "go test ./..."}},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(agyNonPush), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected AGY allow on non-push command, got code=%d out=%s", code, out.String())
	}

	// 5. Fix and commit the bad file -> git push must now be ALLOWED across all 3 agents!
	if err := os.WriteFile(badPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestOk(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"unexpected\")\n\t}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "empty_test.go")
	runGitTest(t, repo, "commit", "-m", "fix empty test")
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(agyIn), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected AGY allow after fix, got code=%d out=%s", code, out.String())
	}
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(claudeIn), &out, &errBuf, PrePushOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
		EnableJudge:  false,
	})
	if code != 0 || strings.TrimSpace(out.String()) != "" {
		t.Fatalf("expected Claude allow (empty stdout) after fix, got code=%d out=%s", code, out.String())
	}
}

func TestRunPrePushHookScansCommittedHEADNotWorktree(t *testing.T) {
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "dev")
	if err := os.WriteFile(filepath.Join(repo, "ok.go"), []byte("package demo\n\nfunc Ok() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "ok.go")
	runGitTest(t, repo, "commit", "-m", "init")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/dev", "HEAD")
	runGitTest(t, repo, "checkout", "-b", "feat/head-only-check")

	// Commit a blocking violation into HEAD.
	badPath := filepath.Join(repo, "empty_test.go")
	if err := os.WriteFile(badPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestEmpty(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "empty_test.go")
	runGitTest(t, repo, "commit", "-m", "bad commit")

	pushPayload := func(cmd string) []byte {
		b, _ := json.Marshal(map[string]any{
			"cwd":        repo,
			"tool_name":  "Bash",
			"tool_input": map[string]any{"command": cmd},
		})
		return b
	}

	// 1. Editing the committed bad file in worktree WITHOUT committing must NOT bypass the gate.
	if err := os.WriteFile(badPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestOk(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"unexpected\")\n\t}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := RunPrePushHook(context.Background(), bytes.NewReader(pushPayload("git push origin HEAD")), &out, &errBuf, PrePushOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "uncommitted changes to tracked files") {
		t.Fatalf("expected deny when tracked worktree differs from committed HEAD, got code=%d out=%s", code, out.String())
	}

	// 2. Deleting the committed bad file in worktree (`rm bad.go && git push`) must NOT bypass the gate.
	if err := os.Remove(badPath); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(pushPayload("git push origin HEAD")), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "uncommitted changes to tracked files") {
		t.Fatalf("expected deny when committed bad file is deleted in worktree, got code=%d out=%s", code, out.String())
	}

	// 3. Compound `git add -A && git commit && git push` must be DENIED so HEAD is committed before pre-push scans it.
	runGitTest(t, repo, "checkout", "--", "empty_test.go")
	if err := os.WriteFile(badPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestOk(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"unexpected\")\n\t}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(pushPayload("git add -A && git commit -m 'fix' && git push origin HEAD")), &out, &errBuf, PrePushOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "HEAD is modified before") {
		t.Fatalf("expected deny on compound git commit && git push, got code=%d out=%s", code, out.String())
	}

	// 3b. Nested shell HEAD mutation before outer push (`sh -c 'git commit ...' && git push`) must ALSO be DENIED.
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(pushPayload("sh -c \"git add -A && git commit -m 'fix'\" && git push origin HEAD")), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "HEAD is modified before") {
		t.Fatalf("expected deny on nested sh -c commit followed by outer git push, got code=%d out=%s", code, out.String())
	}

	// 3c. Repeated identical nested push script AFTER an intervening HEAD mutation must NOT be deduplicated away.
	out.Reset()
	code = RunPrePushHook(context.Background(), bytes.NewReader(pushPayload("sh -c 'git push origin HEAD' && git commit --allow-empty -m 'mutate' && sh -c 'git push origin HEAD'")), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "HEAD is modified before") {
		t.Fatalf("expected deny on repeated nested push after intervening HEAD mutation, got code=%d out=%s", code, out.String())
	}

	// 4. Commit the clean fix, then create an UNTRACKED scratch file containing a blocking issue:
	// pushing the clean committed HEAD must be ALLOWED (untracked scratch files must not cause false blocks).
	runGitTest(t, repo, "add", "empty_test.go")
	runGitTest(t, repo, "commit", "-m", "clean fix")
	scratchPath := filepath.Join(repo, "scratch_empty_test.go")
	if err := os.WriteFile(scratchPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestScratchEmpty(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	agyPush, _ := json.Marshal(map[string]any{
		"cwd":      repo,
		"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "git push origin HEAD"}},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(agyPush), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
	})
	if code != 0 || strings.TrimSpace(out.String()) != `{"decision":"allow"}` {
		t.Fatalf("expected clean committed HEAD to be allowed despite untracked scratch file, got code=%d out=%s", code, out.String())
	}
}

func TestSetupInstallsAndUninstallsPreToolUseForAllThreeAgents(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()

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
		t.Fatalf("RunSetup failed: %v", err)
	}

	checks := []struct {
		path    string
		wantSub []string
	}{
		{
			path:    filepath.Join(home, ".claude", "settings.json"),
			wantSub: []string{`"PreToolUse"`, `"Bash"`, `mp-lint hook pre-push --agent claude --format agent-md`, `"PostToolUse"`},
		},
		{
			path:    filepath.Join(home, ".codex", "hooks.json"),
			wantSub: []string{`"PreToolUse"`, `"Bash|shell_command|exec_command"`, `mp-lint hook pre-push --agent codex --format agent-md`, `"PostToolUse"`},
		},
		{
			path:    filepath.Join(home, ".gemini", "config", "hooks.json"),
			wantSub: []string{`"PreToolUse"`, `"run_command"`, `mp-lint hook pre-push --agent agy --format agent-md`, `"PostToolUse"`, `"Stop"`},
		},
	}
	for _, c := range checks {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("read %s failed: %v", c.path, err)
		}
		for _, sub := range c.wantSub {
			if !strings.Contains(string(raw), sub) {
				t.Fatalf("expected %s in %s, got:\n%s", sub, c.path, string(raw))
			}
		}
	}

	// Uninstall must strip both PostToolUse and PreToolUse cleanly.
	if _, err := RunSetup(SetupOptions{
		Agent:        AgentAll,
		Scope:        ScopeUser,
		Home:         home,
		Root:         project,
		InstallHooks: true,
		Uninstall:    true,
	}); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	for _, c := range checks {
		raw, _ := os.ReadFile(c.path)
		if strings.Contains(string(raw), PrePushMarker) || strings.Contains(string(raw), ManagedMarker) {
			t.Fatalf("expected all mp-lint hooks stripped from %s, got:\n%s", c.path, string(raw))
		}
	}
}

func TestRunPrePushHookHardeningEdgeCases(t *testing.T) {
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "dev")
	if err := os.WriteFile(filepath.Join(repo, "ok.go"), []byte("package demo\n\nfunc Ok() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "ok.go")
	runGitTest(t, repo, "commit", "-m", "init")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/dev", "HEAD")
	runGitTest(t, repo, "tag", "v1.0")

	// Create another branch with a blocking violation and commit it, then switch back to clean dev.
	runGitTest(t, repo, "checkout", "-b", "other-bad")
	if err := os.WriteFile(filepath.Join(repo, "empty_test.go"), []byte("package demo\n\nimport \"testing\"\n\nfunc TestEmpty(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "empty_test.go")
	runGitTest(t, repo, "commit", "-m", "bad commit on other branch")
	runGitTest(t, repo, "checkout", "dev")

	// 1. Pushing an unchecked-out branch (`other-bad:dev`) while on clean `dev` must be DENIED.
	var out, errBuf bytes.Buffer
	inOther, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "git push origin other-bad:dev"},
	})
	code := RunPrePushHook(context.Background(), bytes.NewReader(inOther), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "other-bad") {
		t.Fatalf("expected deny when pushing non-HEAD source branch, got code=%d out=%s", code, out.String())
	}

	// 2. Pushing `--all` must be DENIED.
	out.Reset()
	inAll, _ := json.Marshal(map[string]any{
		"cwd":      repo,
		"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "git push --all origin"}},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(inAll), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"decision":"deny"`) {
		t.Fatalf("expected AGY deny on --all push, got code=%d out=%s", code, out.String())
	}

	// 3. `git push origin v1.0 && git push origin HEAD:dev` on bad branch must NOT skip the second push!
	runGitTest(t, repo, "checkout", "other-bad")
	out.Reset()
	inTagThenBranch, _ := json.Marshal(map[string]any{
		"cwd":      repo,
		"toolCall": map[string]any{"name": "run_command", "args": map[string]any{"CommandLine": "git push origin v1.0 && git push origin HEAD:dev"}},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(inTagThenBranch), &out, &errBuf, PrePushOptions{
		Agent:        AgentAGY,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"decision":"deny"`) || !strings.Contains(out.String(), "empty_test.go") {
		t.Fatalf("expected tag-then-branch push to still deny bad branch, got code=%d out=%s", code, out.String())
	}

	// 4. Nested `bash -lc 'git push --tags origin HEAD:dev'` must still catch and deny the bad branch!
	out.Reset()
	inNested, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "bash -lc 'git push --tags origin HEAD:dev'"},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(inNested), &out, &errBuf, PrePushOptions{
		Agent:        AgentClaude,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "empty_test.go") {
		t.Fatalf("expected nested bash -lc --tags + branch push to deny, got code=%d out=%s", code, out.String())
	}

	// 5. Pushing an old tag directly to a branch (`v1.0:refs/heads/main`) must be DENIED, not skipped as tag-only!
	out.Reset()
	inTagToBranch, _ := json.Marshal(map[string]any{
		"cwd":        repo,
		"tool_name":  "Bash",
		"tool_input": map[string]any{"command": "git push origin v1.0:refs/heads/main"},
	})
	code = RunPrePushHook(context.Background(), bytes.NewReader(inTagToBranch), &out, &errBuf, PrePushOptions{
		Agent:        AgentCodex,
		BlockOnError: true,
	})
	if code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) || !strings.Contains(out.String(), "v1.0:refs/heads/main") {
		t.Fatalf("expected pushing tag to branch refspec to deny, got code=%d out=%s", code, out.String())
	}
}

func TestDetectPushBaseRefIgnoresFeatureRemoteBranch(t *testing.T) {
	repo := t.TempDir()
	runGitTest(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.go"), []byte("package demo\n\nfunc Base() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "base.go")
	runGitTest(t, repo, "commit", "-m", "initial")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGitTest(t, repo, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	runGitTest(t, repo, "config", "remote.upstream.fetch", "+refs/heads/*:refs/remotes/upstream/*")

	// Create an already-pushed PR branch with 3 commits ahead of main.
	runGitTest(t, repo, "checkout", "-b", "feat/pr-branch")
	for _, v := range []string{"1", "2", "3"} {
		if err := os.WriteFile(filepath.Join(repo, "pr.go"), []byte("package demo\n\nfunc PR() int { return "+v+" }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "pr.go")
		runGitTest(t, repo, "commit", "-m", "pr commit "+v)
	}
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/feat/pr-branch", "HEAD")
	runGitTest(t, repo, "config", "branch.feat/pr-branch.remote", "origin")
	runGitTest(t, repo, "config", "branch.feat/pr-branch.merge", "refs/heads/feat/pr-branch")

	// Advance origin/main by 1 commit, then merge origin/main into feat/pr-branch.
	runGitTest(t, repo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "main_update.go"), []byte("package demo\n\nfunc MainUpdate() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "main_update.go")
	runGitTest(t, repo, "commit", "-m", "main update")
	runGitTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")

	runGitTest(t, repo, "checkout", "feat/pr-branch")
	runGitTest(t, repo, "merge", "--no-edit", "origin/main")

	// Even when pushing explicitly to feat/pr-branch and origin/feat/pr-branch exists (and is fewer commits away),
	// DetectPushBaseRef must align with PR semantics and select origin/main instead of origin/feat/pr-branch.
	if got := DetectPushBaseRef(repo, "feat/pr-branch"); got != "origin/main" {
		t.Fatalf("DetectPushBaseRef(feat/pr-branch) = %q, want origin/main", got)
	}
	if got := DetectPushBaseRef(repo, ""); got != "origin/main" {
		t.Fatalf("DetectPushBaseRef('') = %q, want origin/main", got)
	}

	// Pushing directly to a default branch (main) must still select origin/main.
	if got := DetectPushBaseRef(repo, "main"); got != "origin/main" {
		t.Fatalf("DetectPushBaseRef(main) = %q, want origin/main", got)
	}

	// Pushing from a differently named local branch to an existing PR branch must also ignore origin/<pr-branch>.
	runGitTest(t, repo, "checkout", "-b", "local-wip")
	runGitTest(t, repo, "config", "branch.local-wip.remote", "origin")
	runGitTest(t, repo, "config", "branch.local-wip.merge", "refs/heads/feat/pr-branch")
	if got := DetectPushBaseRef(repo, "feat/pr-branch"); got != "origin/main" {
		t.Fatalf("DetectPushBaseRef(local-wip -> feat/pr-branch) = %q, want origin/main", got)
	}

	// Non-origin remote tracking the same feature branch must also be ignored in favor of origin/main.
	runGitTest(t, repo, "checkout", "feat/pr-branch")
	runGitTest(t, repo, "update-ref", "refs/remotes/upstream/feat/pr-branch", "HEAD~1")
	runGitTest(t, repo, "config", "branch.feat/pr-branch.remote", "upstream")
	runGitTest(t, repo, "config", "branch.feat/pr-branch.merge", "refs/heads/feat/pr-branch")
	if up := gitUpstreamRef(repo); up != "upstream/feat/pr-branch" {
		t.Fatalf("expected upstream ref upstream/feat/pr-branch, got %q", up)
	}
	if got := DetectPushBaseRef(repo, "feat/pr-branch"); got != "origin/main" {
		t.Fatalf("DetectPushBaseRef(upstream/feat/pr-branch) = %q, want origin/main", got)
	}

	// Tracking a distinct parent PR branch (stacked PR) must still be respected when closer than origin/main.
	runGitTest(t, repo, "checkout", "-b", "feat/child-pr", "origin/feat/pr-branch")
	runGitTest(t, repo, "config", "branch.feat/child-pr.remote", "origin")
	runGitTest(t, repo, "config", "branch.feat/child-pr.merge", "refs/heads/feat/pr-branch")
	if err := os.WriteFile(filepath.Join(repo, "child.go"), []byte("package demo\n\nfunc Child() int { return 9 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repo, "add", "child.go")
	runGitTest(t, repo, "commit", "-m", "child commit")
	if up := gitUpstreamRef(repo); up != "origin/feat/pr-branch" {
		t.Fatalf("expected upstream ref origin/feat/pr-branch, got %q", up)
	}
	if got := DetectPushBaseRef(repo, "feat/child-pr"); got != "origin/feat/pr-branch" {
		t.Fatalf("DetectPushBaseRef(stacked feat/child-pr) = %q, want origin/feat/pr-branch", got)
	}

	// Custom default branch via origin/HEAD (e.g. origin/trunk) without main/dev/master.
	customRepo := t.TempDir()
	runGitTest(t, customRepo, "init", "-b", "trunk")
	if err := os.WriteFile(filepath.Join(customRepo, "a.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, customRepo, "add", "a.go")
	runGitTest(t, customRepo, "commit", "-m", "init trunk")
	runGitTest(t, customRepo, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	runGitTest(t, customRepo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	runGitTest(t, customRepo, "checkout", "-b", "feat/trunk-pr")
	if err := os.WriteFile(filepath.Join(customRepo, "b.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, customRepo, "add", "b.go")
	runGitTest(t, customRepo, "commit", "-m", "pr commit")
	runGitTest(t, customRepo, "update-ref", "refs/remotes/origin/feat/trunk-pr", "HEAD")
	if got := DetectPushBaseRef(customRepo, "feat/trunk-pr"); got != "origin/trunk" {
		t.Fatalf("DetectPushBaseRef(feat/trunk-pr) with origin/HEAD=origin/trunk = %q, want origin/trunk", got)
	}
	if got := DetectPushBaseRef(customRepo, "trunk"); got != "origin/trunk" {
		t.Fatalf("DetectPushBaseRef(trunk) with origin/HEAD=origin/trunk = %q, want origin/trunk", got)
	}

	// Repository with no default branch at all falls back to origin/<targetBranch>.
	fallbackRepo := t.TempDir()
	runGitTest(t, fallbackRepo, "init", "-b", "release")
	if err := os.WriteFile(filepath.Join(fallbackRepo, "a.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, fallbackRepo, "add", "a.go")
	runGitTest(t, fallbackRepo, "commit", "-m", "init release")
	runGitTest(t, fallbackRepo, "update-ref", "refs/remotes/origin/release", "HEAD")
	if err := os.WriteFile(filepath.Join(fallbackRepo, "b.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, fallbackRepo, "add", "b.go")
	runGitTest(t, fallbackRepo, "commit", "-m", "next release")
	if got := DetectPushBaseRef(fallbackRepo, "release"); got != "origin/release" {
		t.Fatalf("DetectPushBaseRef(release) without default base = %q, want origin/release", got)
	}
}

func TestRunPrePushHookMergeMainRegressionScenarios(t *testing.T) {
	t.Setenv(config.EnvCacheDir, t.TempDir())
	t.Setenv(config.EnvXDGConfig, t.TempDir())

	type agyRunCommandArgs struct {
		CommandLine string `json:"CommandLine"`
	}
	type agyRunCommandCall struct {
		Name string            `json:"name"`
		Args agyRunCommandArgs `json:"args"`
	}
	type agyPrePushPayload struct {
		CWD      string            `json:"cwd"`
		ToolCall agyRunCommandCall `json:"toolCall"`
	}

	runAGYPush := func(repo, cmdLine, baseOverride string) agyPrePushResponse {
		t.Helper()
		payload, err := json.Marshal(agyPrePushPayload{
			CWD: repo,
			ToolCall: agyRunCommandCall{
				Name: "run_command",
				Args: agyRunCommandArgs{CommandLine: cmdLine},
			},
		})
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		var out, errBuf bytes.Buffer
		code := RunPrePushHook(context.Background(), bytes.NewReader(payload), &out, &errBuf, PrePushOptions{
			Agent:        AgentAGY,
			BaseRef:      baseOverride,
			BlockOnError: true,
			EnableJudge:  false,
		})
		if code != 0 {
			t.Fatalf("RunPrePushHook(%q) exited %d, want 0 (out=%s err=%s)", cmdLine, code, out.String(), errBuf.String())
		}
		var resp agyPrePushResponse
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal AGY response %q: %v", out.String(), err)
		}
		return resp
	}

	assertDeniedFile := func(t *testing.T, label string, resp agyPrePushResponse, wantFile string) {
		t.Helper()
		if resp.Decision != decisionDeny || !strings.Contains(resp.Reason, wantFile) {
			t.Fatalf("%s expected deny referencing %s, got decision=%q reason=%s", label, wantFile, resp.Decision, resp.Reason)
		}
	}

	setupRepoWithOrigin := func(t *testing.T, defaultBranch string) (string, string) {
		t.Helper()
		remote := t.TempDir()
		runGitTest(t, remote, "init", "--bare", "-b", defaultBranch)
		repo := t.TempDir()
		runGitTest(t, repo, "init", "-b", defaultBranch)
		runGitTest(t, repo, "remote", "add", "origin", remote)
		if err := os.WriteFile(filepath.Join(repo, "ok.go"), []byte("package demo\n\nfunc Ok() int { return 1 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "ok.go")
		runGitTest(t, repo, "commit", "-m", "init")
		runGitTest(t, repo, "push", "-u", "origin", defaultBranch)
		return repo, remote
	}

	const emptyTestViolation = "package demo\n\nimport \"testing\"\n\nfunc TestEmpty(t *testing.T) {}\n"

	// Scenario 1: First push of a feature branch with a new blocking violation -> strictly blocked.
	t.Run("scenario1_first_push_with_violation_blocked", func(t *testing.T) {
		repo, _ := setupRepoWithOrigin(t, "main")
		runGitTest(t, repo, "checkout", "-b", "feat/s1")
		if err := os.WriteFile(filepath.Join(repo, "bad_test.go"), []byte(emptyTestViolation), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "bad_test.go")
		runGitTest(t, repo, "commit", "-m", "add violation")

		resp := runAGYPush(repo, "git push -u origin feat/s1", "")
		assertDeniedFile(t, "scenario 1", resp, "bad_test.go")
	})

	// Scenario 2: Already-pushed feature branch with a subsequent normal commit introducing a violation -> strictly blocked.
	t.Run("scenario2_subsequent_commit_with_violation_blocked", func(t *testing.T) {
		repo, _ := setupRepoWithOrigin(t, "main")
		runGitTest(t, repo, "checkout", "-b", "feat/s2")
		if err := os.WriteFile(filepath.Join(repo, "clean.go"), []byte("package demo\n\nfunc Clean() int { return 2 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "clean.go")
		runGitTest(t, repo, "commit", "-m", "clean first commit")
		runGitTest(t, repo, "push", "-u", "origin", "feat/s2")

		if err := os.WriteFile(filepath.Join(repo, "new_bad_test.go"), []byte(emptyTestViolation), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "new_bad_test.go")
		runGitTest(t, repo, "commit", "-m", "introduce violation")

		for _, pushCmd := range []string{"git push origin feat/s2", "git push", "git push origin HEAD:feat/s2"} {
			resp := runAGYPush(repo, pushCmd, "")
			assertDeniedFile(t, "scenario 2 ("+pushCmd+")", resp, "new_bad_test.go")
		}
	})

	// Scenario 3: Already-pushed clean feature branch merges origin/main (which has an untouched legacy violation) -> 0 false positives.
	t.Run("scenario3_merge_origin_main_with_legacy_violation_allowed", func(t *testing.T) {
		repo, _ := setupRepoWithOrigin(t, "main")
		runGitTest(t, repo, "checkout", "-b", "feat/s3")
		for _, v := range []string{"1", "2", "3"} {
			if err := os.WriteFile(filepath.Join(repo, "pr_clean.go"), []byte("package demo\n\nfunc PRClean() int { return "+v+" }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGitTest(t, repo, "add", "pr_clean.go")
			runGitTest(t, repo, "commit", "-m", "clean pr commit "+v)
		}
		runGitTest(t, repo, "push", "-u", "origin", "feat/s3")

		// Another PR lands a file with a blocking violation on origin/main.
		runGitTest(t, repo, "checkout", "main")
		if err := os.WriteFile(filepath.Join(repo, "legacy_bad_test.go"), []byte(emptyTestViolation), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "legacy_bad_test.go")
		runGitTest(t, repo, "commit", "-m", "unrelated main commit with legacy violation")
		runGitTest(t, repo, "push", "origin", "main")

		// Merge origin/main into the PR branch without touching legacy_bad_test.go.
		runGitTest(t, repo, "checkout", "feat/s3")
		runGitTest(t, repo, "fetch", "origin")
		runGitTest(t, repo, "merge", "--no-edit", "origin/main")

		for _, pushCmd := range []string{"git push origin feat/s3", "git push -u origin feat/s3", "git push origin HEAD:feat/s3", "git push"} {
			resp := runAGYPush(repo, pushCmd, "")
			if resp.Decision != decisionAllow {
				t.Fatalf("scenario 3 (%s) expected allow with 0 false positives, got decision=%q reason=%s", pushCmd, resp.Decision, resp.Reason)
			}
		}

		// Adding another clean commit on top of the merge must also remain allowed.
		if err := os.WriteFile(filepath.Join(repo, "pr_clean2.go"), []byte("package demo\n\nfunc PRClean2() int { return 4 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "pr_clean2.go")
		runGitTest(t, repo, "commit", "-m", "clean follow-up after merge")
		resp := runAGYPush(repo, "git push origin feat/s3", "")
		if resp.Decision != decisionAllow {
			t.Fatalf("scenario 3 follow-up commit expected allow, got decision=%q reason=%s", resp.Decision, resp.Reason)
		}

		// Scenario 5a: Explicit --base override (e.g. --base origin/feat/s3) must still be honored verbatim.
		resp = runAGYPush(repo, "git push origin feat/s3", "origin/feat/s3")
		assertDeniedFile(t, "scenario 5a explicit --base origin/feat/s3", resp, "legacy_bad_test.go")
	})

	// Scenario 4: Already-pushed feature branch merges origin/main AND conflict resolution introduces a new violation -> strictly blocked.
	t.Run("scenario4_merge_conflict_resolution_introducing_violation_blocked", func(t *testing.T) {
		repo, _ := setupRepoWithOrigin(t, "main")
		sharedPath := filepath.Join(repo, "shared_test.go")
		if err := os.WriteFile(sharedPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "shared_test.go")
		runGitTest(t, repo, "commit", "-m", "add shared test")
		runGitTest(t, repo, "push", "origin", "main")

		runGitTest(t, repo, "checkout", "-b", "feat/s4")
		if err := os.WriteFile(sharedPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"branch-side\")\n\t}\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "shared_test.go")
		runGitTest(t, repo, "commit", "-m", "branch edit")
		runGitTest(t, repo, "push", "-u", "origin", "feat/s4")

		// Conflicting edit on origin/main.
		runGitTest(t, repo, "checkout", "main")
		if err := os.WriteFile(sharedPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"main-side\")\n\t}\n}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "shared_test.go")
		runGitTest(t, repo, "commit", "-m", "main edit")
		runGitTest(t, repo, "push", "origin", "main")

		// Merge origin/main -> expect conflict, then resolve conflict by introducing an empty test (blocking violation).
		runGitTest(t, repo, "checkout", "feat/s4")
		runGitTest(t, repo, "fetch", "origin")
		mergeCmd := exec.Command("git", "merge", "origin/main")
		mergeCmd.Dir = repo
		if mergeOut, err := mergeCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected merge conflict, got clean merge:\n%s", string(mergeOut))
		}
		if err := os.WriteFile(sharedPath, []byte("package demo\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {\n\tif Ok() != 1 {\n\t\tt.Fatal(\"resolved\")\n\t}\n}\n\nfunc TestConflictEmpty(t *testing.T) {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, repo, "add", "shared_test.go")
		runGitTest(t, repo, "commit", "--no-edit")

		resp := runAGYPush(repo, "git push origin feat/s4", "")
		assertDeniedFile(t, "scenario 4", resp, "shared_test.go")
	})

	// Scenario 5b: Repository without origin/main (e.g. only origin/dev, or only custom branch) preserves expected behavior.
	t.Run("scenario5b_no_origin_main_preserves_behavior", func(t *testing.T) {
		// Case A: repo uses origin/dev without origin/main; merging origin/dev with legacy violation allows clean PR.
		devRepo, _ := setupRepoWithOrigin(t, "dev")
		runGitTest(t, devRepo, "checkout", "-b", "feat/s5-dev")
		if err := os.WriteFile(filepath.Join(devRepo, "feature.go"), []byte("package demo\n\nfunc Feature() int { return 5 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, devRepo, "add", "feature.go")
		runGitTest(t, devRepo, "commit", "-m", "clean feature")
		runGitTest(t, devRepo, "push", "-u", "origin", "feat/s5-dev")

		runGitTest(t, devRepo, "checkout", "dev")
		if err := os.WriteFile(filepath.Join(devRepo, "legacy_dev_test.go"), []byte(emptyTestViolation), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, devRepo, "add", "legacy_dev_test.go")
		runGitTest(t, devRepo, "commit", "-m", "legacy violation on dev")
		runGitTest(t, devRepo, "push", "origin", "dev")

		runGitTest(t, devRepo, "checkout", "feat/s5-dev")
		runGitTest(t, devRepo, "fetch", "origin")
		runGitTest(t, devRepo, "merge", "--no-edit", "origin/dev")

		resp := runAGYPush(devRepo, "git push origin feat/s5-dev", "")
		if resp.Decision != decisionAllow {
			t.Fatalf("scenario 5b (origin/dev only) expected allow, got decision=%q reason=%s", resp.Decision, resp.Reason)
		}

		// Case B: repo has no dev/main/master/origin/HEAD at all; falls back to origin/<branch> and still catches violations.
		customRepo := t.TempDir()
		runGitTest(t, customRepo, "init", "-b", "custom")
		if err := os.WriteFile(filepath.Join(customRepo, "ok.go"), []byte("package demo\n\nfunc Ok() int { return 1 }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, customRepo, "add", "ok.go")
		runGitTest(t, customRepo, "commit", "-m", "init custom")
		runGitTest(t, customRepo, "update-ref", "refs/remotes/origin/custom", "HEAD")

		if err := os.WriteFile(filepath.Join(customRepo, "custom_bad_test.go"), []byte(emptyTestViolation), 0o644); err != nil {
			t.Fatal(err)
		}
		runGitTest(t, customRepo, "add", "custom_bad_test.go")
		runGitTest(t, customRepo, "commit", "-m", "bad commit on custom")

		resp = runAGYPush(customRepo, "git push origin custom", "")
		assertDeniedFile(t, "scenario 5b (no default branches)", resp, "custom_bad_test.go")
	})
}
