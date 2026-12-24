"""Checks score.py against the cases in cases.json: each answer, or no
answer file at all when it is null, must get its reward. Run it from
anywhere: python3 selftest.py; it exits 1 when a case fails."""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from score import score  # noqa: E402

expected = open(os.path.join(HERE, "answer.txt"), encoding="utf-8").read()
failed = 0
for case in json.load(open(os.path.join(HERE, "cases.json"), encoding="utf-8")):
    if case["answer"] is None:
        ok, reason = False, "there is no answer"
    else:
        ok, reason = score(case["answer"], expected)
    got = 1 if ok else 0
    mark = "ok  " if got == case["reward"] else "FAIL"
    failed += got != case["reward"]
    print(f"{mark} {case['why']}: {case['answer']!r} -> {got} ({reason})")
sys.exit(1 if failed else 0)
