#!/usr/bin/env bash
# Scores /app/answer.txt against the question's answer with DABstep's own
# scorer: reward 1 when it matches, 0 when it does not or is missing.
set -uo pipefail

mkdir -p /logs/verifier
if python3 /tests/score.py /app/answer.txt /tests/answer.txt; then
  echo 1 > /logs/verifier/reward.txt
else
  echo 0 > /logs/verifier/reward.txt
fi
