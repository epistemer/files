# Review 0001: the brief

2026-12-01. Reviewer: Gemini 4 Carbon (High), through agy, about 69k tokens.
Gemini 4 Argon is not offered by agy at the moment. The reviewer had the brief
alone, in a scratch folder, and was asked for the eight most important
findings. Each is answered below, and the brief was revised the same day.

| # | Severity | Finding | Answer |
|---|---|---|---|
| 1 | critical | The blob is written before the index record, so a crash leaves a blob with no age, and the sweeper can't tell it from a `Put` in flight; listing the bucket every sweep costs money; `InUse` is the only net, so one table missing from it deletes committed files, and a sweep can race a late commit; `AssertNoOrphans` counts `Pending` as fine, so it proves nothing | Accepted (§5.2, §8, D15). The record is written first, so there is no blob without one and the sweeper never lists the store. `Pending` to `Releasing` is a compare-and-swap, and `InUse` is asked again after a grace period. `InUse` is required (`WithoutInUse()` opts out) and a rescue of an unclaimed key logs a warning. `AssertSettled` replaces the vacuous check |
| 2 | critical | A key posted back through a form lets one user attach and then delete another record's file; `Serve` behind a session gives no isolation; a `Store` called directly can be given `../` or a short key | Accepted, with a limit (§4, §5.2, §9, D19, Q13). `Release` asks `InUse` before it deletes; an optional scope ties a file to who uploaded it and `RequireScope` enforces it; every `Store` validates keys and `local` uses `os.OpenRoot`. The package can't know which record owns a key, so the rule that a form accepts only keys its record holds stays the form adapter's |
| 3 | major | `http.DetectContentType` plus an extension table is dead code or lets the client's file name decide; `image/*` would match SVG; no signature for AVIF, HEIC, M4A, FLAC, MOV | Accepted (Q4, D8). `mimetype` replaces the table; `image/*` excludes SVG |
| 4 | major | `ReadSeekCloser` over S3 means a `HeadObject` and an open-ended ranged `GET` per chunk, and `Serve` opens the blob before checking conditions; `Put` has no size, so S3 buffers; the SDK's default checksums break some providers; Q7's rationale for no presigned downloads is wrong | Accepted (§5.1, §6, Q7). `OpenRange`, `Meta.Size`, a strong `ETag` and conditional answers before the store, bounded part buffers, the checksum setting, and a reserved `Presigner`. Q7's default stays, with the rationale corrected |
| 5 | major | Inline PDF under `sandbox` is blocked by Chromium's viewer, and `private, max-age=3600` shows files after logout | Accepted (§6, Q10). PDF is an attachment by default and an opt-in has its own headers; `Cache-Control` is `private, no-cache`; spike S3 opens a PDF in two browsers |
| 6 | major | With no handler cleanup, a 24-hour TTL and no caps, rejected uploads fill the disk | Accepted (§5.2, §7, Q12). 15 minutes, a grace period, caps with `ErrTooManyPending`; a handler may `Release` early and validates before `PutHeader` where it can |
| 7 | major | Losing the index orphans every S3 object; no checksum is kept; `local.Put` doesn't `fsync` directories or clear temp files; unbatched bbolt writes serialise | Accepted (§5.1, §5.2, D18). `Stat`, `Rebuild`, a SHA-256, directory syncs, a temp sweep and `Batch`. For `local` a lost index costs names and types, not bytes, which the brief now says |
| 8 | major | Cutting the name at 255 bytes can split a rune, which protobuf rejects, and raw UTF-8 in S3 metadata breaks signing; "an app can fetch and `Put`" invites SSRF | Accepted (§4, §10). The stem is cut on a rune boundary with the extension kept, the metadata is percent-encoded, and the rules for any fetcher are written down, with a `files/fetch` module as the place they will live |

Not taken: a store-wide quota beyond pending files (D17 keeps per-user
quotas out of v0.1), and a `files.Touch` to renew a pending lease (the
grace and the second `InUse` close the race it would, without a new call).
