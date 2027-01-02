# Changelog

All notable changes to this module and its nested modules (`s3`, `wire` and
`filesschema`). The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- **A most for each uploader** (interface amendment A9): `UploadedBy(scope)` on
  `Put` says who uploads, and the settings `files.max_pending_files_each` and
  `files.max_pending_bytes_each` bound what one may have waiting to be claimed,
  beside the limits that all share. Both are 0 by default, which
  is no limit, as before. Past them `Put` answers the new `ErrUploaderPending`
  (`errors.files.uploader_pending`, 429). A hand-written `Config` sets limits with
  the two getters of `UploaderConfig`, and needs no change without them.
- **`Empty(index)`** says whether an index holds no file, without writing to it.
- `filesschema`: the two settings. Generate the app's settings again after the
  update. `filestest.Config` has them as fields.

### Fixed
- `files.max_pending_files` counts uploads that begin at the same moment too, as
  `files.max_pending_bytes` did.

## [v0.2.0] - 2026-12-22

### Changed (breaking)
- A file's scope is a declared kind and an id (interface amendment A7):
  `DeclareScopeKind`, `ScopeKinds`, `LookupScopeKind`, `ScopeKind.Of`,
  `ScopeKind.All` and the `Scope` type. `WithScope`, `RequireScope`,
  `ServeScope`, `LinkScope` and `File.Scope` take a `Scope` instead of a
  string. Stored files keep their scope: the record still holds the text
  `kind:id`, or `kind` for `All()`, and any other text v0.1 stored reads back
  exactly as it was.
- A scope made by mistake reaches no file (amendment A8). `Of` with an empty
  id, and `Of` or `All` on a kind that isn't declared, give a scope every call
  refuses with the new `ErrBadScope` (`errors.files.bad_scope`), and
  `ServeLink` with `ErrLink`; for a kind as a whole, call `All()`. `Put`
  stores only what a declared kind's `Of` or `All` gives, or no scope, so it
  refuses an older file's scope that neither would give: one whose kind isn't
  declared, or a kind and a colon with no id after it.

## [v0.1.1] - 2026-12-14

Fixes from the cross-model review of 2026-12-14. `s3/v0.1.0` and
`filesschema/v0.1.0` weren't tagged yet, so their fixes go out in those
first tags.

### Fixed
- `Serve`: `?download` now sends the strict sandbox CSP for a PDF too; the
  relaxed PDF policy and its two cross-origin headers are only for a PDF
  shown inline.
- `files/s3`: `WithLogger(nil)` keeps the default logger instead of panicking
  when a clean-up fails.
- `files/s3`: after a failed `CompleteMultipartUpload`, `Put` aborts the upload
  before it deletes the key, so a complete still going on can't land after
  the delete.
- `files/s3`: `OpenRange` with a length that runs past the largest offset
  reads to the end, instead of sending an overflowed range that S3 ignores.
- `files/s3`: `List` stops at the first name past the largest key and starts
  after the names that sort before the smallest, so a shared bucket's other
  objects aren't paged through to fill a page.
- `files/wire` requires `s3` v0.1.0 instead of a local replace, so
  `wire/v0.1.0` can be tagged.
- `filesschema`: `pending_ttl` and `link_ttl` pin their Go names
  (`PendingTTL`, `LinkTTL`), so `files.Config`'s getters don't depend on
  cfgx's built-in initialisms.

## [v0.1.0] - 2026-12-12

The first release, v0.1.0, with `s3/v0.1.0`, `wire/v0.1.0` and
`filesschema/v0.1.0`. The contract is `docs/interface.md`, locked on
2026-12-11 with amendments A1–A6.

### Added
- `files`: `Files` over a `Store` and a bbolt index: `Put` and `PutHeader`
  (name cleaning, type sniffing, size read from the stream, `Accept`,
  `MaxSize`, `WithScope`, pending caps), `Open`, `Stat`, `Each`, `Claim`,
  `Release`, the sweeper (`Run`, `Sweep`), `Reconcile`, `Rebuild`,
  `Compact`, `Recorder` events, and errors under `errors.files.*`.
- `Serve` with safe defaults: `attachment` outside a closed inline list,
  `nosniff`, a sandbox CSP, RFC 6266 names, a strong `ETag`, conditional
  requests and `HEAD` from the index, one range sent to the store as is; `Inline`, `DefaultInline`,
  `CacheControl`, `ServeScope`.
- Private files (A1): `Private`, `Public`, `WithPrivateDefault`, `Link`,
  `ValidFor`, `LinkScope` and `ServeLink`, with signed links bound to one
  subject, `link_ttl`, and a rotating `link_secret`.
- `files/local`: a sharded directory store over `os.OpenRoot` with durable
  writes.
- `files/s3`: an S3-compatible store over the AWS SDK for Go v2, with its own
  multipart upload and bounded memory (A5).
- `files/wire`: `NewStore` builds the store from `files.backend`.
- `files/filesschema`: the cfgx group `files` with `Local()` and `S3()`.
- `files/filestest`: an in-memory store, a test clock, `AssertSettled`,
  `AssertNoOrphans`, `AssertStored` and the `Store` conformance suite.
- `docs/guide.md` and the `files` skill (`skills/files/SKILL.md`).
