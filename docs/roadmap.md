# Roadmap

The design is [brief.md](brief.md). 
Second of the three new packages (neozp decision D5), after message delivery.

## What the brief started from

- Confab's `internal/confab/files.go` (90 lines), and the cleanup every save does when it stores a file and the record then fails to commit.
- ui's uploads (`ui/forms/files`, ui ADR 0012), which carry stored files by key but store nothing.
- zp's file storage, read as a record of needs: local disk and S3, files from a path, bytes, an upload or a URL, and forced downloads for some content types.

## M0: the brief

| ✓ | Item | Done when |
|---|---|---|
| ☑ | M0.1 `docs/brief.md`: what the record of needs teaches, the idea, decisions (each marked epistemer or Claude), the API sketch, open questions with defaults | written (2026-12-01) |
| ☑ | M0.2 A review by the other model family | [review 0001](reviews/0001-brief.md) (Gemini 4 Carbon (High), 8 findings): fixed or answered in the brief (2026-12-01) |
| ☑ | M0.3 Spikes for the risky decisions | S1 to S4 recorded as [ADRs 0001–0004](adr/) (2026-12-01); two parts wait for a library to run against: S3's Confab-on-files run and S4's files-backed 413 in a browser (both become acceptance tests of the first build milestone), and Firefox |
| ☑ | M0.3b epistemer answers the brief's open questions (§11) | answered 2026-12-02: every default of Q1–Q13 taken (neozp D13) |
| ☑ | M0.4a `docs/interface.md` drafted from the answers | [interface.md](interface.md) (2026-12-02), eight open points in §11 with defaults |
| ☑ | M0.4 `docs/interface.md`, locked by epistemer | locked 2026-12-11 under neozp D18, after amendment A1 (private files and their links); §11's points took their defaults |

## Build (fixed at the lock, 2026-12-11)

| ✓ | Item | Done when |
|---|---|---|
| ☑ | M1 core model: `File`, `ValidKey`, name cleaning, the `Store` interface, `files/local`, `filestest` (memory store, clock, `TestStore`) | `local` and `memory` pass `TestStore`; `-race` (2026-12-11, PR #7) |
| ☑ | M2 the index, `Put`/`PutHeader`/`Open`/`Stat`, `Claim`/`Release`, the sweeper (`Run`), `Reconcile`, `Rebuild`, caps | the spikes' kill points and interleavings (ADR 0002) are tests; `AssertNoOrphans` and `AssertSettled` pass (2026-12-11, PR #8) |
| ☑ | M3 `Serve`, and A1's private files: `Private`, `Link`, `ServeLink` | the header tests (ADR 0003) pass; Chromium checks run in a test (inline PDF with and without the option); `Serve` refuses a private file; a forged, expired, altered and other-subject link are all `ErrLink`; a rotated secret still opens the old link and a dropped one doesn't (2026-12-11, PR #9) |
| ☑ | M4 `files/s3` and `files/wire` (PR #10) | the S3 `TestStore` against an S3-compatible service in CI (ADR 0001) |
| ☑ | M5 `filesschema` and the `files` skill (PR #11); guide (the `InUse` rule, the commit-within-TTL bound, the fetcher rules); CHANGELOG | docs complete; a cross-model review of the code |
| ☐ | M6 ui's `StoredOf` (an amendment asked of ui) and Confab's move: `files.go` and the four sequences gone | Confab's CI green on the release; the Confab-on-files run and the files-backed 413 browser run (the spikes' two open parts) pass |
| ☐ | v0.1.0 | tags `v0.1.0`, `s3/v0.1.0`, `wire/v0.1.0`, `filesschema/v0.1.0` |

Ownership: [ownership.md](ownership.md), delegated by epistemer on
2026-11-24.
