# tuskfish

A terminal program that takes a feature from request to pull request with AI agents: Claude writes, Gemini reviews, and plain scripts check everything that does not need judgment.

**Status:** under construction. Nothing here is ready to use.

- `tuskfish`: drives the workflow, outside the agents' containers.
- `meter`: records errors and cost per feature, with and without tuskfish. It works on its own.

## Development

Requires Go 1.27, Git and Make. `make check` runs the same checks as CI. Building rules are in [AGENTS.md](AGENTS.md).
