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
