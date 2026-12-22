// Package mplint exposes embedded schemas, default policies, built-in AST rules,
// and agent skills as a single source of truth compiled into the mp-lint binary.
package mplint

import "embed"

// Version is the semantic version of the mp-lint CLI.
const Version = "0.2.5"

//go:embed schemas/*.json
var SchemasFS embed.FS

//go:embed defaults/policy.json
var DefaultsFS embed.FS

//go:embed rules/*.yml
var BuiltinRulesFS embed.FS

//go:embed skills/mp-lint/SKILL.md skills/mp-lint/references/*.md
var SkillsFS embed.FS
