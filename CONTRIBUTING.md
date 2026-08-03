# Contributing

## Getting set up

You need Go (the version in `go.mod`) and nothing else. cotuongX has no
third-party dependencies.

```bash
git clone https://github.com/lcv-back/cotuongX.git
cd cotuongX
make run
```

Open <http://localhost:8080/view?session_id=demo>.

```bash
make help     # every available target
make ci       # everything the pipeline checks, in the same order
```

If `make ci` is green, CI will be too — with one exception noted below.

## The workflow

```
main ──────────────────────────────────────────────►
  └── feature/<phase>-<slug> ──► PR ──► CI ──► squash merge
```

- `main` is always releasable. Never commit to it directly.
- One branch per deliverable. Name it after the roadmap phase it belongs to:
  `feature/phase5-sqlite-repository`, `fix/sse-heartbeat-timeout`.
- Rebase on `main` rather than merging it in, so the history stays linear.

### Commits

[Conventional Commits](https://www.conventionalcommits.org/). The release
changelog is generated from them, so the subject line is user-facing text.

```
feat(engine): add transposition table to the alpha-beta search
fix(store): close the GetOrCreate race that reset concurrent sessions
docs(api): document the 409 vs 422 split
```

Scopes in use: `engine`, `store`, `api`, `ui`, `hw`, `ci`, `docs`, `deps`.

Explain *why* in the body when it is not obvious. The diff already shows what.

### Pull requests

Fill in the template honestly — particularly the verification section. "I ran it
and it looked fine" is a valid answer; a ticked box that was not actually checked
is not.

A PR needs: green CI, a filled template, and one approving review.

## Testing expectations

| Change | Required |
|---|---|
| Rule engine | `make perft` must still match published node counts, plus a case for the specific rule |
| Search | A position-based test asserting the move it should find, not just that it returns one |
| Store | A concurrency case if it touches locking |
| API | An `httptest` case covering the status code, not only the happy path |
| UI | Manual verification, noted in the PR |

Two things are non-negotiable:

**Perft.** Any change to move generation, blocking, check detection or
make/unmake must keep `TestPerftInitialPosition` passing. Those numbers are
published ground truth; a wrong one means a wrong rule, whatever else still
passes.

**Position restoration.** The search mutates the caller's `*Game` and must
restore it exactly. `TestSearchRestoresThePosition` and
`TestMakeUnmakeRestoresPosition` guard this. A single leaked move corrupts every
later request on that session.

### The race detector

CI runs `go test -race` on Linux, Windows and macOS. Locally it needs a C
toolchain (`CGO_ENABLED=1`), which not every Windows setup has. If `make
test-race` cannot run for you, say so in the PR and let CI cover it — do not
skip the concurrency test itself.

## Code conventions

The existing code is the specification. Before adding to a file, read enough of
it to match its comment density, naming and structure.

A few rules that are specific to this codebase:

- **`internal/xiangqi` stays pure.** No I/O, no HTTP, no goroutines, no globals
  beyond the Zobrist table. Every function operates on a `*Game` the caller
  exclusively owns. This is what keeps it testable and reusable.
- **`internal/store` owns all synchronisation.** If you find yourself reaching
  for a mutex anywhere else, the design has gone wrong.
- **Reads hand out clones.** Never return a pointer to live session state.
- **Comment the *why*.** `// captures first so alpha-beta gets move ordering for
  free` earns its place; `// loop over moves` does not.
- **User-facing rule messages are in Vietnamese**; identifiers, comments and
  documentation are in English.
- **Errors wrap sentinels.** Use `%w` with the errors in `xiangqi` and `store` so
  the HTTP layer can map them to accurate status codes with `errors.Is`.

## Changing the HTTP contract

The board firmware and the web viewer both consume it, and the firmware is harder
to update than the server.

1. Add before you remove. Ship the new field, migrate clients, then delete.
2. Update `docs/API.md` in the same PR.
3. Tick the contract box in the PR template and describe the migration.
4. Anything a client cannot ignore is a minor version bump at minimum.

## Releasing

```bash
git switch main && git pull
git tag -a v0.5.0 -m "Phase 5: persistence and replay"
git push origin v0.5.0
```

The tag triggers `release.yml`, which re-runs the full suite, cross-compiles for
Linux (amd64/arm64/arm), Windows and macOS, publishes a multi-arch image to GHCR,
and creates a GitHub release with checksummed archives and a generated changelog.

Versioning is [SemVer](https://semver.org/) against the HTTP contract:

- **Major** — a breaking contract change
- **Minor** — new endpoints or fields, new rules, engine strength
- **Patch** — fixes that change no contract

A release is cut when a roadmap phase closes, not on a schedule.

## Security

Do not open a public issue for a vulnerability. Email the maintainer with what
you found and how to reproduce it.

In scope and worth reporting: anything that lets a client move for a side it does
not control, escape the session ID allow-list, exhaust memory or CPU, or get
content into a viewer's page.
