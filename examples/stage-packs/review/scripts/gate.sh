#!/usr/bin/env bash
# Runs the project's test command and fails the review stage when it fails.
set -euo pipefail

command="${1:?usage: gate.sh <test command>}"
echo "gate: running '$command' in $PWD"
bash -c "$command"
