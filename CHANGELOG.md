# Changelog

## 0.2.5

- Fix `DetectPushBaseRef` in the `pre-push` gate so already-pushed PR branches that merge the default branch (e.g. `git merge origin/main`) diff against the default branch (`merge-base(<default-branch>, HEAD)..HEAD`) instead of `origin/<pr-branch>`, eliminating false-positive blocking findings on untouched legacy files brought in from the default branch while still blocking violations introduced in conflict resolutions, preserving stacked PR parent tracking, and honoring `refs/remotes/origin/HEAD` (#2).

## 0.2.4

- Scope unjudged fast lifecycle hooks (`hook run` / `hook stop`) to working-tree added/modified lines against `HEAD` (`git diff --relative --unified=0 HEAD` plus untracked files), avoiding false blocks on untouched legacy lines while still scanning new untracked files in full.
- Add optional `judge_families.<name>.defer_in_fast_hook` policy flag so noisy judge-calibrated rule families can downgrade from `error` to `warning` in unjudged fast hooks while remaining full `error` under `mp-lint check --judge`, `pre-push`, and CI.
- Discover nested monorepo manifests (`package.json`, `tsconfig.json`, `pyproject.toml`, `requirements*.txt`) up to depth 4 in `BuildImportCatalog` (skipping build/vendor/cache directories) to eliminate false `hallucinated-import` warnings in multi-level workspaces.

## 0.2.3

Initial public-ready release of `mp-lint`.

- Single-binary Go CLI with zero Python runtime dependencies, native Go/Python/TypeScript/JavaScript checks, optional `ast-grep` tree-sitter integration, embedded JSON Schemas, default policy, and embedded coding-agent skill.
- One-click multi-agent setup (`mp-lint setup --agent all --scope user`) installing skills, edit-time hooks, and hard-blocking `git push` gates for Claude Code, Codex, and Antigravity (AGY), plus Claude Code plugin marketplace support (`.claude-plugin/`).
- Anti-gaming Agent Work-Order output (`--format agent-md`) with `<untrusted-rule-data>` isolation, SHA-256 file fingerprints, and structured `lint-exception` reason validation.
- Custom review rules (`regex`, `ast-grep`, `judge`) with built-in valid/invalid self-testing (`mp-lint rule test`), declarative cross-layer architecture boundaries (`mp-lint boundary`), and external checker plugins (`mp-lint-plugin/1`).
- 5-layer dynamic threshold policy (`L0` embedded defaults through `L4` CLI/env overrides), optional remote HTTP/HTTPS policy API with ETag/`304`/TTL caching, and strict CI `tighten-only` enforcement.
- Optional BYO semantic judge supporting System One / Decisions endpoints (defaulting to Karpo Platform `karpo-decision-31b`, plus OpenRouter and self-hosted servers), OpenAI-compatible chat endpoints (`logprobs` or JSON batch), and enterprise `http-judge` gateways, with client-side secret redaction, exponential-backoff retries on transient `429`/`5xx`, and offline threshold calibration (`mp-lint judge calibrate`).
- Strictly local aggregate telemetry (`mp-lint stats`, `0600` local file, disabled by default in CI) and prebuilt static release binaries (`linux`/`darwin`, `amd64`/`arm64`) with SHA-256 checksums and a composite GitHub Action (`action.yml`).
