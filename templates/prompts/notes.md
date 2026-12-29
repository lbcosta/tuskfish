What is not a blocker goes in `notes`, and each note says what you advise, because the maintainer reads it alone and has to decide what to do with it.

- `worth_fixing` is true only when the note would change what is built or tested, and the fix is a line in the spec. Wording, organization and cases too rare to matter are false.
- `if_left_as_is` names the real consequence for the user. If there is none, say so.

Do not raise the level of a note to be safe: a list where everything is worth fixing helps nobody. No note is a normal answer.
