# Changelog

All notable changes to this module and its nested modules (`s3`, `wire` and
`filesschema`). The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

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
