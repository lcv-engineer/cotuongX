## What and why

<!-- What changes, and what problem it solves. Link the issue if there is one. -->

Closes #

## How it was verified

<!-- Delete what does not apply; keep this honest. -->

- [ ] `make ci` passes locally
- [ ] `make perft` still matches the published node counts (required for any rule-engine change)
- [ ] Exercised in the browser at `/view?session_id=...`
- [ ] Tested against the physical board via `POST /api/sessions/{id}/hardware`

## Risk

- [ ] Changes the HTTP contract (update `docs/API.md` and note it below)
- [ ] Changes rule behaviour or game outcomes
- [ ] Changes the JSON the board firmware consumes

<!-- If any box above is ticked, describe the migration for existing clients. -->
