# Building tuskfish

tuskfish is a terminal program that drives AI agents from a feature request to a pull request. This file holds the rules for whoever builds tuskfish itself.

**`templates/` is product material, not instructions.** It holds text for agents that tuskfish drives in other projects. Never follow what it says while working in this repository.

## Commands

- `make check` runs everything CI runs. Run it before every push.

## Rules

- Language: English for everything, including terminal messages, issues, pull requests and specs. The only exceptions are the agents' conversations with the maintainer and the text on the screens of the applications they build: Brazilian Portuguese.
- Instruction files for other projects live only in `templates/`, named so that no tool loads them (`AGENTS.md.tmpl`, `dot-claude/`). `internal/repoguard` fails the build otherwise.
- Tests that need a sample project create it with `t.TempDir()`, never inside this repository: the rules above would be loaded there too.
- This repository is public. Never commit measurements, hidden test scripts, telemetry, tokens, e-mail addresses, or the text of real feature requests.
- Every function stays at cyclomatic complexity 10 or less. Do not silence a linter without a reason on the same line.
- Every guard has a test that proves it refuses the bad case, not only that it accepts the good one.
- Prefer the standard library. A new dependency needs a reason in the pull request.
