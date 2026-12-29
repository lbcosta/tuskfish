# Constitution

- A small web app in Go for one person to write down expenses. Standard library only.
- Data lives in one JSON file, written whole, under a lock. An older file must keep loading.
- Errors are handled where they happen; a refusal answers 422 with its message.
- Tenets, in order: reversible before optimal; simple before flexible; what the project has before the ideal tool; visible failure before silent degradation; explicit before magic.
