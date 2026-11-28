#!/usr/bin/env python3
"""Summarize token counts from Quasar Bridge JSON logs on stdin."""

import json
import sys
from collections import defaultdict


def main():
    fields = (
        "prompt_tokens",
        "prompt_cache_hit_tokens",
        "prompt_cache_miss_tokens",
        "completion_tokens",
    )
    totals = defaultdict(lambda: dict.fromkeys(("calls", *fields), 0))
    for line in sys.stdin:
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        if not isinstance(event, dict) or event.get("msg") != "llm_token_usage":
            continue
        purpose = event.get("purpose")
        if purpose not in ("classification", "answer"):
            continue
        totals[purpose]["calls"] += 1
        for field in fields:
            totals[purpose][field] += event[field]
    for purpose in ("classification", "answer"):
        print(purpose, json.dumps(totals[purpose]))


if __name__ == "__main__":
    main()
