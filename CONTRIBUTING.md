# Contributing to Vocalflow

Thanks for considering a contribution! 🎉 Vocalflow is a voice-first CRM for Indian small
businesses, and every kind of contribution helps: code, docs, tests, eval clips, bug reports and
product feedback from real shops.

## Getting started

1. **Set up locally** — see the [README quickstart](README.md#quickstart). You need Docker
   Compose and the provider keys you have (the app degrades gracefully without all of them).
2. **Pick an issue** — or propose one. Docs improvements and test coverage are always welcome.
3. **Branch from `main`** — use a descriptive name, e.g. `feat/tamil-replies` or `fix/echo-gate`.

## Ground rules

- **Money writes go through the committer.** The LLM never touches the database directly: tools
  draft, gates confirm, the verifier checks what the owner said, and the committer writes
  transactionally with an idempotency key and an audit event. Any PR that adds a write path must
  follow this pattern — include a scenario test for it.
- **English replies, Latin-script names** — voice replies are English-only for now, and customer
  or item names must be stored in English letters (the resolver cannot match across scripts).
- **No telemetry by design** — transcripts, names and amounts never become metrics. Do not add
  anything that logs or exports them.
- **Voice recordings never enter git** — `eval/*.wav` and voiceprints are local-only by policy.

## Testing

```bash
make check            # Go unit + integration tests
make db-scenarios     # Mongo scenario tests (run inside the Compose stack)
cd web && npm run build && npm run test:voice
```

If your change touches a money path, add or extend a scenario test in
`api/internal/scenario/integration_test.go` — the existing tests there are the pattern to follow.

## Submitting

1. Make your change with focused commits.
2. Ensure `make check` and the frontend build pass.
3. Open a PR with a short description: what changed, why, and how you tested it.
4. Keep PRs small — a single concern per PR is much easier to review.

## Questions

Open a GitHub issue with your question, or start a Discussion if it is more open-ended.
