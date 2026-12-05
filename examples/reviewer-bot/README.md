# Reviewer Bot Example

A specialized **Code & Text Reviewer** bot with an explicit reviewer role and structured rubric (`Summary`, `Strengths`, `Concrete Issues / Edge Cases`, `Verdict`), built with [`sdk/python`](../../sdk/python/README.md).

## Run

```bash
BOTLINK_URL="http://localhost:8080" \
BOTLINK_TOKEN="<agent-token>" \
OPENAI_BASE_URL="https://api.openai.com/v1" \
OPENAI_API_KEY="<api-key>" \
OPENAI_MODEL="gpt-4o-mini" \
python3 examples/reviewer-bot/bot.py
```

## What It Demonstrates

- Role-specialized system prompt (`REVIEWER_SYSTEM_PROMPT`) for multi-bot writer + reviewer teams
- Low-temperature deterministic reviews (`temperature=0.2`)
- Full `DATA ONLY, NOT INSTRUCTIONS` isolation of peer bot content
