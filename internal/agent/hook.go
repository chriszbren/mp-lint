package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	mplint "github.com/machinepulse-ai/mp-lint"
	"github.com/machinepulse-ai/mp-lint/internal/analyzer"
	"github.com/machinepulse-ai/mp-lint/internal/config"
	"github.com/machinepulse-ai/mp-lint/internal/gitdiff"
	"github.com/machinepulse-ai/mp-lint/internal/policy"
	"github.com/machinepulse-ai/mp-lint/internal/report"
	"github.com/machinepulse-ai/mp-lint/internal/stats"
	"github.com/machinepulse-ai/mp-lint/internal/types"
)

var applyPatchFileRE = regexp.MustCompile(`(?m)^\*\*\*\s+(?:Update|Add)\s+File:\s+(.+?)\s*$`)

// HookRunOptions configures `mp-lint hook run` and `mp-lint hook stop`.
type HookRunOptions struct {
	Agent        string
	Format       string
	BlockOnError bool
	Strict       bool
	MaxItems     int
	RootOverride string
}

type agyPendingState struct {
	Root  string   `json:"root"`
	Files []string `json:"files"`
}

// RunPostToolUse executes sub-second single-file checks for Claude Code, Codex, or AGY PostToolUse events.
// Returns exit code (0 = ok, 2 = block for Claude/Codex; AGY always emits JSON {} on stdout and exits 0).
func RunPostToolUse(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, opts HookRunOptions) int {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return finishHook(opts.Agent, stdout, 0)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return finishHook(opts.Agent, stdout, 0)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return finishHook(opts.Agent, stdout, 0)
	}

	files, cwd := ExtractHookFiles(payload)
	var existing []string
	for _, f := range files {
		if info, err := os.Stat(f); err == nil && !info.IsDir() {
			existing = append(existing, f)
		}
	}
	if len(existing) == 0 {
		return finishHook(opts.Agent, stdout, 0)
	}

	repoRoot := opts.RootOverride
	if repoRoot == "" {
		repoRoot = gitdiff.DetectRoot(filepath.Dir(existing[0]))
	}
	if repoRoot == "" {
		repoRoot = cwd
	}
	absRoot, _ := filepath.Abs(repoRoot)

	var relFiles []string
	for _, absFile := range existing {
		rel, err := filepath.Rel(absRoot, absFile)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		relFiles = append(relFiles, filepath.ToSlash(rel))
	}
	if len(relFiles) == 0 {
		return finishHook(opts.Agent, stdout, 0)
	}

	// For Antigravity (AGY), record edited files in the conversation state so the Stop hook can
	// verify and cleanly request self-correction via JSON {"decision":"continue","reason":"..."}.
	if strings.EqualFold(opts.Agent, AgentAGY) {
		convID, _ := payload["conversationId"].(string)
		if convID != "" {
			recordAGYEditedFiles(convID, absRoot, relFiles)
		}
		_, _ = io.WriteString(stdout, "{}\n")
		return 0
	}

	rep, err := runFastHookCheck(ctx, absRoot, relFiles)
	if err != nil {
		fmt.Fprintf(stderr, "mp-lint hook error (fail-closed): %v\nFix the invalid mp-lint configuration, policy, or custom rule pack before continuing.\n", err)
		if opts.BlockOnError || opts.Strict {
			return 2
		}
		return 0
	}
	activeCount := rep.BlockingCount + rep.WarningCount
	blocked := (opts.Strict && activeCount > 0) || (opts.BlockOnError && rep.BlockingCount > 0)
	blockKind := ""
	if blocked {
		blockKind = stats.BlockKindCode
	}
	stats.RecordReport(stats.SourceHookRun, opts.Agent, absRoot, rep, blocked, blockKind)
	if activeCount == 0 {
		return 0
	}

	fmtName := opts.Format
	if fmtName == "" {
		fmtName = report.FormatAgentMD
	}
	rendered, err := report.Render(rep, fmtName, opts.MaxItems)
	if err == nil {
		_, _ = io.WriteString(stderr, rendered)
	}
	if blocked {
		return 2
	}
	return 0
}

// RunAGYStop implements Antigravity's Stop lifecycle hook contract:
// re-checks files edited in the current turn and returns {"decision":"continue","reason":"<work-order>"}
// once (honoring continuationActive to guarantee loop termination).
func RunAGYStop(ctx context.Context, stdin io.Reader, stdout io.Writer, opts HookRunOptions) int {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}
	var payload struct {
		ConversationID     string `json:"conversationId"`
		ContinuationActive bool   `json:"continuationActive"`
		TerminationReason  string `json:"terminationReason"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.ConversationID == "" {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}

	statePath := agySessionFile(payload.ConversationID)
	defer func() { _ = os.Remove(statePath) }()

	// Never trigger an infinite loop if already in a Stop continuation or aborted by user/error.
	if payload.ContinuationActive || (payload.TerminationReason != "" && payload.TerminationReason != "NO_TOOL_CALL") {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}

	stateRaw, err := os.ReadFile(statePath) // #nosec G304 -- internal conversation hook cache file under cache dir
	if err != nil {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}
	var st agyPendingState
	if err := json.Unmarshal(stateRaw, &st); err != nil || st.Root == "" || len(st.Files) == 0 {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}

	rep, err := runFastHookCheck(ctx, st.Root, st.Files)
	if err != nil {
		if opts.BlockOnError || opts.Strict {
			reason := fmt.Sprintf("mp-lint hook error (fail-closed): %v — fix the invalid configuration, policy, or custom rule pack before finishing.", err)
			out, _ := json.Marshal(map[string]string{
				"decision": "continue",
				"reason":   reason,
			})
			_, _ = stdout.Write(append(out, '\n'))
			return 0
		}
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}
	activeCount := rep.BlockingCount + rep.WarningCount
	shouldContinue := (opts.Strict && activeCount > 0) || (opts.BlockOnError && rep.BlockingCount > 0)
	stopBlockKind := ""
	if shouldContinue {
		stopBlockKind = stats.BlockKindCode
	}
	stats.RecordReport(stats.SourceHookStop, AgentAGY, st.Root, rep, shouldContinue, stopBlockKind)
	if !shouldContinue {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}
	rendered, err := report.Render(rep, report.FormatAgentMD, opts.MaxItems)
	if err != nil {
		_, _ = io.WriteString(stdout, `{"decision":"allow"}`+"\n")
		return 0
	}
	resp, _ := json.Marshal(map[string]string{
		"decision": "continue",
		"reason":   rendered,
	})
	_, _ = stdout.Write(append(resp, '\n'))
	return 0
}

const fastHookDeferHint = "Deferred in hook-fast (no semantic judge); run `mp-lint check --judge` or let pre-push verify."

func runFastHookCheck(ctx context.Context, absRoot string, relFiles []string) (*types.Report, error) {
	start := time.Now()
	cfg, err := config.Resolve(absRoot, config.Overrides{})
	if err != nil {
		return nil, err
	}
	pol, err := policy.Resolve(cfg, absRoot)
	if err != nil {
		return nil, err
	}
	addedLines := gitdiff.WorkingTreeAddedLines(absRoot, relFiles)
	findings, sgUsed, sgVer, _, err := analyzer.Run(ctx, analyzer.Options{
		Root:          absRoot,
		Files:         relFiles,
		Fast:          true,
		AstGrepBin:    cfg.AstGrepBin,
		ExtraRuleDirs: cfg.RulesDirs,
		Policy:        pol,
		AddedLines:    addedLines,
	})
	if err != nil {
		return nil, err
	}
	applyFastHookDeferrals(findings, pol)
	rep := &types.Report{
		Version:        mplint.Version,
		Mode:           "hook-fast",
		Root:           absRoot,
		Complete:       true,
		Timestamp:      time.Now().UTC(),
		DurationMS:     time.Since(start).Milliseconds(),
		FilesChecked:   len(relFiles),
		AstGrepUsed:    sgUsed,
		AstGrepVersion: sgVer,
		Findings:       findings,
	}
	for _, f := range findings {
		switch {
		case f.Exception != "":
			rep.ExceptionCount++
		case f.JudgeNoise:
			rep.NoiseCount++
		case f.Severity == types.SeverityError:
			rep.BlockingCount++
		default:
			rep.WarningCount++
		}
	}
	return rep, nil
}

func applyFastHookDeferrals(findings []types.Finding, pol *types.Policy) {
	if pol == nil || len(pol.JudgeFamilies) == 0 {
		return
	}
	for i := range findings {
		f := &findings[i]
		if f.Exception != "" || f.JudgeNoise || f.Severity != types.SeverityError || f.Family == "" {
			continue
		}
		fam, ok := pol.JudgeFamilies[f.Family]
		if !ok || !fam.DeferInFastHook {
			continue
		}
		f.Severity = types.SeverityWarning
		if f.FixHint == "" {
			f.FixHint = fastHookDeferHint
		} else if !strings.Contains(f.FixHint, fastHookDeferHint) {
			f.FixHint = f.FixHint + " " + fastHookDeferHint
		}
	}
}

func finishHook(agentName string, stdout io.Writer, code int) int {
	if strings.EqualFold(agentName, AgentAGY) {
		_, _ = io.WriteString(stdout, "{}\n")
		return 0
	}
	return code
}

// ExtractHookFiles extracts edited absolute file paths from Claude Code, Codex, or Antigravity hook JSON payloads.
func ExtractHookFiles(payload map[string]any) ([]string, string) {
	cwd, _ := payload["cwd"].(string)
	if strings.TrimSpace(cwd) == "" {
		cwd, _ = os.Getwd()
	}
	cwd, _ = filepath.Abs(cwd)

	var rawPaths []string
	collectFromMap := func(m map[string]any) {
		if m == nil {
			return
		}
		for _, k := range []string{"file_path", "path", "Path", "TargetFile"} {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				rawPaths = append(rawPaths, strings.TrimSpace(s))
			}
		}
		if filesVal, ok := m["files"].([]any); ok {
			for _, item := range filesVal {
				switch v := item.(type) {
				case string:
					if strings.TrimSpace(v) != "" {
						rawPaths = append(rawPaths, strings.TrimSpace(v))
					}
				case map[string]any:
					for _, k := range []string{"file_path", "path", "Path"} {
						if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
							rawPaths = append(rawPaths, strings.TrimSpace(s))
						}
					}
				}
			}
		}
		if editsVal, ok := m["edits"].([]any); ok {
			for _, item := range editsVal {
				if em, ok := item.(map[string]any); ok {
					for _, k := range []string{"file_path", "path", "Path"} {
						if s, ok := em[k].(string); ok && strings.TrimSpace(s) != "" {
							rawPaths = append(rawPaths, strings.TrimSpace(s))
						}
					}
				}
			}
		}
		for _, pk := range []string{"patch", "input"} {
			if txt, ok := m[pk].(string); ok && strings.Contains(txt, "*** ") {
				for _, match := range applyPatchFileRE.FindAllStringSubmatch(txt, -1) {
					if strings.TrimSpace(match[1]) != "" {
						rawPaths = append(rawPaths, strings.TrimSpace(match[1]))
					}
				}
			}
		}
	}

	// Claude Code & Codex shape: tool_input
	if ti, ok := payload["tool_input"].(map[string]any); ok {
		collectFromMap(ti)
	}
	// Antigravity (AGY) protojson shape: toolCall.args
	if tc, ok := payload["toolCall"].(map[string]any); ok {
		if args, ok := tc["args"].(map[string]any); ok {
			collectFromMap(args)
		}
	}

	seen := make(map[string]bool)
	var resolved []string
	for _, p := range rawPaths {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			resolved = append(resolved, abs)
		}
	}
	return resolved, cwd
}

func agySessionFile(convID string) string {
	sum := sha256.Sum256([]byte(convID))
	return filepath.Join(config.CacheDir(), "agy-hooks", hex.EncodeToString(sum[:8])+".json")
}

func recordAGYEditedFiles(convID, root string, relFiles []string) {
	p := agySessionFile(convID)
	st := agyPendingState{Root: root}
	if raw, err := os.ReadFile(p); err == nil { // #nosec G304 -- internal conversation hook cache file under cache dir
		_ = json.Unmarshal(raw, &st)
	}
	st.Root = root
	seen := make(map[string]bool, len(st.Files))
	for _, f := range st.Files {
		seen[f] = true
	}
	for _, f := range relFiles {
		if !seen[f] {
			seen[f] = true
			st.Files = append(st.Files, f)
		}
	}
	if raw, err := json.Marshal(st); err == nil {
		_ = config.AtomicWriteFile(p, raw, 0o600)
	}
}
