package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mplint "github.com/machinepulse-ai/mp-lint"
	"github.com/machinepulse-ai/mp-lint/internal/analyzer"
	"github.com/machinepulse-ai/mp-lint/internal/config"
	"github.com/machinepulse-ai/mp-lint/internal/gitdiff"
	"github.com/machinepulse-ai/mp-lint/internal/judge"
	"github.com/machinepulse-ai/mp-lint/internal/policy"
	"github.com/machinepulse-ai/mp-lint/internal/report"
	"github.com/machinepulse-ai/mp-lint/internal/stats"
	"github.com/machinepulse-ai/mp-lint/internal/types"
)

const (
	PrePushMarker = "mp-lint hook pre-push"

	ClaudePrePushMatcher = "Bash"
	CodexPrePushMatcher  = "Bash|shell_command|exec_command"
	AGYPrePushMatcher    = "run_command"

	DefaultPrePushTimeoutSec = 60
	defaultPrePushMaxItems   = 15

	eventPreToolUse      = "PreToolUse"
	eventPostToolUse     = "PostToolUse"
	decisionAllow        = "allow"
	decisionDeny         = "deny"
	modeIncremental      = "incremental"
	providerHTTPJudge    = "http-judge"
	judgeErrPrefix       = "judge: "
	cliSubcmdHook        = "hook"
	hookRunSubcmd        = "hook run"
	hookPrePushSubcmd    = "hook pre-push"
	hookFieldMatcher     = "matcher"
	hookFieldHooks       = "hooks"
	hookFieldType        = "type"
	hookFieldCommand     = "command"
	hookFieldTimeout     = "timeout"
	cmdKeyCommandLine    = "CommandLine"
	cmdKeyCmd            = "cmd"
	wrapperEnv           = "env"
	wrapperCommand       = "command"
	wrapperTime          = "time"
	wrapperNice          = "nice"
	wrapperNohup         = "nohup"
	wrapperSudo          = "sudo"
	refOriginDev         = "origin/dev"
	refOriginMain        = "origin/main"
	refOriginMaster      = "origin/master"
	refLocalDev          = "dev"
	refLocalMain         = "main"
	refLocalMaster       = "master"
	gitBinName           = "git"
	gitSubcmdPush        = "push"
	gitSubcmdStatus      = "status"
	gitSubcmdCommit      = "commit"
	gitSubcmdCheckout    = "checkout"
	gitSubcmdSwitch      = "switch"
	gitSubcmdMerge       = "merge"
	gitSubcmdRebase      = "rebase"
	gitSubcmdCherryPick  = "cherry-pick"
	gitSubcmdRevert      = "revert"
	gitSubcmdReset       = "reset"
	gitSubcmdAm          = "am"
	gitSubcmdPull        = "pull"
	gitSubcmdUpdateRef   = "update-ref"
	gitSubcmdSymbolicRef = "symbolic-ref"
	gitArgRevParse       = "rev-parse"
	gitArgRevList        = "rev-list"
	gitArgMergeBase      = "merge-base"
	gitFlagPorcelain     = "--porcelain"
	gitFlagNoUntracked   = "--untracked-files=no"
	gitFlagVerify        = "--verify"
	gitFlagQuiet         = "--quiet"
	gitFlagCount         = "--count"
	gitFlagIsAncestor    = "--is-ancestor"
	gitFlagInsideTree    = "--is-inside-work-tree"
	gitFlagAbbrevRef     = "--abbrev-ref"
	gitFlagSymbolicFull  = "--symbolic-full-name"
	gitFlagShort         = "--short"
	gitRefUpstream       = "@{u}"
	gitRefHEAD           = "HEAD"
	gitRefOriginHEAD     = "refs/remotes/origin/HEAD"
	gitPrefixOrigin      = "origin/"
	gitPrefixRefsTags    = "refs/tags/"
	gitPrefixRefsHeads   = "refs/heads/"
	gitPrefixRefsRemotes = "refs/remotes/"
	gitRefRangeSep       = "..."
	shellQuoteSingle     = '\''
	shellQuoteDouble     = '"'
	shellEscapeBackslash = '\\'
	shellCommentHash     = '#'
	shellPrefixHome      = "~/"
	shellHomeExact       = "~"
	shellHeredocOp       = "<<"
	shellHeredocStripOp  = "<<-"
	shellColon           = ":"
	shellDash            = "-"
	shellDoubleDash      = "--"
	shellEquals          = "="
	shellSlash           = "/"
	shellSpaceSep        = " "
	shellLineFeed        = "\n"
	shellCarriageReturn  = "\r"
	cmdCD                = "cd"
	cmdPushd             = "pushd"
	flagGitDirC          = "-C"
	flagGitConfigC       = "-c"
	flagGitWorkTree      = "--work-tree"
	flagGitWorkTreeEq    = "--work-tree="
	flagGitDir           = "--git-dir"
	flagGitDirEq         = "--git-dir="
	flagGitNamespace     = "--namespace"
	flagGitSuperPrefix   = "--super-prefix"
	flagGitExecPath      = "--exec-path"
	flagGitConfigEnv     = "--config-env"
	flagPushDryRun       = "--dry-run"
	flagPushDryRunShort  = "-n"
	flagPushDelete       = "--delete"
	flagPushDeleteShort  = "-d"
	flagPushTags         = "--tags"
	flagPushAll          = "--all"
	flagPushBranches     = "--branches"
	flagPushMirror       = "--mirror"
	flagPushHelp         = "--help"
	flagPushHelpShort    = "-h"
	flagPushOptionShort  = "-o"
	flagPushOption       = "--push-option"
	flagPushRepo         = "--repo"
	flagPushReceivePack  = "--receive-pack"
	flagPushExec         = "--exec"
	shellPlusPrefix      = "+"
	shellOptionC         = 'c'
	cmdEval              = "eval"
	shellNameSh          = "sh"
	shellNameBash        = "bash"
	shellNameZsh         = "zsh"
	shellNameDash        = "dash"
	shellNameKsh         = "ksh"
	shellFlagOptLower    = "-o"
	shellFlagOptLowerAdd = "+o"
	shellFlagOptUpper    = "-O"
	shellFlagOptUpperAdd = "+O"
	shellFlagRCFile      = "--rcfile"
	shellFlagInitFile    = "--init-file"
	gitCommitSuffix      = "^{commit}"
	keyCWD               = "cwd"
	keyToolInput         = "tool_input"
	keyToolCall          = "toolCall"
	keyArgs              = "args"
	keyTrueText          = "true"
	subcmdPrePush        = "pre-push"
	flagAgentName        = "--agent"
	flagFormatName       = "--format"
	flagNoBlockOnError   = "--no-block-on-error"
	flagStrictName       = "--strict"
	formatAgentMD        = "agent-md"
	heredocMinPrefixLen  = 2
	maxRefParts          = 2
	minSplitParts        = 2
)

var (
	commandInputKeys = []string{hookFieldCommand, cmdKeyCommandLine, cmdKeyCmd}
	shellWrappers    = map[string]bool{
		wrapperEnv:     true,
		wrapperCommand: true,
		wrapperTime:    true,
		wrapperNice:    true,
		wrapperNohup:   true,
		wrapperSudo:    true,
	}
	gitGlobalValueFlags = map[string]bool{
		flagGitDirC:        true,
		flagGitConfigC:     true,
		flagGitWorkTree:    true,
		flagGitDir:         true,
		flagGitNamespace:   true,
		flagGitSuperPrefix: true,
		flagGitExecPath:    true,
		flagGitConfigEnv:   true,
	}
	pushSkipFlags = map[string]bool{
		flagPushDryRun:      true,
		flagPushDryRunShort: true,
		flagPushDelete:      true,
		flagPushDeleteShort: true,
		flagPushHelp:        true,
		flagPushHelpShort:   true,
	}
	pushAllFlags = map[string]bool{
		flagPushAll:      true,
		flagPushBranches: true,
		flagPushMirror:   true,
	}
	shellInterpreters = map[string]bool{
		shellNameSh:   true,
		shellNameBash: true,
		shellNameZsh:  true,
		shellNameDash: true,
		shellNameKsh:  true,
	}
	shellOptionValueFlags = map[string]bool{
		shellFlagOptLower:    true,
		shellFlagOptLowerAdd: true,
		shellFlagOptUpper:    true,
		shellFlagOptUpperAdd: true,
		shellFlagRCFile:      true,
		shellFlagInitFile:    true,
	}
	pushValueFlags = map[string]bool{
		flagPushOptionShort: true,
		flagPushOption:      true,
		flagPushRepo:        true,
		flagPushReceivePack: true,
		flagPushExec:        true,
	}
	gitHeadMutatingSubcmds = map[string]bool{
		gitSubcmdCommit:      true,
		gitSubcmdCheckout:    true,
		gitSubcmdSwitch:      true,
		gitSubcmdMerge:       true,
		gitSubcmdRebase:      true,
		gitSubcmdCherryPick:  true,
		gitSubcmdRevert:      true,
		gitSubcmdReset:       true,
		gitSubcmdAm:          true,
		gitSubcmdPull:        true,
		gitSubcmdUpdateRef:   true,
		gitSubcmdSymbolicRef: true,
	}
	remoteBaseCandidates = []string{refOriginDev, refOriginMain, refOriginMaster}
	localBaseCandidates  = []string{refLocalDev, refLocalMain, refLocalMaster}
	originDevRef         = refOriginDev
	originMainRef        = refOriginMain
)

// PrePushOptions configures `mp-lint hook pre-push`.
type PrePushOptions struct {
	Agent        string
	Format       string
	BaseRef      string
	BlockOnError bool
	Strict       bool
	EnableJudge  bool
	MaxItems     int
	RootOverride string
}

// GitPushTarget describes a single detected `git push` invocation target.
type GitPushTarget struct {
	Dir               string
	TargetBranch      string
	Refspecs          []string
	PushAll           bool
	MutatesHEADBefore bool
}

// RunPrePushHook implements the PreToolUse hard-blocking pre-push gate across Claude Code, Codex, and AGY.
// Non-push shell commands are allowed immediately with zero lint overhead.
func RunPrePushHook(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, opts PrePushOptions) int {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return finishPrePushAllow(opts.Agent, stdout)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return finishPrePushAllow(opts.Agent, stdout)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return finishPrePushAllow(opts.Agent, stdout)
	}

	cmdLine, cwd := ExtractCommandLine(payload)
	if strings.TrimSpace(cmdLine) == "" {
		return finishPrePushAllow(opts.Agent, stdout)
	}
	targets := ExtractGitPushTargets(cmdLine, cwd)
	if len(targets) == 0 {
		return finishPrePushAllow(opts.Agent, stdout)
	}

	enforceDeny := opts.BlockOnError || opts.Strict
	seenRoots := make(map[string]bool)
	var denyReasons []string

	for _, target := range targets {
		dir := opts.RootOverride
		if strings.TrimSpace(dir) == "" {
			dir = target.Dir
		}
		if !isInsideGitWorkTree(dir) {
			continue
		}
		repoRoot := gitdiff.DetectRoot(dir)
		absRoot, err := filepath.Abs(repoRoot)
		if err != nil {
			absRoot = repoRoot
		}

		if target.MutatesHEADBefore {
			stats.RecordPrePushGuard(opts.Agent, absRoot, stats.BlockKindCompound, enforceDeny)
			denyReasons = append(denyReasons, fmt.Sprintf("mp-lint pre-push gate blocked compound command in %s: HEAD is modified before `git push` in the same shell invocation, so the exact commit tree cannot be verified before execution. Run `git commit` (or other HEAD-updating commands) first, then run `git push` as a separate command.", absRoot))
			continue
		}

		if target.PushAll {
			stats.RecordPrePushGuard(opts.Agent, absRoot, stats.BlockKindPushAll, enforceDeny)
			denyReasons = append(denyReasons, fmt.Sprintf("mp-lint pre-push gate blocked git push in %s: `--all`/`--branches`/`--mirror` can push unscanned branches; push the checked-out branch explicitly so mp-lint can verify its exact diff.", absRoot))
			continue
		}

		allTagOnly, refReason, refBlocked := validatePushRefspecs(absRoot, target.Refspecs)
		if refBlocked {
			stats.RecordPrePushGuard(opts.Agent, absRoot, stats.BlockKindRefspec, enforceDeny)
			denyReasons = append(denyReasons, refReason)
			continue
		}
		if allTagOnly {
			// Skip truly tag-only pushes BEFORE marking absRoot as seen so subsequent branch pushes
			// in the same command (e.g., `git push origin v1.0 && git push origin main`) are still checked.
			continue
		}

		if seenRoots[absRoot] {
			continue
		}
		seenRoots[absRoot] = true

		reason, blocked := evaluateRepoPrePush(ctx, absRoot, target.TargetBranch, opts)
		if blocked {
			denyReasons = append(denyReasons, reason)
		}
	}

	if len(denyReasons) == 0 {
		return finishPrePushAllow(opts.Agent, stdout)
	}

	combined := strings.Join(denyReasons, shellLineFeed+shellLineFeed)
	if !opts.BlockOnError && !opts.Strict {
		_, _ = io.WriteString(stderr, combined+shellLineFeed)
		return finishPrePushAllow(opts.Agent, stdout)
	}
	return finishPrePushDeny(opts.Agent, stdout, combined)
}

func validatePushRefspecs(repoRoot string, refspecs []string) (allTagOnly bool, reason string, blocked bool) {
	if len(refspecs) == 0 {
		return false, "", false
	}
	headCommit := gitResolveCommit(repoRoot, gitRefHEAD)
	nonTagCount := 0
	for _, spec := range refspecs {
		cleanSpec := strings.TrimPrefix(spec, shellPlusPrefix)
		parts := strings.SplitN(cleanSpec, shellColon, maxRefParts)
		src := strings.TrimSpace(parts[0])
		if src == "" {
			// Delete refspec (`:dst`) — already filtered out unless mixed with non-delete refspecs.
			continue
		}
		isTagDest := len(parts) == 1 || strings.HasPrefix(strings.TrimSpace(parts[1]), gitPrefixRefsTags)
		if isTagDest && isOnlyLocalTag(repoRoot, src) {
			continue
		}
		nonTagCount++
		if src == gitRefHEAD {
			continue
		}
		srcCommit := gitResolveCommit(repoRoot, src)
		if headCommit == "" || srcCommit == "" || srcCommit != headCommit {
			return false, fmt.Sprintf("mp-lint pre-push gate blocked git push in %s: refspec %q pushes source %q (commit %s), which differs from checked-out HEAD (%s). Check out %q before pushing so mp-lint can verify its exact tree.", repoRoot, spec, src, srcCommit, headCommit, src), true
		}
	}
	return nonTagCount == 0, "", false
}

func evaluateRepoPrePush(ctx context.Context, absRoot, targetBranch string, opts PrePushOptions) (string, bool) {
	cfg, err := config.Resolve(absRoot, config.Overrides{})
	if err != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (config error): %v", absRoot, err), true
	}
	pol, err := policy.Resolve(cfg, absRoot)
	if err != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (policy error): %v", absRoot, err), true
	}

	baseRef := strings.TrimSpace(opts.BaseRef)
	if baseRef == "" {
		baseRef = DetectPushBaseRef(absRoot, targetBranch)
	}
	if baseRef == "" {
		return "", false
	}

	if dirtyTracked, statusErr := gitTrackedWorktreeDiffersFromHEAD(absRoot); statusErr != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (git status check failed): %v", absRoot, statusErr), true
	} else if len(dirtyTracked) > 0 {
		stats.RecordPrePushGuard(opts.Agent, absRoot, stats.BlockKindDirty, opts.BlockOnError || opts.Strict)
		preview := strings.Join(dirtyTracked, ", ")
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s: working tree or index has uncommitted changes to tracked files (%s) that differ from HEAD. Commit, restore, or stash tracked changes before pushing so mp-lint scans the exact committed HEAD tree.", absRoot, preview), true
	}

	changes, diffErr := gitdiff.ChangedBetweenBaseAndHEAD(absRoot, baseRef)
	if diffErr != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (git diff against %s failed): %v", absRoot, baseRef, diffErr), true
	}
	if len(changes.Files) == 0 && len(cfg.Plugins) == 0 {
		return "", false
	}

	start := time.Now()
	runRes, runErr := analyzer.RunDetailed(ctx, analyzer.Options{
		Root:               absRoot,
		BaseRef:            baseRef,
		Mode:               modeIncremental,
		Files:              changes.Files,
		Fast:               false,
		AstGrepBin:         cfg.AstGrepBin,
		ExtraRuleDirs:      cfg.RulesDirs,
		Plugins:            cfg.Plugins,
		KnownExternalRules: cfg.KnownExternalRules,
		Policy:             pol,
		AddedLines:         changes.AddedLines,
	})
	if runErr != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (scan error): %v", absRoot, runErr), true
	}

	rep := &types.Report{
		Version:        mplint.Version,
		Mode:           modeIncremental,
		Root:           absRoot,
		BaseRef:        baseRef,
		Complete:       len(runRes.PluginErrors) == 0,
		Timestamp:      time.Now().UTC(),
		FilesChecked:   len(changes.Files),
		AstGrepUsed:    runRes.AstGrepUsed,
		AstGrepVersion: runRes.AstGrepVersion,
		PluginsUsed:    runRes.PluginsUsed,
		Findings:       runRes.Findings,
		Errors:         runRes.PluginErrors,
	}

	if opts.EnableJudge && isJudgeConfigured(cfg) {
		jSum, jOK := judge.Apply(ctx, absRoot, cfg, pol, rep.Findings, runRes.CustomRules)
		rep.Judge = jSum
		if !jOK {
			rep.Complete = false
			if jSum.Error != "" {
				rep.Errors = append(rep.Errors, judgeErrPrefix+jSum.Error)
			}
		}
	}

	rep.DurationMS = time.Since(start).Milliseconds()
	for _, f := range rep.Findings {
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

	blocked := !rep.Complete || rep.BlockingCount > 0 || (opts.Strict && rep.WarningCount > 0)
	enforcedBlocked := blocked && (opts.BlockOnError || opts.Strict)
	ppBlockKind := ""
	if enforcedBlocked {
		if rep.BlockingCount > 0 || (opts.Strict && rep.WarningCount > 0) {
			ppBlockKind = stats.BlockKindCode
		} else {
			ppBlockKind = stats.BlockKindError
		}
	}
	stats.RecordReport(stats.SourcePrePush, opts.Agent, absRoot, rep, enforcedBlocked, ppBlockKind)
	if !blocked {
		return "", false
	}

	fmtName := opts.Format
	if fmtName == "" {
		fmtName = report.FormatAgentMD
	}
	maxItems := opts.MaxItems
	if maxItems <= 0 {
		maxItems = defaultPrePushMaxItems
	}
	rendered, rErr := report.Render(rep, fmtName, maxItems)
	if rErr != nil {
		return fmt.Sprintf("mp-lint pre-push gate blocked git push in %s (base=%s, blocking=%d, complete=%v)", absRoot, baseRef, rep.BlockingCount, rep.Complete), true
	}
	header := fmt.Sprintf("mp-lint pre-push gate blocked git push (repo=%s, base=%s, blocking=%d, warnings=%d, complete=%v). Fix all blocking findings and re-run `mp-lint check --base %s --judge` before pushing:", filepath.Base(absRoot), baseRef, rep.BlockingCount, rep.WarningCount, rep.Complete, baseRef)
	return header + shellLineFeed + rendered, true
}

func isJudgeConfigured(cfg *config.Resolved) bool {
	if cfg == nil || strings.TrimSpace(cfg.Provider) == "" {
		return false
	}
	if strings.TrimSpace(cfg.APIKey) != "" {
		return true
	}
	return strings.EqualFold(cfg.Provider, providerHTTPJudge) && strings.TrimSpace(cfg.BaseURL) != ""
}

// ExtractCommandLine extracts a shell command line and working directory from Claude Code, Codex, or AGY PreToolUse JSON payloads.
func ExtractCommandLine(payload map[string]any) (string, string) {
	cwd, _ := payload[keyCWD].(string)
	if strings.TrimSpace(cwd) == "" {
		cwd, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}

	extractFromMap := func(m map[string]any) string {
		if m == nil {
			return ""
		}
		for _, k := range commandInputKeys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		return ""
	}

	if ti, ok := payload[keyToolInput].(map[string]any); ok {
		if cmd := extractFromMap(ti); cmd != "" {
			return cmd, cwd
		}
	}
	if tc, ok := payload[keyToolCall].(map[string]any); ok {
		if args, ok := tc[keyArgs].(map[string]any); ok {
			if cmd := extractFromMap(args); cmd != "" {
				return cmd, cwd
			}
		}
	}
	return "", cwd
}

type shellWorkKey struct {
	script      string
	cwd         string
	mutatedHEAD bool
}

type shellStackFrame struct {
	stmts  [][]string
	idx    int
	curDir string
}

// ExtractGitPushTargets parses a shell command line (iteratively unwrapping nested `sh -c`/`bash -lc`/`eval` wrappers
// in strict execution order via an explicit stack) and extracts all real code-pushing `git push` targets,
// ignoring quoted strings, comments, heredoc bodies, `--dry-run`, `--delete`, tags-only invocations, and delete-only refspecs.
func ExtractGitPushTargets(commandLine, cwd string) []GitPushTarget {
	seenItems := map[shellWorkKey]bool{{script: commandLine, cwd: cwd, mutatedHEAD: false}: true}
	stack := []shellStackFrame{{
		stmts:  splitShellStatements(stripHeredocBodies(commandLine)),
		idx:    0,
		curDir: cwd,
	}}
	mutatedHEAD := false
	var targets []GitPushTarget

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.idx >= len(top.stmts) {
			stack = stack[:len(stack)-1]
			continue
		}
		tokens := top.stmts[top.idx]
		top.idx++
		if len(tokens) == 0 {
			continue
		}
		idx := skipLeadingAssignmentsAndWrappers(tokens)
		if idx >= len(tokens) {
			continue
		}
		cmd := tokens[idx]
		if cmd == cmdCD || cmd == cmdPushd {
			if idx+1 < len(tokens) {
				nextDir := resolveShellDir(top.curDir, tokens[idx+1])
				if nextDir != "" {
					top.curDir = nextDir
				}
			}
			continue
		}

		if nested, ok := extractNestedShellScript(cmd, tokens[idx+1:]); ok {
			key := shellWorkKey{script: nested, cwd: top.curDir, mutatedHEAD: mutatedHEAD}
			if !seenItems[key] {
				seenItems[key] = true
				stack = append(stack, shellStackFrame{
					stmts:  splitShellStatements(stripHeredocBodies(nested)),
					idx:    0,
					curDir: top.curDir,
				})
			}
			continue
		}

		if !isGitExecutable(cmd) {
			continue
		}
		subcmd, gitDir, subIdx, hasSub := parseGitSubcommand(tokens[idx+1:], top.curDir)
		if !hasSub {
			continue
		}
		if gitHeadMutatingSubcmds[subcmd] {
			mutatedHEAD = true
			continue
		}
		if subcmd != gitSubcmdPush {
			continue
		}
		target, ok := parseGitPushArgs(tokens[idx+1+subIdx+1:], gitDir, mutatedHEAD)
		if ok {
			targets = append(targets, target)
		}
	}
	return targets
}

func extractNestedShellScript(cmd string, args []string) (string, bool) {
	if cmd == cmdEval && len(args) > 0 {
		return strings.Join(args, shellSpaceSep), true
	}
	base := cmd
	if slash := strings.LastIndex(cmd, shellSlash); slash >= 0 {
		base = cmd[slash+1:]
	}
	if !shellInterpreters[base] {
		return "", false
	}
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == shellDoubleDash {
			return "", false
		}
		if shellOptionValueFlags[tok] {
			i++
			continue
		}
		if strings.HasPrefix(tok, shellPlusPrefix) && len(tok) >= minSplitParts {
			continue
		}
		if !strings.HasPrefix(tok, shellDash) || len(tok) < minSplitParts {
			return "", false
		}
		if !strings.HasPrefix(tok, shellDoubleDash) && strings.ContainsRune(tok[1:], shellOptionC) {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

func parseGitSubcommand(args []string, curDir string) (subcmd string, dir string, subIdx int, ok bool) {
	dir = curDir
	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == shellDoubleDash {
			i++
			break
		}
		if !strings.HasPrefix(tok, shellDash) {
			break
		}
		if tok == flagGitDirC && i+1 < len(args) {
			resolved := resolveShellDir(dir, args[i+1])
			if resolved != "" {
				dir = resolved
			}
			i += minSplitParts
			continue
		}
		if tok == flagGitWorkTree && i+1 < len(args) {
			resolved := resolveShellDir(dir, args[i+1])
			if resolved != "" {
				dir = resolved
			}
			i += minSplitParts
			continue
		}
		if strings.HasPrefix(tok, flagGitWorkTreeEq) {
			resolved := resolveShellDir(dir, strings.TrimPrefix(tok, flagGitWorkTreeEq))
			if resolved != "" {
				dir = resolved
			}
			i++
			continue
		}
		if gitGlobalValueFlags[tok] && i+1 < len(args) {
			i += minSplitParts
			continue
		}
		i++
	}
	if i >= len(args) {
		return "", dir, i, false
	}
	return args[i], dir, i, true
}

func parseGitPushArgs(pushArgs []string, dir string, mutatedHEAD bool) (GitPushTarget, bool) {
	var positionals []string
	afterDoubleDash := false
	hasTagsFlag := false
	pushAll := false
	for j := 0; j < len(pushArgs); j++ {
		tok := pushArgs[j]
		if !afterDoubleDash && tok == shellDoubleDash {
			afterDoubleDash = true
			continue
		}
		if !afterDoubleDash && strings.HasPrefix(tok, shellDash) {
			if pushSkipFlags[tok] {
				return GitPushTarget{}, false
			}
			if tok == flagPushTags {
				hasTagsFlag = true
				continue
			}
			if pushAllFlags[tok] {
				pushAll = true
				continue
			}
			if pushValueFlags[tok] && j+1 < len(pushArgs) {
				j++
			}
			continue
		}
		positionals = append(positionals, tok)
	}

	// Only skip `--tags` when there are no explicit refspecs and no `--all`/`--branches`/`--mirror`.
	if hasTagsFlag && !pushAll && len(positionals) < minSplitParts {
		return GitPushTarget{}, false
	}

	// positionals[0] is remote (if provided); positionals[1:] are refspecs.
	var targetBranch string
	var nonDeleteRefspecs []string
	if len(positionals) >= minSplitParts {
		refspecs := positionals[1:]
		allDeletes := true
		for _, spec := range refspecs {
			if !strings.HasPrefix(spec, shellColon) {
				allDeletes = false
				nonDeleteRefspecs = append(nonDeleteRefspecs, spec)
				parts := strings.SplitN(strings.TrimPrefix(spec, shellPlusPrefix), shellColon, maxRefParts)
				dest := parts[len(parts)-1]
				dest = strings.TrimPrefix(dest, gitPrefixRefsHeads)
				if dest != "" && dest != gitRefHEAD && targetBranch == "" {
					targetBranch = dest
				}
			}
		}
		if allDeletes {
			return GitPushTarget{}, false
		}
	}

	return GitPushTarget{
		Dir:               dir,
		TargetBranch:      targetBranch,
		Refspecs:          nonDeleteRefspecs,
		PushAll:           pushAll,
		MutatesHEADBefore: mutatedHEAD,
	}, true
}

func gitTrackedWorktreeDiffersFromHEAD(repoRoot string) ([]string, error) {
	cmd := exec.Command(gitBinName, gitSubcmdStatus, gitFlagPorcelain, gitFlagNoUntracked)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var dirty []string
	for _, raw := range strings.Split(string(out), shellLineFeed) {
		line := strings.TrimRight(raw, shellCarriageReturn)
		if strings.TrimSpace(line) == "" {
			continue
		}
		dirty = append(dirty, strings.TrimSpace(line))
	}
	return dirty, nil
}

// DetectPushBaseRef selects the closest base branch (e.g., origin/dev vs origin/main) for pre-push incremental checks.
func DetectPushBaseRef(repoRoot, targetBranch string) string {
	remoteDefaultRef := gitRemoteDefaultRef(repoRoot)
	if targetBranch != "" && isDefaultBaseBranch(targetBranch, remoteDefaultRef) {
		candidate := gitPrefixOrigin + targetBranch
		if gitRefExists(repoRoot, candidate) {
			return candidate
		}
	}

	var candidates []string
	seen := make(map[string]bool)
	addCandidate := func(ref string) {
		if ref != "" && !seen[ref] && gitRefExists(repoRoot, ref) {
			seen[ref] = true
			candidates = append(candidates, ref)
		}
	}

	// Include upstream branch only when it is a base/parent branch rather than the current or pushed feature branch itself
	// (e.g., tracking origin/dev or a stacked parent PR branch, never origin/<pr-branch>).
	up := gitUpstreamRef(repoRoot)
	if up != "" {
		cur := gitCurrentBranch(repoRoot)
		sameAsCur := isSameBranchRemoteRef(repoRoot, up, cur) && !isDefaultBaseBranch(cur, remoteDefaultRef)
		sameAsTarget := isSameBranchRemoteRef(repoRoot, up, targetBranch) && !isDefaultBaseBranch(targetBranch, remoteDefaultRef)
		if !sameAsCur && !sameAsTarget {
			addCandidate(up)
		}
	}
	for _, ref := range remoteBaseCandidates {
		addCandidate(ref)
	}
	if remoteDefaultRef != "" {
		addCandidate(remoteDefaultRef)
	}
	if len(candidates) == 0 {
		for _, ref := range localBaseCandidates {
			addCandidate(ref)
		}
	}
	// Last-resort fallback for repositories without standard default branches (dev/main/master/origin/HEAD).
	if len(candidates) == 0 {
		if targetBranch != "" {
			addCandidate(gitPrefixOrigin + targetBranch)
		}
		if up != "" {
			addCandidate(up)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	if len(candidates) == 1 {
		return candidates[0]
	}

	bestRef := candidates[0]
	bestDist := math.MaxInt
	for _, ref := range candidates {
		dist, ok := gitCommitsAhead(repoRoot, ref)
		if !ok {
			continue
		}
		if dist < bestDist {
			bestDist = dist
			bestRef = ref
		} else if dist == bestDist && ref == originDevRef && bestRef == originMainRef {
			// When origin/dev is strictly ahead of origin/main and both tie, prefer origin/dev.
			if gitIsAncestor(repoRoot, originMainRef, originDevRef) && !gitIsAncestor(repoRoot, originDevRef, originMainRef) {
				bestRef = ref
			}
		}
	}
	return bestRef
}

func isDefaultBaseBranch(branch, remoteDefaultRef string) bool {
	if branch == "" {
		return false
	}
	for _, b := range localBaseCandidates {
		if branch == b {
			return true
		}
	}
	return remoteDefaultRef != "" && gitPrefixOrigin+branch == remoteDefaultRef
}

func isSameBranchRemoteRef(repoRoot, remoteRef, branch string) bool {
	if remoteRef == "" || branch == "" {
		return false
	}
	if remoteRef == branch || remoteRef == gitPrefixOrigin+branch {
		return true
	}
	if slash := strings.Index(remoteRef, shellSlash); slash > 0 && remoteRef[slash+1:] == branch {
		return gitRefExists(repoRoot, gitPrefixRefsRemotes+remoteRef)
	}
	return false
}

func gitRemoteDefaultRef(repoRoot string) string {
	cmd := exec.Command(gitBinName, gitSubcmdSymbolicRef, gitFlagQuiet, gitFlagShort, gitRefOriginHEAD)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(string(out))
	if !strings.HasPrefix(ref, gitPrefixOrigin) || ref == gitPrefixOrigin+gitRefHEAD || strings.HasPrefix(ref, shellDash) {
		return ""
	}
	return ref
}

func isInsideGitWorkTree(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	cmd := exec.Command(gitBinName, gitArgRevParse, gitFlagInsideTree)
	cmd.Dir = dir
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == keyTrueText
}

func isOnlyLocalTag(repoRoot, ref string) bool {
	if strings.HasPrefix(ref, shellDash) {
		return false
	}
	return gitRefExists(repoRoot, gitPrefixRefsTags+ref) && !gitRefExists(repoRoot, gitPrefixRefsHeads+ref)
}

func gitResolveCommit(repoRoot, ref string) string {
	if strings.HasPrefix(ref, shellDash) {
		return ""
	}
	cmd := exec.Command(gitBinName, gitArgRevParse, gitFlagVerify, gitFlagQuiet, ref+gitCommitSuffix) // #nosec G204 -- fixed git subcommand, ref validated against leading dash
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitRefExists(repoRoot, ref string) bool {
	if strings.HasPrefix(ref, shellDash) {
		return false
	}
	cmd := exec.Command(gitBinName, gitArgRevParse, gitFlagVerify, gitFlagQuiet, ref) // #nosec G204 -- fixed git subcommand, ref validated against leading dash
	cmd.Dir = repoRoot
	return cmd.Run() == nil
}

func gitCurrentBranch(repoRoot string) string {
	cmd := exec.Command(gitBinName, gitArgRevParse, gitFlagAbbrevRef, gitRefHEAD)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	br := strings.TrimSpace(string(out))
	if br == gitRefHEAD {
		return ""
	}
	return br
}

func gitUpstreamRef(repoRoot string) string {
	cmd := exec.Command(gitBinName, gitArgRevParse, gitFlagAbbrevRef, gitFlagSymbolicFull, gitRefUpstream)
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitCommitsAhead(repoRoot, baseRef string) (int, bool) {
	if strings.HasPrefix(baseRef, shellDash) {
		return 0, false
	}
	cmd := exec.Command(gitBinName, gitArgRevList, gitFlagCount, baseRef+gitRefRangeSep+gitRefHEAD) // #nosec G204 -- fixed git subcommand, baseRef validated
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, false
	}
	return n, true
}

func gitIsAncestor(repoRoot, ancestor, descendant string) bool {
	if strings.HasPrefix(ancestor, shellDash) || strings.HasPrefix(descendant, shellDash) {
		return false
	}
	cmd := exec.Command(gitBinName, gitArgMergeBase, gitFlagIsAncestor, ancestor, descendant) // #nosec G204 -- fixed git subcommand, refs validated
	cmd.Dir = repoRoot
	return cmd.Run() == nil
}

func isGitExecutable(cmd string) bool {
	return cmd == gitBinName || strings.HasSuffix(cmd, shellSlash+gitBinName)
}

func skipLeadingAssignmentsAndWrappers(tokens []string) int {
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		if isEnvAssignment(tok) {
			i++
			continue
		}
		if shellWrappers[tok] {
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], shellDash) {
				i++
			}
			continue
		}
		break
	}
	return i
}

func isEnvAssignment(tok string) bool {
	eq := strings.Index(tok, shellEquals)
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for idx, ch := range name {
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
		isDigit := ch >= '0' && ch <= '9'
		if idx == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func resolveShellDir(curDir, target string) string {
	t := strings.TrimSpace(target)
	if t == "" || strings.HasPrefix(t, "$") || strings.Contains(t, "$") {
		return ""
	}
	if t == shellHomeExact {
		if h, err := os.UserHomeDir(); err == nil {
			return h
		}
		return ""
	}
	if strings.HasPrefix(t, shellPrefixHome) {
		if h, err := os.UserHomeDir(); err == nil {
			t = filepath.Join(h, strings.TrimPrefix(t, shellPrefixHome))
		}
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(curDir, t)
	}
	return filepath.Clean(t)
}

func stripHeredocBodies(script string) string {
	lines := strings.Split(strings.ReplaceAll(script, shellCarriageReturn, ""), shellLineFeed)
	var out []string
	var pendingDelims []string

	for _, line := range lines {
		if len(pendingDelims) > 0 {
			if strings.TrimSpace(line) == pendingDelims[0] {
				pendingDelims = pendingDelims[1:]
			}
			continue
		}
		out = append(out, line)
		pendingDelims = append(pendingDelims, extractHeredocDelimiters(line)...)
	}
	return strings.Join(out, shellLineFeed)
}

func extractHeredocDelimiters(line string) []string {
	var delims []string
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == shellEscapeBackslash && !inSingle && i+1 < len(line) {
			i++
			continue
		}
		if ch == shellQuoteSingle && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == shellQuoteDouble && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		if ch == shellCommentHash {
			break
		}
		if strings.HasPrefix(line[i:], shellHeredocOp) {
			// Ignore bash here-strings `<<<`.
			if i+heredocMinPrefixLen < len(line) && line[i+heredocMinPrefixLen] == '<' {
				i += heredocMinPrefixLen
				continue
			}
			j := i + heredocMinPrefixLen
			if strings.HasPrefix(line[i:], shellHeredocStripOp) {
				j++
			}
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			start := j
			var b strings.Builder
			for j < len(line) {
				c := line[j]
				if c == ' ' || c == '\t' || c == ';' || c == '&' || c == '|' || c == ')' {
					break
				}
				if c == shellQuoteSingle || c == shellQuoteDouble || c == shellEscapeBackslash {
					j++
					continue
				}
				b.WriteByte(c)
				j++
			}
			if j > start && b.Len() > 0 {
				delims = append(delims, b.String())
			}
			i = j - 1
		}
	}
	return delims
}

func splitShellStatements(script string) [][]string {
	var stmts [][]string
	var curStmt []string
	var curTok strings.Builder
	hasTok := false
	inSingle := false
	inDouble := false

	flushTok := func() {
		if hasTok {
			curStmt = append(curStmt, curTok.String())
			curTok.Reset()
			hasTok = false
		}
	}
	flushStmt := func() {
		flushTok()
		if len(curStmt) > 0 {
			stmts = append(stmts, curStmt)
			curStmt = nil
		}
	}

	for i := 0; i < len(script); i++ {
		ch := script[i]
		if inSingle {
			if ch == shellQuoteSingle {
				inSingle = false
			} else {
				curTok.WriteByte(ch)
			}
			hasTok = true
			continue
		}
		if inDouble {
			if ch == shellEscapeBackslash && i+1 < len(script) {
				i++
				curTok.WriteByte(script[i])
			} else if ch == shellQuoteDouble {
				inDouble = false
			} else {
				curTok.WriteByte(ch)
			}
			hasTok = true
			continue
		}
		if ch == shellEscapeBackslash && i+1 < len(script) {
			i++
			if script[i] != '\n' {
				curTok.WriteByte(script[i])
				hasTok = true
			}
			continue
		}
		switch ch {
		case shellQuoteSingle:
			inSingle = true
			hasTok = true
		case shellQuoteDouble:
			inDouble = true
			hasTok = true
		case shellCommentHash:
			if !hasTok {
				for i < len(script) && script[i] != '\n' {
					i++
				}
				flushStmt()
			} else {
				curTok.WriteByte(ch)
			}
		case ' ', '\t', '\r':
			flushTok()
		case '\n', ';', '|', '&', '(', ')':
			flushStmt()
		default:
			curTok.WriteByte(ch)
			hasTok = true
		}
	}
	flushStmt()
	return stmts
}

type agyPrePushResponse struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

type preToolUseHookSpecificOutput struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

type claudeCodexPrePushResponse struct {
	HookSpecificOutput preToolUseHookSpecificOutput `json:"hookSpecificOutput"`
}

func finishPrePushAllow(agentName string, stdout io.Writer) int {
	if strings.EqualFold(agentName, AgentAGY) {
		out, err := json.Marshal(agyPrePushResponse{Decision: decisionAllow})
		if err == nil {
			_, _ = stdout.Write(append(out, '\n'))
		}
	}
	return 0
}

func finishPrePushDeny(agentName string, stdout io.Writer, reason string) int {
	if strings.EqualFold(agentName, AgentAGY) {
		out, err := json.Marshal(agyPrePushResponse{
			Decision: decisionDeny,
			Reason:   reason,
		})
		if err == nil {
			_, _ = stdout.Write(append(out, '\n'))
		}
		return 0
	}
	// Both Claude Code and Codex honor PreToolUse JSON permissionDecision="deny" on stdout (exit 0).
	resp := claudeCodexPrePushResponse{
		HookSpecificOutput: preToolUseHookSpecificOutput{
			HookEventName:            eventPreToolUse,
			PermissionDecision:       decisionDeny,
			PermissionDecisionReason: reason,
		},
	}
	out, err := json.Marshal(resp)
	if err == nil {
		_, _ = stdout.Write(append(out, '\n'))
	}
	return 0
}

func buildPrePushHookCommand(cliBin, agentName string, blockOnError, strict bool) string {
	parts := []string{cliBin, cliSubcmdHook, subcmdPrePush, flagAgentName, agentName, flagFormatName, formatAgentMD}
	if !blockOnError {
		parts = append(parts, flagNoBlockOnError)
	}
	if strict {
		parts = append(parts, flagStrictName)
	}
	return formatShellCommand(parts)
}
