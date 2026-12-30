#!/usr/bin/env bash
# t NAME COMMAND...: runs the command and says how long it took.
name=$1; shift
a=$(date +%s.%N)
"$@"; code=$?
b=$(date +%s.%N)
awk -v n="$name" -v a="$a" -v b="$b" 'BEGIN { printf "MEASURE\t%s\t%.1f\n", n, b - a }'
exit $code
