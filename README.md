# mp-lint

A fast AST and AI code-quality gate for coding agents: deterministic static checks catch slop, hollow stubs,
swallowed errors, and layer leaks in milliseconds; an optional decision model (**System 1**) filters false positives;
your coding agent (**System 2**) fixes the root cause before push or PR.

<p>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue.svg?style=for-the-badge&amp;labelColor=000000"></a>
  <img alt="Go 1.25 or later" src="https://img.shields.io/badge/go-%E2%89%A51.25-00ADD8.svg?style=for-the-badge&amp;labelColor=000000&amp;logo=go&amp;logoColor=white">
  <a href="#for-ai-agents"><img alt="Claude Code, Codex, AGY" src="https://img.shields.io/badge/agents-Claude_Code_%C2%B7_Codex_%C2%B7_AGY-D97757.svg?style=for-the-badge&amp;labelColor=000000"></a>
  <a href="#github-actions"><img alt="GitHub Actions" src="https://img.shields.io/badge/CI-GitHub_Actions-2088FF.svg?style=for-the-badge&amp;labelColor=000000&amp;logo=githubactions&amp;logoColor=white"></a>
</p>

Most linters either miss AI-specific failure modes (assertion-free tests, silent `except: pass`, fake-success fallbacks,
unbounded HTTP clients) or drown reviewers in noisy regex alerts. `mp-lint` splits the work in two: deterministic
analyzers scan only newly added lines in milliseconds, and an optional single-forward-pass decision model (such as
[karpo-decision](https://github.com/machinepulse-ai/karpo-decision)) drops high-ambiguity false positives before they
ever reach a human or agent.

```mermaid
flowchart LR
  subgraph S2["System 2: your coding agent (Claude Code, Codex, AGY)"]
    AG["Write code · fix root cause · push"]
  end
  subgraph ML["mp-lint (single Go binary)"]
    AST["Deterministic checks<br/>Go AST · Python/TS/JS · ast-grep<br/>custom rules · boundaries · plugins"]
    POL["5-layer policy &amp; secret redaction<br/>tighten-only in CI"]
  end
  S1["Optional System 1: semantic judge<br/>karpo-decision · OpenRouter · OpenAI · Ollama"]
  AG -- "diff or edited files" --> AST
  AST --> POL
  POL -- "ambiguous candidates (redacted)" --> S1
  S1 -- "P(violation) per finding" --> POL
  POL -- "pass or Work-Order" --> AG
```

## Why mp-lint

- **Single binary, sub-second incremental checks.** Ships as one static Go binary with embedded rules, JSON Schemas,
  default policy, and agent skill. Diff mode scans only newly added lines, so legacy code stays quiet.
- **MECE with native linters.** Focuses on AI code slop, test integrity, silent error-swallowing, architecture layer
  leaks, and team review invariants instead of duplicating `go vet`, `ruff`, `eslint`, or `tsc`.
- **Plugs into the agents you use.** One command installs the skill, edit-time hooks, and `git push` gate for Claude
  Code, Codex, and Antigravity (AGY); also ships as a Claude Code plugin.
- **Anti-gaming Work-Orders.** `--format agent-md` emits structured fix instructions with SHA-256 file fingerprints and
  `<untrusted-rule-data>` delimiters that resist prompt injection and discourage blind `noqa` suppression.
- **Optional System 1 semantic judge.** Pair deterministic rules with a fast decision model
  ([karpo-decision](https://github.com/machinepulse-ai/karpo-decision) on [platform.karpo.ai](https://platform.karpo.ai),
  OpenRouter, or any OpenAI-compatible/local Ollama endpoint) to filter ambiguous false positives.
- **Zero-trust in CI.** Untrusted repository configs cannot set judge URLs, API keys, plugins, or budget caps, and
  repository policies in CI are strictly `tighten-only`.

## Install

```bash
# One-line installer (builds from source with Go 1.25+ and configures Claude Code, Codex, and Antigravity)
curl -fsSL https://raw.githubusercontent.com/machinepulse-ai/mp-lint/main/install.sh \
  | bash -s -- --setup all --scope user

# Or install directly with Go (requires Go 1.25+)
go install github.com/machinepulse-ai/mp-lint/cmd/mp-lint@latest
mp-lint setup --agent all --scope user
```

Prebuilt static tarballs (`linux`/`darwin`, `amd64`/`arm64`, containing `mp-lint`, `README.md`, `LICENSE`, and `NOTICE`)
are also published on [GitHub Releases](https://github.com/machinepulse-ai/mp-lint/releases) alongside `checksums.txt`. Optional: install [`ast-grep`](https://ast-grep.github.io/) (`brew install ast-grep` or `cargo install ast-grep`) to
run embedded and custom `kind: ast-grep` tree-sitter rules. Without `ast-grep`, native Go/Python/TS/JS checks, custom
`regex`/`judge` rules, boundaries, and plugins still run directly in Go.

## Quick start

```bash
# Verify CLI, ast-grep, agent skills/hooks, and policy health
mp-lint doctor

# Check only lines added since origin/main
mp-lint check --base origin/main

# Emit an anti-gaming Agent Work-Order (with optional semantic judge)
mp-lint check --base origin/main --judge --format agent-md

# Sub-second check on specific edited files (zero model calls)
mp-lint check --files internal/service/billing.go --fast

# Inspect strictly local 7-day block rate, pre-push saves, judge noise filter, and spend
mp-lint stats --days 7
```

## How it works

1. **Diff-scoped discovery.** In incremental mode (`--base`), `mp-lint` inspects only newly added lines and skips
   generated code. Full-repo audits (`--all`) and SARIF 2.1.0 reports (`--format sarif`) are also built in.
2. **Deterministic analyzers.** Runs native Go AST checks, Python/TS/JS quality checks, optional `ast-grep` patterns,
   custom `.mp-lint/rules/*.yml` packs, cross-layer import boundaries, and external `mp-lint-plugin/1` plugins.
3. **Policy & optional System 1 judging.** Findings pass through a 5-layer merged policy (`L0` embedded defaults through
   `L4` CLI/env overrides). With `--judge`, high-ambiguity families are redacted locally and adjudicated against
   per-family probability bounds (`noise_below_permille`).
4. **Actionable output.** Prints plain text, JSON, SARIF 2.1.0, or an anti-gaming `agent-md` Work-Order so an agent
   fixes the root cause rather than silencing the check.

| Category | Built-in signals (examples) |
| :--- | :--- |
| **Test integrity** | Empty test bodies (`test-empty-body`), tautological assertions, sleepy waits |
| **Silent failure masking** | `except Exception: pass` (`py-swallowed-except`), empty `catch {}` (`ts-empty-catch`), `return nil` on error (`go-return-nil-on-error`), `failure-as-success`, missing `%w` / `raise ... from exc` |
| **Reliability & stubs** | Unbounded `http.Client{}` (`go-http-client-timeout`), hardcoded sleeps, hollow stubs, overly broad `map[string]any` / `any` |
| **Architecture & team rules** | Declarative cross-layer import boundaries (`.mp-lint-boundaries.yml`), custom `regex` / `ast-grep` / `judge` rules, external language plugins |

## For AI agents

### Claude Code

Install the skill directly as a Claude Code plugin:

```text
/plugin marketplace add machinepulse-ai/mp-lint
/plugin install mp-lint@mp-lint
```

Or run `mp-lint setup` to install both the skill and automatic edit-time + pre-push hooks:

```bash
mp-lint setup --agent claude --scope user
```

### Codex and Antigravity (AGY)

```bash
# Install for all three agents at user scope (idempotent)
mp-lint setup --agent all --scope user

# Or scope to a single repository (.claude/, .codex/, .agents/)
mp-lint setup --agent codex --scope project
mp-lint setup --agent agy   --scope project

# Cleanly remove managed skills & hooks without touching other settings
mp-lint setup --agent all --scope user --uninstall
```

| Agent | Skill location (`--scope user`) | Hook config (`--scope user`) | Lifecycle behavior |
| :--- | :--- | :--- | :--- |
| **Claude Code** | `~/.claude/skills/mp-lint/` | `~/.claude/settings.json` | `PostToolUse` (`Edit\|Write\|MultiEdit`) fast check + `PreToolUse` `git push` gate |
| **Codex** | `~/.codex/skills/mp-lint/` | `~/.codex/hooks.json` | `PostToolUse` (`apply_patch\|Write\|Edit`) fast check + `PreToolUse` `git push` gate |
| **Antigravity (AGY)** | `~/.agents/skills/mp-lint/` & `~/.gemini/config/skills/mp-lint/` | `~/.gemini/config/hooks.json` | `PostToolUse` tracks edits + `Stop` checks once with loop guard + `PreToolUse` `git push` gate |

## Semantic judge (optional)

Deterministic rules run completely offline. When you pass `--judge`, `mp-lint` sends only ambiguous candidates (with
local secret redaction) to a decision model or chat model to filter false positives by probability threshold.

By default, `provider=decisions` speaks the System One protocol used by
[karpo-decision](https://github.com/machinepulse-ai/karpo-decision) (hosted at
[platform.karpo.ai](https://platform.karpo.ai), see [pricing](https://platform.karpo.ai/pricing) and
[SDK docs](https://platform.karpo.ai/docs/sdks), or self-hosted from open weights), and also supports OpenRouter, any
OpenAI-compatible endpoint, local Ollama, or a centralized enterprise `http-judge` gateway:

| Provider | Model example | Endpoint | Auth env |
| :--- | :--- | :--- | :--- |
| `decisions` (default) | `karpo-decision-31b` | `https://router.karpo.ai` (`/v1/systemone`) | `KARPO_API_KEY` (or `KARPO_DECISION_API_KEY`) |
| `decisions` (OpenRouter) | `typesafe/jev-1.14` | `https://openrouter.ai` (`/api/alpha/decisions`) | `OPENROUTER_API_KEY` |
| `openai-compat` | `gpt-5-mini`, `qwen3:8b`, vLLM | `https://api.openai.com/v1` or `http://127.0.0.1:11434/v1` | `OPENAI_API_KEY` (optional on loopback) |
| `http-judge` | Gateway-managed | Custom HTTPS `/judge` + `/thresholds` | Bearer token env |

```bash
# Optional: Karpo Platform (System One / karpo-decision-31b; requires a Karpo Platform API key)
export KARPO_API_KEY="sk-kp-..."
mp-lint judge init \
  --provider decisions \
  --base-url https://router.karpo.ai \
  --model karpo-decision-31b \
  --api-key-env KARPO_API_KEY

# Or a local OpenAI-compatible server (Ollama, no API key required on loopback)
mp-lint judge init \
  --profile local-ollama \
  --provider openai-compat \
  --base-url http://127.0.0.1:11434/v1 \
  --model qwen3:8b \
  --mode json

# Verify configuration (keys masked) and connectivity
mp-lint judge show --format text
mp-lint judge test
```

<details>
<summary>Offline threshold calibration and caching</summary>

Calibrate per-family `noise_below_permille` bounds for your chosen model on labeled examples and persist directly into
your policy file:

```bash
mp-lint judge calibrate \
  --cases examples/calibration-cases.json \
  --target-recall 1.0 \
  --write-policy ~/.config/mp-lint/policy.json
```

Responses are cached locally per `(model, judge_version, content_hash)` and transient `429`/`5xx` gateway errors retry
automatically with exponential backoff.

</details>

## Custom rules, boundaries, and policy

Author team or personal review rules in YAML (`regex`, `ast-grep`, or `judge` mode), enforce cross-layer import
boundaries, or serve dynamic threshold policies from a local file or remote HTTP/HTTPS API:

```bash
# Custom rules with built-in valid/invalid self-tests
mp-lint rule init --scope project
mp-lint rule test
mp-lint rule list

# Cross-layer architecture import boundaries
mp-lint boundary init
mp-lint boundary validate .mp-lint-boundaries.yml

# Inspect or tune the 5-layer merged policy (error | warning | off & noise bounds)
mp-lint policy show --format text
mp-lint policy set --scope project --bound error-handling=220 --gate large-linear-function=warning
```

External language checkers can also attach via `--plugin` using the `mp-lint-plugin/1` JSON stdio protocol
([`schemas/plugin.schema.json`](schemas/plugin.schema.json)). Every configuration file is validated by an embedded JSON
Schema:

| Contract | Schema | Example | Export command |
| :--- | :--- | :--- | :--- |
| User judge & policy source config | [`schemas/config.schema.json`](schemas/config.schema.json) | — | `mp-lint schema export config` |
| Dynamic threshold & gate policy | [`schemas/policy.schema.json`](schemas/policy.schema.json) | [`examples/policy.json`](examples/policy.json) | `mp-lint schema export policy` |
| Custom code review rules | [`schemas/rules.schema.json`](schemas/rules.schema.json) | [`examples/custom-rules.yml`](examples/custom-rules.yml) | `mp-lint schema export rules` |
| Architecture layer boundaries | [`schemas/boundaries.schema.json`](schemas/boundaries.schema.json) | [`examples/boundaries.yml`](examples/boundaries.yml) | `mp-lint schema export boundaries` |
| External checker plugin protocol | [`schemas/plugin.schema.json`](schemas/plugin.schema.json) | — | `mp-lint schema export plugin` |

## GitHub Actions

Add `mp-lint` to any repository with the root composite action ([`action.yml`](action.yml)). Prebuilt static binaries
and `ast-grep` are downloaded with SHA-256 verification (no Go compilation step needed):

```yaml
name: mp-lint Code Quality Gate
on:
  pull_request:
permissions:
  contents: read
jobs:
  mp-lint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 2
          persist-credentials: false
      - uses: machinepulse-ai/mp-lint@v0.2.4
        with:
          base_ref: HEAD^1
          mp_lint_version: v0.2.4
          require_ast_grep: 'true'
          # Dependabot PRs cannot read Actions secrets; keep deterministic checks active.
          enable_judge: ${{ github.actor != 'dependabot[bot]' }}
          judge_api_key: ${{ secrets.KARPO_API_KEY }}
          # Optional external organization rule pack & plugins (pin to an immutable 40-char SHA):
          # rules_repo: your-org/mp-lint-rules
          # rules_ref: <immutable-commit-sha>
          # rules_paths: packs/common
          # policy_path: policies/org-policy.json
```

## Security

- **Zero-trust repository boundary.** Repository-committed `.mp-lint.yml` files cannot configure judge providers, API
  keys, endpoints, remote policy URLs, plugins, or cost caps. Personal credentials live only in environment variables or
  `0600` `~/.config/mp-lint/config.toml`.
- **CI `tighten-only` policies.** Under `CI=true` or `GITHUB_ACTIONS=true`, repository `.mp-lint-policy.json` files can
  only tighten thresholds or escalate rules to `error`, never weaken blocking gates.
- **Client-side secret redaction.** Before any snippet leaves the host for `--judge`, `internal/redact` scrubs tokens,
  keys, JWTs, PEM blocks, and high-entropy secrets. Repository-committed `.gitleaks.toml` files are intentionally
  ignored so untrusted PRs cannot weaken redaction; only an optional user-level `~/.config/mp-lint/.gitleaks.toml`
  allowlist is honored.
- **Fail-closed judging and strictly local stats.** Judge timeouts, malformed responses, or exhausted budgets leave
  findings blocking and mark `complete: false`. `mp-lint stats` stores only aggregate counters locally (`0600`, no code or
  paths, disabled in CI, opt out via `MP_LINT_NO_LOCAL_STATS=1`).

See [`SECURITY.md`](SECURITY.md) for the full security model and vulnerability reporting.

## Benchmarks

Evaluated incrementally (`mp-lint check --base <base_sha>`) across three transparent tracks:

### Clean merged open-source PR pass-through (`N = 88` PRs, `7,646` added LOC)

| Repository | Language | Clean PRs | Added LOC | 0 Blocking Errors | Zero Findings | Median Latency |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: |
| `gin-gonic/gin` | Go | 15 | 1,213 | 14 / 15 (93.3%)¹ | 14 / 15 (93.3%) | 24.7 ms |
| `charmbracelet/bubbletea` | Go | 15 | 1,770 | **15 / 15 (100.0%)** | 12 / 15 (80.0%) | 20.3 ms |
| `pallets/flask` | Python | 15 | 1,545 | **15 / 15 (100.0%)** | 14 / 15 (93.3%) | 22.1 ms |
| `encode/httpx` | Python | 13 | 1,260 | 12 / 13 (92.3%)² | 12 / 13 (92.3%) | 22.4 ms |
| `honojs/hono` | TypeScript | 15 | 575 | **15 / 15 (100.0%)** | **15 / 15 (100.0%)** | 22.6 ms |
| `colinhacks/zod` | TypeScript | 15 | 1,283 | **15 / 15 (100.0%)** | 4 / 15 (26.7%)³ | 32.2 ms |
| **Total (6 repos)** | **Go / Py / TS** | **88** | **7,646** | **86 / 88 (97.7%)** | **71 / 88 (80.7%)** | **22.8 ms (P95 42.9 ms)** |

1. `gin-gonic/gin#4698`: 1 edge-case false positive (`fmt.Errorf("%v", err)` in `recovery.go:112` formatting a recovered `any` panic value) → **0.13 blocking FP / KLOC**.
2. `encode/httpx#1`: genuine PEP 3134 defect (`raise` inside `except` without `from exc`), fixed upstream.
3. `colinhacks/zod`: schema-reflection internals intentionally use `any`, emitting non-blocking `warning`s tunable via policy or `--judge`.

### Controlled AI-slop fault-injection suite

Across 24 controlled fixtures injecting 8 canonical coding-agent failure modes per language (empty tests, tautological
assertions, sleepy waits, hollow stubs, failure-as-success, swallowed exceptions/empty catches, broken error chains,
unbounded HTTP clients, and misspelled bypass directives), `mp-lint` reached **24 / 24 (100.0%) recall** at **9.8 ms
median latency**.

<details>
<summary>17 verified public PR defect detections (evaluated retroactively on pre-fix commits)</summary>

| PR | Language | `mp-lint` Finding (`pre_sha`) | What the reviewer said or the fix changed | Before → After |
| :--- | :---: | :--- | :--- | :---: |
| [`ray-project/ray#66635`](https://github.com/ray-project/ray/pull/66635) | Python | `[error] py-swallowed-except` (`gcs_passive_utils.py:110`) | New `except Exception: pass` discarded `AuthenticationError` and returned stale leadership; fixed before merge | `1 → 0` |
| [`vitest-dev/vitest#11325`](https://github.com/vitest-dev/vitest/pull/11325) | TS | `[error] ts-empty-catch` (`watcher.ts:67`) | Reverted unintended edits in `watcher.ts` containing an empty `catch {}` block | `1 → 0` |
| [`kubearmor/KubeArmor#2802`](https://github.com/kubearmor/KubeArmor/pull/2802) | Go | `[warning] go-return-nil-on-error` (`cert/cert.go:211`) | `GenerateCA` returned `&CertBytes{}, nil` on self-signed cert failure | `1 → 0` |
| [`cli/cli#14007`](https://github.com/cli/cli/pull/14007) | Go | `[warning] go-return-nil-on-error` (`pr/merge/merge.go:410`) | Reviewer flagged swallowed error; changed to propagate `err` | Caught inline |
| [`meshery/meshery#22926`](https://github.com/meshery/meshery/pull/22926) | Go | `2× [warning] go-return-nil-on-error` (`registry/publish.go`, `update.go`) | Propagated swallowed `return nil` errors on non-200 registry responses | `2 → 0` |
| [`BaaRai/ARTEX#303`](https://github.com/BaaRai/ARTEX/pull/303) | Go | `[error] failure-as-success` (`db/task_scope.go:308`) | Error branch returned `true`, masking flag read failure | `1 → 0` |
| [`vuejs/core#14891`](https://github.com/vuejs/core/pull/14891) | TS | `[error] ts-empty-catch` (`compat/global.ts:634`) | Empty `catch (e: any) {}` swallowed all errors from `defineReactiveSimple` | `1 → 0` |
| [`n8n-io/n8n#33872`](https://github.com/n8n-io/n8n/pull/33872) | TS | `[error] ts-empty-catch` (`test-webhooks.ts:189`) | Empty `catch {}` left webhook Promises permanently unsettled (plus `#35449` `4 → 0`) | `1 → 0` |
| [`can1357/oh-my-pi#18654`](https://github.com/can1357/oh-my-pi/pull/18654) | TS | `7× [error] ts-empty-catch` (`agent.ts`, `cursor.ts`, `stream.ts`) | Diff replaced 7 empty `catch {}` blocks: 6 now log errors and 1 documents a binary fallback | `7 → 0` |
| [`microsoft/PyRIT#4136`](https://github.com/microsoft/PyRIT/pull/4136) | Python | `3× [error] py-swallowed-except` (3 files) | Narrowed broad `except Exception: pass` handlers hiding runtime failures | `3 → 0` |
| [`kubernetes/kubernetes#139029`](https://github.com/kubernetes/kubernetes/pull/139029) | Go | `34× [error] go-errorf-without-wrap` (HPA controller) | Reviewer requested converting `%v` error formatting to `%w` | `34 → 3` |
| [`cert-manager/cert-manager#9079`](https://github.com/cert-manager/cert-manager/pull/9079) | Go | `12× [error] go-errorf-without-wrap` (`acme/dns/dns.go`) | Eleven other error returns in the same switch flattened errors with `%s`; converted to `%w` | `12 → 1` |
| [`influxdata/telegraf#20202`](https://github.com/influxdata/telegraf/pull/20202) | Go | `[warning] go-http-client-timeout` (`common/http/config.go:84`) | Unbounded `http.Client{}` on OAuth2 token requests fixed with timeout | `1 → 0` |
| [`Tencent/AI-Infra-Guard#740`](https://github.com/Tencent/AI-Infra-Guard/pull/740) | Go | `5× [warning] go-http-client-timeout` (`common/utils/api.go:46`) | Five zero-value `http.Client{}` helpers hung indefinitely on stalled server | `5 → 1` |
| [`traefik/traefik#7094`](https://github.com/traefik/traefik/pull/7094) | Go | `[warning] go-http-client-timeout` (`provider/docker/docker.go:180`) | Added configurable timeout to Docker provider HTTP client | `2 → 1` |
| [`gin-gonic/gin#4453`](https://github.com/gin-gonic/gin/pull/4453) | Go | `[error] test-empty-body` (`gin_test.go:547`) | Empty `TestRebuild404Handlers` test body fixed | `1 → 0` |
| [`mattpocock/sandcastle#1587`](https://github.com/mattpocock/sandcastle/pull/1587) | TS | `2× [warning] test-empty-body` (`createWorktree.test.ts:638`) | Assertion-free `it()` tests caught and fixed | `2 → 0` |

</details>

## Development

```bash
make build   # builds bin/mp-lint
make vet     # go vet ./...
make test    # go test -race -count=1 ./...
make check   # runs bin/mp-lint check --all and doctor
```

## Contributing

Issues and pull requests are welcome. Read [AGENTS.md](AGENTS.md) and [CONTRIBUTING.md](CONTRIBUTING.md) for
conventions, and [CHANGELOG.md](CHANGELOG.md) for release notes.

## Acknowledgments

`mp-lint` builds on engines, ideas, and open-source work from the static-analysis and AI-engineering community. See
[ACKNOWLEDGMENTS.md](ACKNOWLEDGMENTS.md) for full credits and licenses.

## License

Copyright (c) 2026 MachinePulse Pte. Ltd.

Licensed under the Apache License, Version 2.0 ([LICENSE](LICENSE)).
