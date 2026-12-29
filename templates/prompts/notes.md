What is not a blocker goes in `notes`. The maintainer reads each note alone and has to decide what to do with it, so each one has a level:

- `recommended`: it would change what is built or tested, and the fix is small. You would make it before going on.
- `optional`: wording, organization, or a case too rare to matter. The work can stay as it is.

Before you choose the level, look for a rule of `constitution.md` or `AGENTS.md` that the work does not follow. For example, "every new behavior comes with a test" makes a missing test a broken rule, even if the code is right today. Copy the words of the rule in `rule`. A script looks for them, and a broken rule is always recommended. Without a rule, leave `rule` empty.

`if_left_as_is` names the real consequence for the user. If there is none, say so.

Do not raise the level of a note to be safe: a list where everything is recommended helps nobody. No note is a normal answer.
