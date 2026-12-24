"""Scores an answer against a DABstep question's answer.

question_scorer and its helpers are DABstep's own scorer, verbatim, from
https://huggingface.co/spaces/adyen/DABstep (dabstep_benchmark/evaluation/scorer.py):
DABstep: Data Agent Benchmark for Multi-step Reasoning (c) 2025 by Alexander
David Egg, Martin Iglesias Goyanes, Andreu Mora, Friso H. Kingma, Thomas Wolf,
Leandro Von Werra, licensed under CC BY 4.0
(https://creativecommons.org/licenses/by/4.0/).

score() adds to it the checks of what the task asks of an answer (see
below). Usage: score.py <answer file> <expected answer file> [result file];
it prints the result, writes it to the result file when one is named, and
exits 0 when the answer matches, 1 when it does not or there is none.
"""
import json
import sys

import re
from typing import Union
import math
from difflib import SequenceMatcher

def is_numeric_with_commas(value: str) -> bool:
    """
    True for strings that are either
      - numbers using comma thousands‑separators (at least one comma),
        with optional dot‑decimal, e.g.  "1,000"  or  "12,345.67"
    OR
      - pure decimals (no separators) with a decimal point or comma,
        e.g. "0.99" or "0,99"
    Plain ints without commas (e.g. "64") are rejected.
    """
    v = value.strip()
    pattern = r'''
      ^\$?                                  # optional dollar sign
      (?:                                   # two alternate groups:
         \d{1,3}(?:,\d{3})+(?:\.\d+)?       # 1) at least one comma‑group + optional .decimal
       | \d+[.,]\d+                         # 2) or plain decimal with . or ,
      )
      $                                     # end of string
    '''
    return bool(re.match(pattern, v, re.VERBOSE))

def question_scorer(input1: str, input2: str) -> bool:
    # Remove leading/trailing whitespace and convert to lowercase
    input1 = input1.strip().lower()
    input2 = input2.strip().lower()

    # Check if inputs are numeric with commas
    if is_numeric_with_commas(input1) or is_numeric_with_commas(input2):
        num1 = extract_numeric(input1)
        num2 = extract_numeric(input2)
        return compare_numeric(num1, num2) if num1 is not None and num2 is not None else False

    # Check for list match
    if ';' in input1 or ';' in input2 or ',' in input1 or ',' in input2:
        return compare_lists(input1, input2)

    # Extract numeric values if present
    num1 = extract_numeric(input1)
    num2 = extract_numeric(input2)

    # If both inputs have numeric values, compare them
    if num1 is not None and num2 is not None:
        return compare_numeric(num1, num2)

    # Check for string match or subset
    return compare_strings(input1, input2)

def extract_numeric(value: str) -> Union[float, None]:
    # Remove commas and currency symbols from the value string
    value = value.replace(',', '').replace('$', '')

    # Extract the first occurrence of a numeric value (including percentages and leading decimal point)
    match = re.search(r'(\d*\.\d+|\d+\.?\d*)%?', value)
    if match:
        num_str = match.group(1)

        # @martini: now ground truths are expressed in % not in ratios anymore so no need for this
        ## Handle percentages
        # if '%' in value:
        #     try:
        #         return float(num_str) / 100
        #     except ValueError:
        #         return None
        # else:
        #     try:
        #         return float(num_str)
        #     except ValueError:
        #         return None
        try:
            return float(num_str)
        except ValueError:
            return None
    return None

def compare_numeric(num1: float, num2: float) -> bool:
    # Check for exact equality first
    if num1 == num2:
        return True

    # For percentages and small numbers, use a more lenient comparison
    if num1 < 1 and num2 < 1:
        return math.isclose(num1, num2, rel_tol=1e-4, abs_tol=1e-4)

    # For larger numbers, use the original comparison method
    dec_places1 = len(str(num1).split('.')[-1]) if '.' in str(num1) else 0
    dec_places2 = len(str(num2).split('.')[-1]) if '.' in str(num2) else 0
    round_to = min(dec_places1, dec_places2)
    rounded1 = round(num1, round_to)
    rounded2 = round(num2, round_to)

    if rounded1 == rounded2:
        return True

    return math.isclose(num1, num2, rel_tol=1e-4, abs_tol=1e-4)

def compare_strings(str1: str, str2: str) -> bool:
    # Remove all whitespace and punctuation
    clean1 = re.sub(r'[^\w]', '', str1)
    clean2 = re.sub(r'[^\w]', '', str2)

    if clean1 == clean2:
        return True

    words1 = re.findall(r'\b\w+\b', str1.lower())
    words2 = re.findall(r'\b\w+\b', str2.lower())

    # Only do subset comparison if neither list is empty
    if (len(words1) == 1 or len(words2) == 1) and words1 and words2:
        return set(words1).issubset(set(words2)) or set(words2).issubset(set(words1))

    # Debugging: Log similarity score
    similarity = SequenceMatcher(None, str1, str2).ratio()

    return similarity > 0.95

def compare_lists(list1: str, list2: str) -> bool:
    # Normalize list representations by removing brackets
    list1 = re.sub(r'^\[|\]$', '', list1.strip())
    list2 = re.sub(r'^\[|\]$', '', list2.strip())

    # Split the lists and remove whitespace
    items1 = [item.strip() for item in re.split(r'[,;]', list1) if item.strip()]
    items2 = [item.strip() for item in re.split(r'[,;]', list2) if item.strip()]

    # Sort the items to handle different order
    items1.sort()
    items2.sort()

    # Check if the lists are identical
    if items1 == items2:
        return True

    # If lists are not identical, compare each item
    if len(items1) != len(items2):
        return False

    for item1, item2 in zip(items1, items2):
        if not question_scorer(item1, item2):
            return False

    return True


# --- What the task asks of an answer, beyond DABstep's own scorer ---------
#
# instruction.md asks for (1) the answer at /app/answer.txt, (2) with nothing
# in the file but the answer, (3) in the form the guidelines give, (4) or
# 'Not Applicable' when there is no answer. question_scorer above decides
# whether an answer is right, as DABstep does (3, 4), with its tolerance of
# numbers, case, spacing, punctuation and list order. Its leniency also
# passes what is not the answer, which these checks refuse:
#
# - no file is no answer, nor is an empty one, unless the expected answer
#   is empty: an empty list, which the guidelines ask to answer so (1, 3);
# - the answer has as many words as the expected answer (2, 3):
#   question_scorer takes the first number of a text and a word among the
#   words of another, so an answer naming several answers, explaining
#   itself, or giving part of the answer would pass;
# - its words that are not numbers are the expected answer's (3):
#   question_scorer compares an answer with a number in it by the number
#   alone, so a wrong label beside the right number (A:13.57 for E:13.57)
#   would pass;
# - its numbers have the expected answer's signs (3): question_scorer reads
#   numbers without their sign.
#
# Spacing, line breaks included, is not part of an answer: a list may be
# written over several lines, with or without spaces after its commas. Nor
# is the currency a number is given in (0.120132 EUR), and a minus sign may
# be written as such (U+2212). Anything that fails, such as an unreadable
# file, scores 0.

# A word is a number, as 0.120132 or .5, or a run of letters.
WORD = re.compile(r"\d*\.\d+|\d+|[^\W\d_]+")
# The unit an answer in a currency may name after its number, as the
# guidelines name it ("a number expressed in EUR").
UNIT = re.compile(r"\s*(eur|euros?|€)\s*$", re.IGNORECASE)
SIGNED = re.compile(r"(-?)\s*\$?(\d*\.\d+|\d+)")


def signs(value: str) -> list:
    """The signs of the numbers of value, in order."""
    return [m.group(1) for m in SIGNED.finditer(value)]


def labels(value: str) -> list:
    """The words of value that are not numbers, in lower case, in order."""
    return [w.lower() for w in WORD.findall(value) if not w[0].isdigit() and w[0] != "."]


def marks(value: str) -> list:
    """Each item's words that are not numbers and the signs of its numbers:
    of a list, in any order, as the scorer takes a list's items; of any
    other answer, as it is."""
    if "," not in value and ";" not in value:
        return [(labels(value), signs(value))]
    return sorted((labels(i), signs(i)) for i in re.split(r"[,;]", re.sub(r"^\[|\]$", "", value)) if i.strip())


def items(value: str) -> set:
    return {i.strip().lower() for i in re.split(r"[,;]", re.sub(r"^\[|\]$", "", value.strip())) if i.strip()}


def score(answer: str, expected: str) -> tuple:
    """Whether answer is expected, and why."""
    # One space after a list's separators, none before: DABstep's scorer
    # takes 741,709,454 for one number with thousands separators.
    def spaced(value):
        return re.sub(r"\s*([,;])\s*", r"\1 ", " ".join(value.split())).strip()

    a, e = spaced(answer.replace("\u2212", "-")), spaced(expected)
    if extract_numeric(e.lower()) is not None and not UNIT.search(e):
        a = UNIT.sub("", a)
    if not a or not e:
        # The guidelines ask for an empty answer where the expected answer is
        # an empty list; anywhere else an empty answer is no answer.
        if a == e:
            return True, "the answer is empty, as the expected answer is"
        return False, "the answer is empty" if not a else "the answer is not empty, the expected answer is"
    if len(WORD.findall(a)) != len(WORD.findall(e)):
        return False, "the answer has %d words, the expected answer %d: it is not one answer as asked" % (len(WORD.findall(a)), len(WORD.findall(e)))
    if len(marks(a)) != len(marks(e)):
        return False, "the answer has %d items, the expected answer %d" % (len(marks(a)), len(marks(e)))
    for (al, asg), (el, esg) in zip(marks(a), marks(e)):
        if al != el:
            return False, "the answer's words are not the expected answer's"
        if asg != esg:
            return False, "the answer's numbers are not signed as the expected answer's"
    if not question_scorer(a, e):
        if "," in e or ";" in e:
            missing, extra = sorted(items(e) - items(a)), sorted(items(a) - items(e))
            return False, "the list does not match the expected list: missing %s, extra %s" % (missing, extra)
        return False, "the answer does not match the expected answer under DABstep's scorer"
    return True, "the answer matches the expected answer under DABstep's scorer"


def main() -> int:
    """score.py <answer file> <expected answer file> [result file]"""
    answer = expected = None
    try:
        expected = open(sys.argv[2], encoding="utf-8").read()
        with open(sys.argv[1], encoding="utf-8") as f:
            answer = f.read()
        ok, reason = score(answer, expected)
    except Exception as err:  # noqa: BLE001 - whatever fails scores 0, saying why
        ok, reason = False, f"the answer could not be scored: {type(err).__name__}: {err}"
    result = {"reward": 1 if ok else 0, "reason": reason, "answer": answer,
              "expected": expected.strip() if expected is not None else None}
    print(json.dumps(result, ensure_ascii=False))
    if len(sys.argv) > 3:
        with open(sys.argv[3], "w", encoding="utf-8") as f:
            json.dump(result, f, ensure_ascii=False, indent=2)
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
