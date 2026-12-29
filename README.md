# tuskfish

A terminal program that takes a feature from request to pull request with AI agents: Claude writes, Gemini reviews, and plain scripts check everything that does not need judgment.

**Status:** under construction. Nothing here is ready to use.

- `tuskfish`: drives the workflow, outside the agents' containers.
- `meter`: records errors and cost per feature, with and without tuskfish. It works on its own.

## Build

Needs only Docker and Git. The programs land in `bin/`.

```
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e CGO_ENABLED=0 -v "$PWD:/src" -w /src golang:1.27-bookworm go build -o bin/ ./cmd/tuskfish ./cmd/meter
```

How to set up a computer and a project, and the commands of a feature: [docs/setup.md](docs/setup.md). How the comparison is measured: [docs/meter.md](docs/meter.md).

## Development

Requires Go 1.27, Git and Make. `make check` runs the same checks as CI. Building rules are in [AGENTS.md](AGENTS.md).

## Credits

The interviews, the glossary and part of the planning rules come from the skills of [Matt Pocock](https://github.com/mattpocock/skills), and the reader without context from the [Elephant-Goldfish Model](https://github.com/google/elephant-goldfish-model). Details and licenses in [CREDITS.md](CREDITS.md).
