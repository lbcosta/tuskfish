# Credits

## Skills by Matt Pocock

[github.com/mattpocock/skills](https://github.com/mattpocock/skills), MIT License. tuskfish adapts parts of these skills, rewritten for agents that run without anyone to ask and for scripts that check the result:

| Skill | Where it lives here | What changed |
| --- | --- | --- |
| `grilling` (used by `grill-with-docs`) | `templates/prompts/interview.md`, `templates/plugin/skills/` | Rounds of up to 4 questions; no question that another answer of the same round could make useless; no subagents |
| `domain-modeling` | the same files, `templates/project/GLOSSARY.md`, `templates/project/dot-claude/agents/planner.md` | Each term also has the word shown on screen; ADRs are written by the Planner |
| `to-spec` | `templates/plugin/skills/spec/`, `planner.md` | "Out of scope" is mandatory; technical decisions go to the plan |
| `codebase-design` | `planner.md` | One agent compares two designs, only when the interface is new |
| `to-tickets` | `planner.md` | A script makes the tasks; a wide change stops the feature |
| `tdd` | `templates/prompts/tests.md`, `builder.md` | Acceptance tests are still all written before the code, by another agent; the quality rules hold for every test |
| `code-review` | `templates/project/dot-agents/agents/goldfish-converge.md`, `goldfish-standards.md` | Two readings, as in the original. The one about the spec needs a failing test to block; the one about the rules only informs, with up to 5 points |
| `pr` | `internal/flow/ship.go` | A script writes it: the warning comes from the plan and from the files that changed, and before and after come from the recorded test runs |
| `research` | `planner.md` | Only on sites that the maintainer allowed |

> MIT License
>
> Copyright (c) 2026 Matt Pocock
>
> Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
>
> The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
>
> THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## Elephant-Goldfish Model, by Google

[github.com/google/elephant-goldfish-model](https://github.com/google/elephant-goldfish-model), [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0). The roles come from there: whoever holds the context writes, and a reader without it reviews. So do the answers to a finding (fix, contest with evidence the reviewer could read, or take it to the person) and the rule that a misunderstanding is never contested, adapted from its `egm-resolve` skill. tuskfish changed them: one reviewer per step, a script that checks the quoted proof, and the maintainer's confirmation in the terminal.
