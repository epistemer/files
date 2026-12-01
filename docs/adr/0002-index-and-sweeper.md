# ADR 0002: The index and the sweeper hold D15, within a stated bound

| | |
|---|---|
| Status | Accepted by Claude (2026-12-01) |
| Date | 2026-12-01 |
| Roadmap item | M0.3 (spike S2) |
| Brief | §5, D4, D6, D15, Q1, Q2, Q9, Q12, [review 0001](../reviews/0001-brief.md) findings 1, 2, 6, 7 |

## Context

Spike S2 (`spikes/s2-index`) built the brief's index in bbolt with protobuf wire
records (hand-encoded with `protowire`; the library uses generated code, as
messages' ADR 0006), a blob store, a test clock and crash points, and `Put`,
`Claim`, `Release`, `Sweep` and `Reconcile` as §5 describes them: the intent
record before the blob, a compare-and-swap on `(state, state_at)`, two `InUse`
questions with a grace between, `Release` consulting `InUse`.

## What the spike showed

- **D15 holds at every kill point.** Eight scenarios: between the intent record
  and the blob; between the blob and the record's fill-in; between the app's
  commit and `Claim`; between the app's row deletion and `Release`; between
  `Release`'s mark and the blob delete; between the blob delete and the record
  delete; between the sweeper's mark and its delete; a file the app holds,
  crash after `Claim`. After a restart (only bbolt and the store carry state)
  and settling sweeps, no file a row holds is gone, no blob is left without a
  record, and nothing survives that no row holds. No blob can exist without a
  record, because the record is written first.
- **`Reconcile` is needed.** A file kept by `Claim` whose app row is later deleted,
  with a crash before `Release`, is neither pending nor releasing: only
  `Reconcile` (kept records past the grace, `InUse` asked) finds it. The brief
  has `Reconcile`; the spike shows what depends on it.
- **Claim against a sweep, 300 interleavings under `-race`:** the committed key's
  blob always survives. A record that commits between the sweeper's two `InUse`
  questions is rescued by the second (the `Claim` that loses the swap gets
  `ErrNotFound`, so the app learns it was late, and the second sweep rescues).
- **A second `Claim` of a kept key is `ErrAlreadyClaimed`;** a `Release` of a key
  some row holds deletes nothing (the cross-record deletion of review finding 2).
- **The bound of D15, shown by a test that documents the loss:** a record that
  commits later than `pending_ttl` plus `release_grace` after `Put` loses its file
  (`Claim` answers `ErrNotFound`). The guide must say "commit within the TTL of
  `Put`", and a long-open form must `Put` late (or raise the TTL).
- **An `InUse` that forgets a table deletes live files at `Reconcile`,** also
  shown by a test. The defences are the brief's: `InUse` mandatory, the warning
  when a sweep rescues an unclaimed key, and `AssertSettled` in the app's tests.

## Measured cost (ext4 SSD, 4 cores, bbolt v1.5.0, every transaction fsyncs)

| | per operation |
|---|---|
| `Put` plus `Claim`, serial, no `Batch` | 7.7 ms (three transactions, about 2.5 ms each) |
| the same, serial, with `Batch` | 9.9 ms (bbolt waits up to its 10 ms `MaxBatchDelay` for company) |
| 16 concurrent writers, no `Batch` | 7.7 ms per operation, about 130 a second |
| 16 concurrent writers, `Batch` | 0.75 ms per operation, about 1,330 a second |
| an index read (`Open`'s and `Serve`'s first step) | 1.5 µs |

The read agrees with epistemer's measurement of 2026-11-12 (1.3 µs). Writes
are the limit of the design, and `Batch` buys ten times under concurrency and
costs a little when alone.

Normalising names to NFC needs `golang.org/x/text/unicode/norm`: the standard
library has none. A stripped program with it is 1,622,176 bytes against
1,507,488 without: 112 KiB. The default stays yes.

## Decision

The design of §5 stands as written, with these settled:

1. The index uses `Batch` with `MaxBatchDelay` set small (1 ms to be measured
   at M-build), so a lone upload doesn't wait ten.
2. The intent record is written before the blob, always; `Store` has no `List`
   in the sweeper's path (the sweeper reads the index).
3. `Claim` answers `ErrNotFound` for a releasing key, and `ErrAlreadyClaimed`
   for a kept one; `Release` asks `InUse`.
4. The guide states the bound (commit within `pending_ttl` of `Put`) and the
   `InUse` hazard.
5. A lease renewal (`Touch`) isn't added: the grace and the second question
   close the race; the bound is the price, and the review's `Touch` would
   shift it, not remove it.

## Open

A saved fsync: the fill-in could be written with `Claim`, making `Put` plus
`Claim` two transactions, not three. It leaves a pending record without a size
until then, which nothing needs, but `Release` of a pending key and the `Rebuild`
from object metadata would have to cope. Not measured; for the build milestone.
