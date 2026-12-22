// Package types defines the core domain structures shared across mp-lint.
package types

import "time"

const (
	SeverityError   = "error"
	SeverityWarning = "warning"

	GateError   = "error"
	GateWarning = "warning"
	GateOff     = "off"

	ProviderAuto         = "auto"
	ProviderDecisions    = "decisions"
	ProviderOpenAICompat = "openai-compat"
	ProviderHTTPJudge    = "http-judge"

	ModeAuto     = "auto"
	ModeLogprobs = "logprobs"
	ModeJSON     = "json"

	RuleKindRegex   = "regex"
	RuleKindAstGrep = "ast-grep"
	RuleKindJudge   = "judge"
	RuleKindBuiltin = "builtin"

	PolicySourceFile = "file"
	PolicySourceHTTP = "http"

	PolicySchemaURL = "https://raw.githubusercontent.com/machinepulse-ai/mp-lint/main/schemas/policy.schema.json"
)

// Finding represents a single diagnostic reported by a deterministic or semantic analyzer.
type Finding struct {
	Rule             string   `json:"rule"`
	Family           string   `json:"family,omitempty"`
	Severity         string   `json:"severity"`
	File             string   `json:"file"`
	Line             int      `json:"line"`
	Column           int      `json:"column,omitempty"`
	Language         string   `json:"language,omitempty"`
	Message          string   `json:"message"`
	FixHint          string   `json:"fix_hint,omitempty"`
	Snippet          string   `json:"snippet,omitempty"`
	Engine           string   `json:"engine"`
	Exception        string   `json:"exception,omitempty"`
	JudgeProbability *float64 `json:"judge_probability,omitempty"`
	JudgeNoise       bool     `json:"judge_noise,omitempty"`
	JudgeEscalated   bool     `json:"judge_escalated,omitempty"`
}

// IsBlocking returns true if the finding blocks CI/hooks.
func (f Finding) IsBlocking() bool {
	return f.Severity == SeverityError && f.Exception == "" && !f.JudgeNoise
}

// RuleMeta describes a registered built-in or custom rule for listing and documentation.
type RuleMeta struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Severity    string   `json:"severity"`
	Languages   []string `json:"languages"`
	Family      string   `json:"family,omitempty"`
	Source      string   `json:"source"`
	Message     string   `json:"message"`
	FixHint     string   `json:"fix_hint,omitempty"`
	Description string   `json:"description,omitempty"`
}

// PolicySource configures a local file or remote HTTP/HTTPS dynamic policy endpoint.
type PolicySource struct {
	Type             string `json:"type" yaml:"type"`
	Path             string `json:"path,omitempty" yaml:"path,omitempty"`
	URL              string `json:"url,omitempty" yaml:"url,omitempty"`
	AuthEnv          string `json:"auth_env,omitempty" yaml:"auth_env,omitempty"`
	AuthToken        string `json:"auth_token,omitempty" yaml:"auth_token,omitempty"`
	TTLSeconds       int    `json:"ttl_seconds,omitempty" yaml:"ttl_seconds,omitempty"`
	TimeoutSeconds   int    `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
	MaxResponseBytes int64  `json:"max_response_bytes,omitempty" yaml:"max_response_bytes,omitempty"`
}

// JudgeProfileConfig represents a single provider/policy configuration block.
type JudgeProfileConfig struct {
	Provider               string            `json:"provider,omitempty" yaml:"provider,omitempty"`
	BaseURL                string            `json:"base_url,omitempty" yaml:"base_url,omitempty"`
	Model                  string            `json:"model,omitempty" yaml:"model,omitempty"`
	Mode                   string            `json:"mode,omitempty" yaml:"mode,omitempty"`
	APIKeyEnv              string            `json:"api_key_env,omitempty" yaml:"api_key_env,omitempty"`
	APIKey                 string            `json:"api_key,omitempty" yaml:"api_key,omitempty"`
	Headers                map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	PolicyURL              string            `json:"policy_url,omitempty" yaml:"policy_url,omitempty"`
	PolicyFile             string            `json:"policy_file,omitempty" yaml:"policy_file,omitempty"`
	PolicySource           *PolicySource     `json:"policy_source,omitempty" yaml:"policy_source,omitempty"`
	MaxQuestionsPerRequest *int              `json:"max_questions_per_request,omitempty" yaml:"max_questions_per_request,omitempty"`
	MaxCostUSDPerRun       *float64          `json:"max_cost_usd_per_run,omitempty" yaml:"max_cost_usd_per_run,omitempty"`
	InputCostPer1M         *float64          `json:"input_cost_per_1m,omitempty" yaml:"input_cost_per_1m,omitempty"`
	OutputCostPer1M        *float64          `json:"output_cost_per_1m,omitempty" yaml:"output_cost_per_1m,omitempty"`
	TimeoutSeconds         *int              `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
}

// UserConfig is the top-level personal configuration document (~/.config/mp-lint/config.*).
type UserConfig struct {
	Schema        string                        `json:"$schema,omitempty" yaml:"$schema,omitempty"`
	SchemaVersion int                           `json:"schema_version,omitempty" yaml:"schema_version,omitempty"`
	Profile       string                        `json:"profile,omitempty" yaml:"profile,omitempty"`
	Judge         *JudgeProfileConfig           `json:"judge,omitempty" yaml:"judge,omitempty"`
	Profiles      map[string]JudgeProfileConfig `json:"profiles,omitempty" yaml:"profiles,omitempty"`
	RulesDirs     []string                      `json:"rules_dirs,omitempty" yaml:"rules_dirs,omitempty"`
	Plugins       []string                      `json:"plugins,omitempty" yaml:"plugins,omitempty"`
	AstGrepBin    string                        `json:"ast_grep_bin,omitempty" yaml:"ast_grep_bin,omitempty"`
}

// RuleParams stores configurable numeric knobs for built-in deterministic rules.
type RuleParams struct {
	LargeFunctionMaxLines  int `json:"large_function_max_lines,omitempty" yaml:"large_function_max_lines,omitempty"`
	ContextLines           int `json:"context_lines,omitempty" yaml:"context_lines,omitempty"`
	TestStringsContainsMax int `json:"test_strings_contains_max,omitempty" yaml:"test_strings_contains_max,omitempty"`
	GoPackageMaxFiles      int `json:"go_package_max_files,omitempty" yaml:"go_package_max_files,omitempty"`
	LiteralRepeatThreshold int `json:"literal_repeat_threshold,omitempty" yaml:"literal_repeat_threshold,omitempty"`
}

// JudgeFamily defines a semantic judge rule family in Policy.
type JudgeFamily struct {
	Version         string   `json:"version,omitempty" yaml:"version,omitempty"`
	Description     string   `json:"description,omitempty" yaml:"description,omitempty"`
	Question        string   `json:"question" yaml:"question"`
	Rules           []string `json:"rules,omitempty" yaml:"rules,omitempty"`
	Escalate        string   `json:"escalate,omitempty" yaml:"escalate,omitempty"`
	ContextLines    int      `json:"context_lines,omitempty" yaml:"context_lines,omitempty"`
	DeferInFastHook bool     `json:"defer_in_fast_hook,omitempty" yaml:"defer_in_fast_hook,omitempty"`
}

// Policy represents the merged dynamic threshold, gate, and judge family policy.
type Policy struct {
	Schema                 string                 `json:"$schema,omitempty" yaml:"$schema,omitempty"`
	SchemaVersion          int                    `json:"schema_version" yaml:"schema_version"`
	CalibratedForModel     string                 `json:"calibrated_for_model,omitempty" yaml:"calibrated_for_model,omitempty"`
	JudgeVersion           string                 `json:"judge_version,omitempty" yaml:"judge_version,omitempty"`
	NoiseBelowPermille     map[string]int         `json:"noise_below_permille" yaml:"noise_below_permille"`
	GateOverrides          map[string]string      `json:"gate_overrides,omitempty" yaml:"gate_overrides,omitempty"`
	KnownExternalRules     []string               `json:"known_external_rules,omitempty" yaml:"known_external_rules,omitempty"`
	MaxQuestionsPerRequest int                    `json:"max_questions_per_request,omitempty" yaml:"max_questions_per_request,omitempty"`
	MaxCostUSDPerRun       float64                `json:"max_cost_usd_per_run,omitempty" yaml:"max_cost_usd_per_run,omitempty"`
	MaxCostUSDSet          bool                   `json:"-" yaml:"-"`
	RuleParams             RuleParams             `json:"rule_params,omitempty" yaml:"rule_params,omitempty"`
	JudgeFamilies          map[string]JudgeFamily `json:"judge_families,omitempty" yaml:"judge_families,omitempty"`
	PolicySources          []string               `json:"policy_sources,omitempty" yaml:"-"`
	CalibrationWarning     string                 `json:"calibration_warning,omitempty" yaml:"-"`
}

// CustomRuleJudgeSpec configures semantic judging on a custom rule.
type CustomRuleJudgeSpec struct {
	Family               string `json:"family" yaml:"family"`
	Question             string `json:"question" yaml:"question"`
	DefaultBoundPermille int    `json:"default_bound_permille,omitempty" yaml:"default_bound_permille,omitempty"`
	ContextLines         int    `json:"context_lines,omitempty" yaml:"context_lines,omitempty"`
}

// RuleExamples holds positive/negative self-test fixtures for custom rules.
type RuleExamples struct {
	Valid   []string `json:"valid,omitempty" yaml:"valid,omitempty"`
	Invalid []string `json:"invalid,omitempty" yaml:"invalid,omitempty"`
}

// CustomRule defines one user-authored code review rule.
type CustomRule struct {
	ID             string               `json:"id" yaml:"id"`
	Kind           string               `json:"kind" yaml:"kind"`
	Severity       string               `json:"severity" yaml:"severity"`
	Languages      []string             `json:"languages,omitempty" yaml:"languages,omitempty"`
	Paths          []string             `json:"paths,omitempty" yaml:"paths,omitempty"`
	ExcludePaths   []string             `json:"exclude_paths,omitempty" yaml:"exclude_paths,omitempty"`
	Pattern        string               `json:"pattern,omitempty" yaml:"pattern,omitempty"`
	ExcludePattern string               `json:"exclude_pattern,omitempty" yaml:"exclude_pattern,omitempty"`
	SkipComments   *bool                `json:"skip_comments,omitempty" yaml:"skip_comments,omitempty"`
	AstGrep        map[string]any       `json:"ast_grep,omitempty" yaml:"ast_grep,omitempty"`
	Judge          *CustomRuleJudgeSpec `json:"judge,omitempty" yaml:"judge,omitempty"`
	Message        string               `json:"message" yaml:"message"`
	FixHint        string               `json:"fix_hint,omitempty" yaml:"fix_hint,omitempty"`
	Examples       *RuleExamples        `json:"examples,omitempty" yaml:"examples,omitempty"`
	SourceFile     string               `json:"-" yaml:"-"`
}

// CustomRulePack is the top-level document for .mp-lint/rules/*.yml files.
type CustomRulePack struct {
	Schema        string       `json:"$schema,omitempty" yaml:"$schema,omitempty"`
	SchemaVersion int          `json:"schema_version" yaml:"schema_version"`
	Rules         []CustomRule `json:"rules" yaml:"rules"`
}

// BoundaryRule defines a declarative cross-layer import constraint.
type BoundaryRule struct {
	ID            string   `json:"id" yaml:"id"`
	Language      string   `json:"language" yaml:"language"`
	Severity      string   `json:"severity,omitempty" yaml:"severity,omitempty"`
	From          []string `json:"from" yaml:"from"`
	ExcludeFrom   []string `json:"exclude_from,omitempty" yaml:"exclude_from,omitempty"`
	ForbidImports []string `json:"forbid_imports,omitempty" yaml:"forbid_imports,omitempty"`
	AllowImports  []string `json:"allow_imports,omitempty" yaml:"allow_imports,omitempty"`
	Message       string   `json:"message" yaml:"message"`
}

// BoundaryPack is the top-level document for .mp-lint-boundaries.yml.
type BoundaryPack struct {
	Schema        string         `json:"$schema,omitempty" yaml:"$schema,omitempty"`
	SchemaVersion int            `json:"schema_version" yaml:"schema_version"`
	Rules         []BoundaryRule `json:"rules" yaml:"rules"`
}

// JudgeSummary summarizes semantic judge execution for a scan report.
type JudgeSummary struct {
	Enabled        bool     `json:"enabled"`
	Status         string   `json:"status"`
	Provider       string   `json:"provider,omitempty"`
	Model          string   `json:"model,omitempty"`
	EffectiveMode  string   `json:"effective_mode,omitempty"`
	Asked          int      `json:"asked"`
	Cached         int      `json:"cached"`
	OverCap        int      `json:"over_cap"`
	NoiseFiltered  int      `json:"noise_filtered"`
	Calls          int      `json:"calls"`
	InputTokens    int      `json:"input_tokens"`
	OutputTokens   int      `json:"output_tokens"`
	EstimatedCost  float64  `json:"estimated_cost_usd"`
	RedactionCount int      `json:"redaction_count"`
	PolicySources  []string `json:"policy_sources,omitempty"`
	Warning        string   `json:"warning,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// PluginRequest is sent as JSON on stdin to external checker plugins (mp-lint-plugin/1).
type PluginRequest struct {
	SchemaVersion int              `json:"schema_version"`
	Root          string           `json:"root"`
	BaseRef       string           `json:"base_ref,omitempty"`
	Mode          string           `json:"mode"`
	Files         []string         `json:"files"`
	AddedLines    map[string][]int `json:"added_lines,omitempty"`
}

// PluginResponse is parsed from stdout JSON emitted by external checker plugins (mp-lint-plugin/1).
type PluginResponse struct {
	SchemaVersion int       `json:"schema_version"`
	Plugin        string    `json:"plugin"`
	DeclaredRules []string  `json:"declared_rules,omitempty"`
	SelfFiltered  bool      `json:"self_filtered,omitempty"`
	Findings      []Finding `json:"findings"`
	Errors        []string  `json:"errors,omitempty"`
}

// Report is the structured output of `mp-lint check`.
type Report struct {
	Version        string        `json:"version"`
	Mode           string        `json:"mode"`
	Root           string        `json:"root"`
	BaseRef        string        `json:"base_ref,omitempty"`
	Complete       bool          `json:"complete"`
	Timestamp      time.Time     `json:"timestamp"`
	DurationMS     int64         `json:"duration_ms"`
	FilesChecked   int           `json:"files_checked"`
	AstGrepUsed    bool          `json:"ast_grep_used"`
	AstGrepVersion string        `json:"ast_grep_version,omitempty"`
	PluginsUsed    []string      `json:"plugins_used,omitempty"`
	BlockingCount  int           `json:"blocking_count"`
	WarningCount   int           `json:"warning_count"`
	NoiseCount     int           `json:"noise_count"`
	ExceptionCount int           `json:"exception_count"`
	Findings       []Finding     `json:"findings"`
	Judge          *JudgeSummary `json:"judge,omitempty"`
	Errors         []string      `json:"errors,omitempty"`
}
