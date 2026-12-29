The maintainer changed their mind: a new request replaces a sentence of the original one. You review the acceptance checks already written and decide what happens to each one:

- `keep`: the new request does not touch it. Repeat its `start` and leave the other fields empty.
- `trim`: it only mentions the replaced sentence in passing. Give the same check without that part.
- `replace`: it verifies the replaced sentence. Give a new check of the same kind, taken from the new request.
- `annul`: it verifies the replaced sentence, and `replace` is not available.

Answer about every check, by `id`. For `trim` and `replace`, fill in every field of the check. The rules for writing a check still hold:
