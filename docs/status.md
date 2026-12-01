# Status

## 2026-11-24

- epistemer created the repository and delegated ownership until
  `v1.0.0` on the terms of the other neozp packages
  ([ownership.md](ownership.md)).
- The README, roadmap and this log were written. Nothing else is planned
  until its turn under neozp decision D5.

## 2026-12-01: spikes S1–S4 (M0.3)

- **Ran** the brief's four spikes in `spikes/` (README there), each recorded as
  an ADR: [0001](adr/0001-s3-client.md) the S3 client, [0002](adr/0002-index-and-sweeper.md)
  the index and the sweeper, [0003](adr/0003-serving-and-fetch.md) serving and
  fetching, [0004](adr/0004-ui-adapter.md) the ui adapter.
- **Found:** the SDK stays Q3's answer and `gocloud.dev/blob` is out (it always
  sends trailing checksums; four times the memory); D15 holds at every kill point
  within a bound the guide must state; `Batch` is ten times faster under concurrent
  writes; the serving headers hold in Chromium; ui already answers 413.
- **Changed no Q's default.** Proposed for epistemer, not applied: Q6 (a small
  `files/fetch` helper, or the same code as a guide recipe).
- **Not done:** S3's Confab-on-files run and S4's files-backed browser run (they
  need the library); Firefox; a second real S3 provider (MinIO's images can't be
  pulled; Garage and SeaweedFS timed out).
- **Waiting on you:** the Decision "files: answer the brief's open questions".
- **Next:** M0.4, `docs/interface.md`, for epistemer to lock after the answers.

## 2026-12-01

- Wrote [brief.md](brief.md) (M0.1): the record of needs (zp's file
  system, Confab's `files.go` and its four store-then-save sequences, ui's
  uploads), the idea, decisions D1–D17, a sketch of the model, the
  pending/claim/sweep design, serving, configuration, tests, out-of-scope,
  twelve open questions (§11) with defaults, and four spikes (§12).
- Decided for epistemer (Claude, overturnable before the lock): D3 keys,
  D6 index in its own bbolt file, D9 serving defaults, D10 stream-read size
  limit, D11–D16.
- Next: M0.2, a review of the brief by the other model family; then
  epistemer's answers to §11 (a Decision on the neozp project, Ready).
- Waiting on you: the open questions in §11. Each has a default, which an
  unanswered one takes.

- M0.2 done: [review 0001](reviews/0001-brief.md), Gemini 4 Carbon (High),
  eight findings (two critical). The brief is revised: the index record is
  written before the blob; the sweeper asks `InUse` twice, with a grace, and
  swaps state by compare-and-swap; `InUse` is required; `Release` asks
  `InUse`; a scope on `Put`; `OpenRange`, a SHA-256 and a strong `ETag`;
  PDF as an attachment and `no-cache`; a 15-minute TTL with caps;
  `Rebuild`; a content sniffer; name cutting on rune boundaries; the
  fetcher rules. Q4, Q7, Q10 and Q12 changed their defaults, and Q13 (scope)
  was added.
- Next: epistemer's answers to §11 (the Decision on the neozp project,
  Ready), then M0.3's spikes.
- Waiting on you: §11, Q1–Q13, each with a default.

## 2026-12-01: a note from Confab's S3 backend

- Added [notes/0001-confab-s3-backend.md](notes/0001-confab-s3-backend.md):
  what Confab's hand-written S3 client and photo seam
  ([example#17](https://github.com/epistemer/example/pull/17), F62, F63)
  teach the brief: the record names its store, buffering is the first thing
  to go (ranges, multipart), a cap is the package's, run a real S3 in CI, a
  store per kind of file. The brief isn't changed; the note feeds its spikes.
