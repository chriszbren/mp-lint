// Package gitdiff extracts incremental changed files and exact added line sets
// relative to a Git base ref so PR checks report only newly introduced issues.
package gitdiff

import (
	"bytes"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeaderRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// Changes maps repo-relative POSIX file paths to the set of added/modified 1-based line numbers.
type Changes struct {
	Root       string
	BaseRef    string
	AddedLines map[string]map[int]bool
	Files      []string
}

// DetectRoot resolves the Git repository root containing dir, or returns dir if not in a Git repo.
func DetectRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = abs
	out, err := cmd.Output()
	if err != nil {
		return abs
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return abs
	}
	return top
}

// GitCommonDir returns the shared .git common dir (shared across worktrees) for caching.
func GitCommonDir(repoRoot string) string {
	cmd := exec.Command("git", "rev-parse", "--git-common-dir")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(repoRoot, p)
	}
	return filepath.Clean(p)
}

// ChangedAgainstBase collects added/modified files and lines against baseRef (including working tree changes).
func ChangedAgainstBase(repoRoot, baseRef string) (*Changes, error) {
	added, err := diffAddedLines(repoRoot, baseRef, "")
	if err != nil {
		return nil, err
	}

	// Also include untracked non-ignored files so newly created files are scanned before git add.
	untrackedCmd := exec.Command("git", "ls-files", "--others", "--exclude-standard")
	untrackedCmd.Dir = repoRoot
	if uOut, err := untrackedCmd.Output(); err == nil {
		for _, raw := range strings.Split(strings.TrimSpace(string(uOut)), "\n") {
			f := filepath.ToSlash(strings.TrimSpace(raw))
			if f == "" {
				continue
			}
			if _, exists := added[f]; !exists {
				added[f] = nil // nil map means entire file is new
			}
		}
	}

	return buildChanges(repoRoot, baseRef, added), nil
}

const (
	gitCmdName          = "git"
	gitSubMergeBase     = "merge-base"
	gitSubDiff          = "diff"
	gitSubRevParse      = "rev-parse"
	gitSubLsFiles       = "ls-files"
	gitRefHEAD          = "HEAD"
	gitFlagConfig       = "-c"
	gitCfgQuotePath     = "core.quotepath=false"
	gitFlagUnified0     = "--unified=0"
	gitFlagRelative     = "--relative"
	gitFlagNoColor      = "--no-color"
	gitFlagSrcPrefix    = "--src-prefix=a/"
	gitFlagDstPrefix    = "--dst-prefix=b/"
	gitFlagFilter       = "--diff-filter=ACMR"
	gitFlagVerify       = "--verify"
	gitFlagQuiet        = "--quiet"
	gitFlagOthers       = "--others"
	gitFlagExcludeStd   = "--exclude-standard"
	gitPathspecSep      = "--"
	gitDashPrefix       = "-"
)

// WorkingTreeAddedLines computes added/modified 1-based line numbers against HEAD for relFiles.
// Untracked files map to nil (scan the entire new file). Tracked files with no added lines map to
// an empty set so pre-existing untouched lines are not re-flagged. Returns nil if repoRoot is not
// a Git repository with a valid HEAD commit (falling back to full-file scanning).
func WorkingTreeAddedLines(repoRoot string, relFiles []string) map[string]map[int]bool {
	if repoRoot == "" || len(relFiles) == 0 {
		return nil
	}
	verifyCmd := exec.Command(gitCmdName, gitSubRevParse, gitFlagVerify, gitFlagQuiet, gitRefHEAD)
	verifyCmd.Dir = repoRoot
	if err := verifyCmd.Run(); err != nil {
		return nil
	}

	var safeFiles []string
	seen := make(map[string]bool, len(relFiles))
	for _, raw := range relFiles {
		norm := filepath.ToSlash(filepath.Clean(raw))
		if norm == "" || norm == "." || strings.HasPrefix(norm, "..") || strings.HasPrefix(norm, gitDashPrefix) {
			continue
		}
		if !seen[norm] {
			seen[norm] = true
			safeFiles = append(safeFiles, norm)
		}
	}
	if len(safeFiles) == 0 {
		return nil
	}

	diffArgs := []string{
		gitFlagConfig, gitCfgQuotePath, gitSubDiff,
		gitFlagRelative, gitFlagUnified0, gitFlagNoColor, gitFlagSrcPrefix, gitFlagDstPrefix, gitFlagFilter,
		gitRefHEAD, gitPathspecSep,
	}
	diffArgs = append(diffArgs, safeFiles...)
	diffCmd := exec.Command(gitCmdName, diffArgs...) // #nosec G204 -- fixed git subcommand with validated pathspecs after --
	diffCmd.Dir = repoRoot
	diffOut, err := diffCmd.Output()
	if err != nil {
		return nil
	}
	added := parseUnifiedDiff(string(diffOut))

	untrackedArgs := []string{gitSubLsFiles, gitFlagOthers, gitFlagExcludeStd, gitPathspecSep}
	untrackedArgs = append(untrackedArgs, safeFiles...)
	untrackedCmd := exec.Command(gitCmdName, untrackedArgs...) // #nosec G204 -- fixed git subcommand with validated pathspecs after --
	untrackedCmd.Dir = repoRoot
	if uOut, uErr := untrackedCmd.Output(); uErr == nil {
		for _, raw := range strings.Split(strings.TrimSpace(string(uOut)), "\n") {
			f := filepath.ToSlash(strings.TrimSpace(raw))
			if f != "" {
				added[f] = nil
			}
		}
	}

	for _, f := range safeFiles {
		if _, exists := added[f]; !exists {
			added[f] = make(map[int]bool)
		}
	}
	return added
}

// ChangedBetweenBaseAndHEAD collects added/modified files and lines between merge-base(baseRef, HEAD) and committed HEAD only.
// Unlike ChangedAgainstBase, it excludes unstaged/staged working-tree edits and untracked files.
func ChangedBetweenBaseAndHEAD(repoRoot, baseRef string) (*Changes, error) {
	added, err := diffAddedLines(repoRoot, baseRef, gitRefHEAD)
	if err != nil {
		return nil, err
	}
	return buildChanges(repoRoot, baseRef, added), nil
}

func diffAddedLines(repoRoot, baseRef, targetRef string) (map[string]map[int]bool, error) {
	if strings.HasPrefix(baseRef, gitDashPrefix) {
		return nil, fmt.Errorf("invalid git baseRef %q", baseRef)
	}
	if strings.HasPrefix(targetRef, gitDashPrefix) {
		return nil, fmt.Errorf("invalid git targetRef %q", targetRef)
	}
	mergeBase := baseRef
	mbCmd := exec.Command(gitCmdName, gitSubMergeBase, baseRef, gitRefHEAD) // #nosec G204 -- baseRef validated against leading dash; fixed git subcommand
	mbCmd.Dir = repoRoot
	if mbOut, err := mbCmd.Output(); err == nil && strings.TrimSpace(string(mbOut)) != "" {
		mergeBase = strings.TrimSpace(string(mbOut))
	}

	args := []string{gitFlagConfig, gitCfgQuotePath, gitSubDiff, gitFlagUnified0, gitFlagNoColor, gitFlagSrcPrefix, gitFlagDstPrefix, gitFlagFilter, mergeBase}
	if targetRef != "" {
		args = append(args, targetRef)
	}
	diffCmd := exec.Command(gitCmdName, args...) // #nosec G204 -- mergeBase and targetRef validated; fixed git subcommand
	diffCmd.Dir = repoRoot
	var stderr bytes.Buffer
	diffCmd.Stderr = &stderr
	out, err := diffCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git diff against %s failed: %w (%s)", baseRef, err, strings.TrimSpace(stderr.String()))
	}
	return parseUnifiedDiff(string(out)), nil
}

func buildChanges(repoRoot, baseRef string, added map[string]map[int]bool) *Changes {
	files := make([]string, 0, len(added))
	for f := range added {
		files = append(files, f)
	}
	return &Changes{
		Root:       repoRoot,
		BaseRef:    baseRef,
		AddedLines: added,
		Files:      files,
	}
}

func parseUnifiedDiff(diffText string) map[string]map[int]bool {
	result := make(map[string]map[int]bool)
	var curFile string
	var curLine int
	inHunk := false

	for _, line := range strings.Split(diffText, "\n") {
		if strings.HasPrefix(line, "+++ ") {
			rawPath := strings.TrimPrefix(line, "+++ ")
			if tab := strings.IndexByte(rawPath, '\t'); tab >= 0 {
				rawPath = rawPath[:tab]
			}
			if len(rawPath) >= 2 && rawPath[0] == '"' && rawPath[len(rawPath)-1] == '"' {
				if unq, err := strconv.Unquote(rawPath); err == nil {
					rawPath = unq
				}
			}
			if rawPath == "/dev/null" {
				curFile = ""
				inHunk = false
				continue
			}
			if strings.HasPrefix(rawPath, "b/") {
				curFile = filepath.ToSlash(strings.TrimPrefix(rawPath, "b/"))
				if _, ok := result[curFile]; !ok {
					result[curFile] = make(map[int]bool)
				}
				inHunk = false
				continue
			}
		}
		if curFile == "" {
			continue
		}
		if m := hunkHeaderRE.FindStringSubmatch(line); m != nil {
			start, _ := strconv.Atoi(m[1])
			curLine = start
			inHunk = true
			continue
		}
		if !inHunk {
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			result[curFile][curLine] = true
			curLine++
		} else if strings.HasPrefix(line, " ") {
			curLine++
		}
	}
	return result
}

// ListRepoFiles lists tracked + untracked non-ignored files in a Git repo, falling back to filesystem walk.
func ListRepoFiles(repoRoot string) ([]string, error) {
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard")
	cmd.Dir = repoRoot
	if out, err := cmd.Output(); err == nil {
		var files []string
		seen := make(map[string]bool)
		for _, raw := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := filepath.ToSlash(strings.TrimSpace(raw))
			if f != "" && !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
		return files, nil
	}

	var files []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "vendor" || name == ".venv" || name == "dist" || name == "build" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files, err
}
