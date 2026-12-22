package analyzer

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/machinepulse-ai/mp-lint/internal/schema"
	"github.com/machinepulse-ai/mp-lint/internal/types"
)

var (
	boundaryCandidates = []string{
		".mp-lint-boundaries.yml",
		".mp-lint-boundaries.yaml",
		filepath.Join(".mp-lint", "boundaries.yml"),
		filepath.Join(".mp-lint", "boundaries.yaml"),
	}
	pyImportRE     = regexp.MustCompile(`^\s*(?:import\s+([A-Za-z_][A-Za-z0-9_.]*)|from\s+([A-Za-z_.][A-Za-z0-9_.]*)\s+import\b)`)
	tsImportRE     = regexp.MustCompile(`(?:^\s*import\s+(?:[\s\S]*?\s+from\s+)?['"]([^'"]+)['"]|require\s*\(\s*['"]([^'"]+)['"]\s*\))`)
	reqLineRE      = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)`)
	pyprojectDepRE = regexp.MustCompile(`["']([A-Za-z0-9][A-Za-z0-9._-]*)(?:[\[<>=!~;\s].*)?["']`)
)

// LoadBoundaries loads repository declarative layer import boundaries if configured.
func LoadBoundaries(repoRoot string) (*types.BoundaryPack, string, error) {
	if repoRoot == "" {
		return nil, "", nil
	}
	for _, rel := range boundaryCandidates {
		p := filepath.Join(repoRoot, rel)
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(p) // #nosec G304 -- reads repository boundary manifest under repoRoot
		if err != nil {
			return nil, "", fmt.Errorf("failed reading boundaries %s: %w", p, err)
		}
		pack, err := schema.ValidateBoundaryPackRaw(raw)
		if err != nil {
			return nil, "", fmt.Errorf("invalid boundaries %s: %w", p, err)
		}
		return pack, p, nil
	}
	return nil, "", nil
}

type importedRef struct {
	Line int
	Path string
	Raw  string
}

// CheckBoundaries evaluates declarative cross-layer import boundaries for one source file.
func CheckBoundaries(pack *types.BoundaryPack, relPath, lang, content string) []types.Finding {
	if pack == nil || len(pack.Rules) == 0 {
		return nil
	}
	normLang := lang
	if normLang == "tsx" {
		normLang = "typescript"
	} else if normLang == "jsx" {
		normLang = "javascript"
	}

	var matching []types.BoundaryRule
	for _, rule := range pack.Rules {
		if strings.ToLower(rule.Language) != normLang {
			continue
		}
		if matchesAnyGlob(relPath, rule.From) && !matchesAnyGlob(relPath, rule.ExcludeFrom) {
			matching = append(matching, rule)
		}
	}
	if len(matching) == 0 {
		return nil
	}

	imports := extractImports(relPath, normLang, content)
	var findings []types.Finding
	for _, rule := range matching {
		for _, imp := range imports {
			if matchesAnyImport(imp.Path, rule.AllowImports) {
				continue
			}
			if matchesAnyImport(imp.Path, rule.ForbidImports) {
				sev := rule.Severity
				if sev == "" {
					sev = types.SeverityError
				}
				findings = append(findings, types.Finding{
					Rule:     "layer-import-boundary",
					Severity: sev,
					File:     relPath,
					Line:     imp.Line,
					Language: lang,
					Message:  fmt.Sprintf("[%s] %s (imported %q)", rule.ID, rule.Message, imp.Path),
					FixHint:  "Invert the dependency via an interface or move shared contracts to a permitted lower layer.",
					Snippet:  imp.Raw,
					Engine:   types.RuleKindBuiltin,
				})
			}
		}
	}
	return findings
}

func extractImports(relPath, lang, content string) []importedRef {
	var out []importedRef
	switch lang {
	case "go":
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, relPath, content, parser.ImportsOnly)
		if err != nil {
			return nil
		}
		for _, imp := range file.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			out = append(out, importedRef{
				Line: fset.Position(imp.Pos()).Line,
				Path: p,
				Raw:  imp.Path.Value,
			})
		}
	case "python":
		for i, line := range strings.Split(content, "\n") {
			m := pyImportRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			target := m[1]
			if target == "" {
				target = m[2]
			}
			out = append(out, importedRef{Line: i + 1, Path: target, Raw: strings.TrimSpace(line)})
		}
	case "typescript", "javascript":
		for i, line := range strings.Split(content, "\n") {
			m := tsImportRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			target := m[1]
			if target == "" {
				target = m[2]
			}
			out = append(out, importedRef{Line: i + 1, Path: target, Raw: strings.TrimSpace(line)})
		}
	}
	return out
}

func matchesAnyGlob(relPath string, globs []string) bool {
	slash := filepath.ToSlash(relPath)
	for _, g := range globs {
		if matchGlob(slash, filepath.ToSlash(g)) {
			return true
		}
	}
	return false
}

func matchesAnyImport(imp string, patterns []string) bool {
	for _, p := range patterns {
		if p == "" {
			continue
		}
		if strings.Contains(p, "*") {
			if matchGlob(imp, p) {
				return true
			}
		} else if strings.Contains(imp, p) {
			return true
		}
	}
	return false
}

// matchGlob supports ** (any path segments) and * (single segment).
func matchGlob(path, pattern string) bool {
	if pattern == "*" || pattern == "**" {
		return true
	}
	reStr := "^"
	for i := 0; i < len(pattern); i++ {
		if i+1 < len(pattern) && pattern[i] == '*' && pattern[i+1] == '*' {
			if i+2 < len(pattern) && pattern[i+2] == '/' {
				reStr += "(?:.*/)?"
				i += 2
			} else {
				reStr += ".*"
				i++
			}
		} else if pattern[i] == '*' {
			reStr += "[^/]*"
		} else {
			reStr += regexp.QuoteMeta(string(pattern[i]))
		}
	}
	reStr += "$"
	matched, _ := regexp.MatchString(reStr, path)
	return matched
}

// ImportCatalog caches declared dependencies for a repository to catch AI hallucinated imports.
type ImportCatalog struct {
	RepoRoot      string
	HasPyManifest bool
	PyDeclared    map[string]bool
	HasJSManifest bool
	JSDeclared    map[string]bool
	JSPathPrefix  []string
}

const (
	manifestWalkMaxDepth = 4
	pyprojectManifest    = "pyproject.toml"
	packageJSONManifest  = "package.json"
	tsconfigManifest     = "tsconfig.json"
	reqManifestPrefix    = "requirements"
	reqManifestSuffix    = ".txt"

	skipDirGit         = ".git"
	skipDirNodeModules = "node_modules"
	skipDirVendor      = "vendor"
	skipDirDotVenv     = ".venv"
	skipDirVenv        = "venv"
	skipDirDist        = "dist"
	skipDirBuild       = "build"
	skipDirNext        = ".next"
	skipDirOut         = "out"
	skipDirTarget      = "target"
	skipDirTestdata    = "testdata"
	skipDirFixtures    = "fixtures"
	skipDirPycache     = "__pycache__"
)

var skipManifestWalkDirs = map[string]bool{
	skipDirGit:         true,
	skipDirNodeModules: true,
	skipDirVendor:      true,
	skipDirDotVenv:     true,
	skipDirVenv:        true,
	skipDirDist:        true,
	skipDirBuild:       true,
	skipDirNext:        true,
	skipDirOut:         true,
	skipDirTarget:      true,
	skipDirTestdata:    true,
	skipDirFixtures:    true,
	skipDirPycache:     true,
}

// BuildImportCatalog scans Python and JS/TS dependency manifests in repoRoot,
// including nested monorepo workspaces (up to depth 4, skipping vendored/build trees).
func BuildImportCatalog(repoRoot string) *ImportCatalog {
	cat := &ImportCatalog{
		RepoRoot:   repoRoot,
		PyDeclared: make(map[string]bool),
		JSDeclared: make(map[string]bool),
	}
	if repoRoot == "" {
		return cat
	}

	var pyProjectPaths []string
	var reqPaths []string
	var pkgManifests []string
	var tsconfigPaths []string

	_ = filepath.WalkDir(repoRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return nil
		}
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			if skipManifestWalkDirs[d.Name()] {
				return filepath.SkipDir
			}
			depth := strings.Count(filepath.ToSlash(rel), "/") + 1
			if depth > manifestWalkMaxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		switch {
		case name == pyprojectManifest:
			pyProjectPaths = append(pyProjectPaths, path)
		case strings.HasPrefix(name, reqManifestPrefix) && strings.HasSuffix(name, reqManifestSuffix):
			reqPaths = append(reqPaths, path)
		case name == packageJSONManifest:
			pkgManifests = append(pkgManifests, path)
		case name == tsconfigManifest:
			tsconfigPaths = append(tsconfigPaths, path)
		}
		return nil
	})

	for _, pp := range pyProjectPaths {
		raw, err := os.ReadFile(pp) // #nosec G304 -- pyproject.toml manifest walked under repoRoot
		if err != nil {
			continue
		}
		cat.HasPyManifest = true
		for _, m := range pyprojectDepRE.FindAllStringSubmatch(string(raw), -1) {
			cat.PyDeclared[normPyPkg(m[1])] = true
		}
	}
	for _, rp := range reqPaths {
		raw, err := os.ReadFile(rp) // #nosec G304 -- requirements manifest walked under repoRoot
		if err != nil {
			continue
		}
		cat.HasPyManifest = true
		for _, line := range strings.Split(string(raw), "\n") {
			tr := strings.TrimSpace(line)
			if tr == "" || strings.HasPrefix(tr, "#") || strings.HasPrefix(tr, "-") {
				continue
			}
			if m := reqLineRE.FindStringSubmatch(tr); m != nil {
				cat.PyDeclared[normPyPkg(m[1])] = true
			}
		}
	}

	for _, mp := range pkgManifests {
		raw, err := os.ReadFile(mp) // #nosec G304 -- workspace package.json manifest walked under repoRoot
		if err != nil {
			continue
		}
		var pkg struct {
			Name                 string            `json:"name"`
			Dependencies         map[string]string `json:"dependencies"`
			DevDependencies      map[string]string `json:"devDependencies"`
			PeerDependencies     map[string]string `json:"peerDependencies"`
			OptionalDependencies map[string]string `json:"optionalDependencies"`
		}
		if json.Unmarshal(raw, &pkg) == nil {
			cat.HasJSManifest = true
			if pkg.Name != "" {
				cat.JSDeclared[pkg.Name] = true
			}
			for _, m := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDependencies, pkg.OptionalDependencies} {
				for name := range m {
					cat.JSDeclared[name] = true
				}
			}
		}
	}

	seenPrefixes := make(map[string]bool)
	for _, tp := range tsconfigPaths {
		raw, err := os.ReadFile(tp) // #nosec G304 -- tsconfig.json manifest walked under repoRoot
		if err != nil {
			continue
		}
		var ts struct {
			CompilerOptions struct {
				Paths map[string][]string `json:"paths"`
			} `json:"compilerOptions"`
		}
		if json.Unmarshal(raw, &ts) == nil {
			for k := range ts.CompilerOptions.Paths {
				prefix := strings.TrimSuffix(k, "*")
				if prefix != "" && !seenPrefixes[prefix] {
					seenPrefixes[prefix] = true
					cat.JSPathPrefix = append(cat.JSPathPrefix, prefix)
				}
			}
		}
	}
	return cat
}

var pyStdlib = map[string]bool{
	"abc": true, "argparse": true, "ast": true, "asyncio": true, "base64": true,
	"bisect": true, "builtins": true, "collections": true, "concurrent": true, "configparser": true,
	"contextlib": true, "copy": true, "csv": true, "ctypes": true, "dataclasses": true,
	"datetime": true, "decimal": true, "difflib": true, "email": true, "enum": true,
	"errno": true, "fnmatch": true, "fractions": true, "functools": true, "gc": true,
	"glob": true, "gzip": true, "hashlib": true, "heapq": true, "hmac": true,
	"html": true, "http": true, "importlib": true, "inspect": true, "io": true,
	"ipaddress": true, "itertools": true, "json": true, "logging": true, "math": true,
	"mimetypes": true, "multiprocessing": true, "numbers": true, "operator": true, "os": true,
	"pathlib": true, "pickle": true, "platform": true, "plistlib": true, "pprint": true,
	"queue": true, "random": true, "re": true, "secrets": true, "select": true,
	"shlex": true, "shutil": true, "signal": true, "socket": true, "sqlite3": true,
	"ssl": true, "stat": true, "statistics": true, "string": true, "struct": true,
	"subprocess": true, "sys": true, "tarfile": true, "tempfile": true, "textwrap": true,
	"threading": true, "time": true, "tomllib": true, "traceback": true, "types": true,
	"typing": true, "unittest": true, "urllib": true, "uuid": true, "warnings": true,
	"weakref": true, "xml": true, "zipfile": true, "zlib": true, "__future__": true,
}

var pyAliasMap = map[string]string{
	"yaml": "pyyaml", "pil": "pillow", "cv2": "opencv_python", "bs4": "beautifulsoup4",
	"sklearn": "scikit_learn", "skimage": "scikit_image", "dotenv": "python_dotenv",
	"jwt": "pyjwt", "multipart": "python_multipart", "dateutil": "python_dateutil",
	"jose": "python_jose", "magic": "python_magic", "docx": "python_docx",
	"openssl": "pyopenssl", "attr": "attrs", "psycopg2": "psycopg2_binary",
	"serial": "pyserial", "usb": "pyusb", "crypto": "pycryptodome",
	"cryptodome": "pycryptodomex", "git": "gitpython", "fitz": "pymupdf",
	"bson": "pymongo", "dns": "dnspython", "google_protobuf": "protobuf",
}

var nodeBuiltins = map[string]bool{
	"assert": true, "buffer": true, "child_process": true, "cluster": true, "console": true,
	"crypto": true, "dgram": true, "dns": true, "events": true, "fs": true,
	"http": true, "http2": true, "https": true, "module": true, "net": true,
	"os": true, "path": true, "perf_hooks": true, "process": true, "querystring": true,
	"readline": true, "stream": true, "string_decoder": true, "timers": true, "tls": true,
	"tty": true, "url": true, "util": true, "v8": true, "vm": true, "worker_threads": true, "zlib": true,
}

func normPyPkg(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
}

// CheckHallucinatedImports reports third-party imports missing from declared repository manifests.
func CheckHallucinatedImports(cat *ImportCatalog, relPath, lang, content string) []types.Finding {
	if cat == nil {
		return nil
	}
	var findings []types.Finding
	switch lang {
	case "python":
		if !cat.HasPyManifest {
			return nil
		}
		dir := filepath.Dir(filepath.Join(cat.RepoRoot, relPath))
		pyLines := strings.Split(content, "\n")
		for _, imp := range extractImports(relPath, "python", content) {
			if strings.HasPrefix(imp.Path, ".") {
				continue
			}
			// Skip optional imports guarded by a preceding `try:` block.
			if isInsidePyTryBlock(pyLines, imp.Line-1) {
				continue
			}
			parts := strings.Split(imp.Path, ".")
			top := parts[0]
			norm := normPyPkg(top)
			if pyStdlib[top] || cat.PyDeclared[norm] {
				continue
			}
			if mapped, ok := pyAliasMap[norm]; ok && cat.PyDeclared[mapped] {
				continue
			}
			// Handle PEP 420 namespace packages (e.g. `google.cloud.storage` -> `google-cloud-storage`).
			nsMatched := false
			for depth := 2; depth <= len(parts); depth++ {
				joined := normPyPkg(strings.Join(parts[:depth], "_"))
				if cat.PyDeclared[joined] {
					nsMatched = true
					break
				}
				if mapped, ok := pyAliasMap[joined]; ok && cat.PyDeclared[mapped] {
					nsMatched = true
					break
				}
			}
			if nsMatched {
				continue
			}
			if isLocalPythonModule(cat.RepoRoot, dir, top) {
				continue
			}
			findings = append(findings, types.Finding{
				Rule:     "hallucinated-import",
				Severity: types.SeverityWarning,
				File:     relPath,
				Line:     imp.Line,
				Language: lang,
				Message:  fmt.Sprintf("Import %q is neither a Python stdlib/local module nor declared in pyproject.toml/requirements*.txt.", top),
				FixHint:  "Add the real dependency to your manifest or fix the hallucinated module name.",
				Snippet:  imp.Raw,
				Engine:   types.RuleKindBuiltin,
			})
		}
	case "typescript", "tsx", "javascript", "jsx":
		if !cat.HasJSManifest {
			return nil
		}
		for _, imp := range extractImports(relPath, "typescript", content) {
			p := imp.Path
			if strings.HasPrefix(p, ".") || strings.HasPrefix(p, "/") ||
				strings.HasPrefix(p, "node:") || strings.HasPrefix(p, "bun:") ||
				strings.HasPrefix(p, "deno:") || strings.HasPrefix(p, "cloudflare:") ||
				strings.HasPrefix(p, "http:") || strings.HasPrefix(p, "https:") {
				continue
			}
			if matchesPrefix(p, cat.JSPathPrefix) {
				continue
			}
			pkg := jsPackageName(p)
			if nodeBuiltins[pkg] || cat.JSDeclared[pkg] {
				continue
			}
			findings = append(findings, types.Finding{
				Rule:     "hallucinated-import",
				Severity: types.SeverityWarning,
				File:     relPath,
				Line:     imp.Line,
				Language: lang,
				Message:  fmt.Sprintf("Package %q is not declared in package.json dependencies.", pkg),
				FixHint:  "Install and declare the package in package.json or replace the hallucinated import.",
				Snippet:  imp.Raw,
				Engine:   types.RuleKindBuiltin,
			})
		}
	}
	return findings
}

func isInsidePyTryBlock(lines []string, idx int) bool {
	if idx <= 0 || idx >= len(lines) {
		return false
	}
	curIndent := countLeadingSpaces(lines[idx])
	if curIndent == 0 {
		return false
	}
	for j := idx - 1; j >= 0 && idx-j <= 12; j-- {
		tr := strings.TrimSpace(lines[j])
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		ind := countLeadingSpaces(lines[j])
		if ind < curIndent {
			return tr == "try:"
		}
	}
	return false
}

func isLocalPythonModule(repoRoot, fileDir, top string) bool {
	candidates := []string{
		filepath.Join(fileDir, top+".py"),
		filepath.Join(fileDir, top, "__init__.py"),
		filepath.Join(repoRoot, top+".py"),
		filepath.Join(repoRoot, top, "__init__.py"),
		filepath.Join(repoRoot, "src", top+".py"),
		filepath.Join(repoRoot, "src", top, "__init__.py"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return true
		}
	}
	return false
}

func matchesPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func jsPackageName(spec string) string {
	parts := strings.Split(spec, "/")
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}
