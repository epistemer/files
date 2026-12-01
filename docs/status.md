# Status

## 2026-11-24

- epistemer created the repository and delegated ownership until
  `v1.0.0` on the terms of the other neozp packages
  ([ownership.md](ownership.md)).
- The README, roadmap and this log were written. Nothing else is planned
  until its turn under neozp decision D5.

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
