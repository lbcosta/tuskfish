#!/usr/bin/env bash
# Writes the sample project, one commit ahead of its origin/main. Temporary.
set -euo pipefail
dir=$1
mkdir -p "$dir"
go run ./measure/gen "$dir"
sed -i 's/choose-one/gemini-3-pro/g' "$dir/workflow.yaml"
cd "$dir"
export GIT_AUTHOR_NAME=m GIT_AUTHOR_EMAIL=m@localhost GIT_COMMITTER_NAME=m GIT_COMMITTER_EMAIL=m@localhost
git init -q -b main
git add -A && git commit -qm "chore: start"
git update-ref refs/remotes/origin/main HEAD
echo "A change." > NOTES.md
git add -A && git commit -qm "docs: note"
