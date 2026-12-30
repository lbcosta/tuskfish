# Setting up

Everything here is done once per computer or once per project. Commands assume `bin/` is in your `PATH`.

## On your computer

1. Build the programs (see the [README](../README.md)).
2. Log in. Each login is stored in `~/.config/tuskfish`, outside every project:
   - `tuskfish login claude` asks for the token printed by `claude setup-token`.
   - `tuskfish login gemini` opens the Gemini login inside its container.
   - `tuskfish login github` asks for a token of the agents' GitHub account.

The agents' account must not be yours: GitHub does not let anyone approve their own pull request. Create a second account, invite it to the project with write access, and give tuskfish a [classic token](https://github.com/settings/tokens/new) of that account, with the scope `public_repo`, or `repo` for a private project. GitHub [does not accept a fine-grained token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#fine-grained-personal-access-tokens-limitations) from an account that is only a collaborator. A classic token opens everything the account can open, so give that account no other project.

## In a project

1. `tuskfish init` writes the settings, the agents and the CI workflow. Pick the Gemini models in `workflow.yaml`.
2. `tuskfish chat constitution` writes the constitution with you. The interview works in a copy, and the text reaches the project when you approve it. Until then, the same command goes back to the interview.
3. In GitHub, protect `main`: require a pull request with one approval, and require the checks `tuskfish` (the CI) and `tuskfish/verify` (the seal that only a finished Verify gives).
4. `tuskfish doctor` says what is still missing, with the page to open and what to choose there.

The CI downloads the program that was published for the version of your tuskfish, and refuses it if its SHA-256 is not the one written in the workflow. When no program was published for that version, the CI compiles it. The images of the checks are downloaded from `ghcr.io` by the digest written in tuskfish, and built when there is none that matches.

When tuskfish changes, run `tuskfish upgrade` in the project. It changes only the files that belong to tuskfish, and commits nothing.

## A feature

| Command | What it does |
| --- | --- |
| `tuskfish chat` | Does everything until the approval: interviews you, writes the spec, checks it, settles what the project already answers and asks you the rest |
| `tuskfish check 001` | For a spec that you edited by hand: the same check, without the first interview |
| `tuskfish approve 001` | Approves the spec, and later the sites to research, the plan or a sensitive file |
| `tuskfish run 001` | Goes on until the pull request, or until it needs you |
| `tuskfish run -step 001` | The same, but after each step it shows what was done, where to read it and what comes next, and waits for you. `approve -step` approves and goes on in this mode. A task that was already done does not pause: its notice comes with the next screen |
| `tuskfish notes 001` | Shows the notes that did not block, none marked. The marked ones become one task, and Verify runs again; the others do not come back |
| `tuskfish status 001` | Shows where the feature is and why it stopped |

A criterion that only describes what the application already does is marked `kept` in the spec, as in `(US-01, functional, kept)`. Its test must pass before the code and after it, while every other test must fail first.

After the merge, `status` of the feature, and `chat` without a number, remove its folder, its branches and its notice issue, unless something there would be lost. The records stay in `~/.local/state/tuskfish/`.

The screens of `check`, `status` and `doctor` begin with the result and end with what to do next. Text is broken between words at 90 columns; only a path or an address alone in its line goes past that.

- `check` says whether the spec passed, or lists the gaps that block it. Then comes what the Spec Reviewer understood (what changes, what stays out, the hardest case), its notes, and under `Next` the commands: to read the spec, to go back to the interview and to approve. With gaps, `Next` has only `tuskfish chat 001`.
- `status` opens with one sentence, such as `Feature 001 is waiting for you: the plan needs your approval.`, then the spec, the tasks and Verify, and `Next`.
- `doctor` lists what `FAILED` first, each with what to do, then what `PASSED`, and ends with `Ready.` or how many things to fix.

Each task of the Builder opens with a line that says what it is about (the title of its first criterion), its criteria and its place, such as `AC-04 · 3 of 5`, and ends with the time of its sessions. While an agent works, the terminal shows one line for each thing it does, such as `reads app.go`, with the time since the session started. A command shows as the short description that the agent gave it, such as `runs the tests`, or as `runs a command`: the command itself is never on the screen. For the agents that write it also shows one thought at a time, a summary of the reasoning in the last lines, up to 4, that each new one replaces. The program of the reviewers does not show it. After 30 seconds of silence, a line in that same place says that the agent is still working and the last thing seen. In a terminal the time of that notice goes on, and it counts the session of that agent only. Outside a terminal nothing is replaced, and each thought is a line of its own. Lines stop at 90 columns, or at the width of a narrower terminal. There is no color outside a terminal, with `TERM=dumb`, or with `NO_COLOR` set to anything. The full record of each session, commands included, stays in `~/.local/state/tuskfish/<owner>-<name>/<feature>/sessions/`.

The screens call each agent by its role. The model behind it is in `workflow.yaml`:

| On the screen | In `workflow.yaml` | What it does |
| --- | --- | --- |
| Planner | `planner` | Writes the plan |
| Tester | `tester` | Writes the acceptance tests, before the code |
| Builder | `builder` | Writes the code |
| Spec Reviewer | `spec-reviewer` | Reads the spec without having seen the interview |
| Plan Reviewer | `plan-reviewer` | Checks whether the spec, the plan, the tasks and the tests agree |
| Code Reviewer | `code-reviewer` | Compares the code with the spec |
| Standards Reviewer | `standards-reviewer` | Reads the change against the project's rules |

Claude and Gemini appear only where you deal with the accounts: `login` and `doctor`.

The pull request has a section, "Found on the way and not fixed", with what the Planner and the Builder declared: defects that the code already had and things left to be done. The Code Reviewer receives the same list, as hints to check.

What a reviewer finds has one of three levels:

| Level | Meaning | What happens |
| --- | --- | --- |
| Gap | Someone could not build or test a criterion without asking | The work stops |
| Recommended | It would change what is built or tested, and the fix is small, or it breaks a rule of the constitution or of `AGENTS.md` | You decide. `tuskfish chat 001` takes it to the interview |
| Optional | Wording, organization, or a case too rare to matter | Nothing. You can leave it |

In a terminal, `Recommended` is yellow and `Optional` is grey; gaps are red.

The definition that the reviewers receive is in `templates/prompts/notes.md`.

The notes of the Code Reviewer, the points of the Standards Reviewer and what an agent left open can become work, whatever their level. `run -step` offers them when Verify ends, and `tuskfish notes 001` at any time after the plan. Space marks, Enter confirms, and Esc or q leaves without deciding. Outside a terminal you type their numbers. In the background nothing asks, and the pull request says how to choose.

Questions end in `[Y/n]` or `[y/N]`, and Enter picks the capital letter. It is "no" where a "yes" ignores a warning, gives a permission or deletes something. What was typed before the question appeared is discarded.

While something runs, `docker ps --filter name=tuskfish --format "table {{.Names}}\t{{.Status}}"` shows who is working: `tuskfish-interview-...`, `tuskfish-planner-...`, `tuskfish-checks-...`. `tuskfish-proxy` stays: it is the network filter that every agent goes through.

What tuskfish shows about a feature and what you answer are also kept, each line with its time, in `~/.local/state/tuskfish/<owner>-<name>/<feature>/screen.log`. The file never goes to the repository, and you can delete it without breaking anything. The conversation of the constitution, once approved, is kept in `constitution-conversations/`, beside the features.

`run` can be repeated: it continues from the last finished step. If you stop in the middle of Verify, Verify starts again.

Three files grow with the project, and no agent that writes code can change them:

| File | Who changes it |
| --- | --- |
| `constitution.md` | You, in `tuskfish chat constitution` |
| `GLOSSARY.md` | The spec interview, and you approve it with the spec |
| `docs/allowed-sites.md` | `tuskfish approve`, one site at a time, when the Planner asks to research |
