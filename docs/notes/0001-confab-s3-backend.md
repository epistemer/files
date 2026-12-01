# What Confab's S3 backend teaches the brief

> Written on 2026-12-01 from Confab's iteration 4
> ([example#17](https://github.com/epistemer/example/pull/17), `internal/confab/s3.go`,
> `files.go`, `internal/s3fake`, findings F62 and F63), after
> [review 0001](../reviews/0001-brief.md). The brief proposes a `Store` with
> an S3 implementation; Confab wrote one by hand behind its existing
> `files.go` seam, for speaker photos only, so this is what the code shows,
> not a design.

## What was built

- A client for three calls, path-style, Signature Version 4: `Put`, `Get`,
  `Delete` (about 170 lines, 60 of them the signature).
- `Files` gained an optional photo store. A photo's key is `p-` plus 32 hex
  digits; any other key is on disk. `Open` and `Delete` choose by prefix.
  `PutPhoto` reads at most 4 MiB, sniffs the type, puts the object, and
  returns the key. `Open` returns bytes the handler can seek in
  (`http.ServeContent`) and a modification time.
- `internal/s3fake`: an in-memory server that **re-derives** the signature
  from the request, so the client's signing is checked, not mirrored. A wrong
  secret gets `403`.
- Browser test: a photo uploaded on the speaker form is in the bucket and not
  on disk; the admin serves it by key to a signed-in session and refuses it to
  anyone else.

## What the brief should take from it

1. **The key as the only locator (F62) confirms D3's key and says the `File`
   record must name its store.** Confab's prefix works for two backends and
   fails as soon as a file moves. The brief's `File` already carries metadata;
   it should say the record, not the key's shape, names the store, so a file
   can change stores without its key changing (a migration command, v0.2).
2. **Hold-in-memory is the first thing to go (F63).** `Put` needs the length
   before the body and the payload hash in the signature, so the hand-written
   client buffers. At 2–4 MiB that is fine; at the brief's 20 MiB slides, with
   concurrent uploads, it isn't. Evidence for review finding 4: the `Store`
   needs `OpenRange(offset, length)` and a `Put` that takes `Meta.Size`, and
   the S3 implementation uses a multipart upload above one part, with a
   semaphore on parts in flight. A single `GET` without ranges is what
   `bytes.Reader` + `ServeContent` buys; range requests are the right thing for
   PDFs and video.
3. **`Serve` can answer from the index before touching the store.** The
   handler needed only `ModTime` and the content type; with the `File` record
   (size, type, checksum) in bbolt, a `HEAD` or a `304` costs no S3 call.
   Confab still calls `Get` for every `HEAD`.
4. **A cap belongs in the package, not the handler.** `ErrPhotoTooLarge` was
   the app's. `files` should refuse a `Put` over `max_size` itself, and say so
   with a public error.
5. **The signer is small, the compatibility is not.** SigV4 took an hour and
   passed an independent verifier; what the brief's spike S2 must still check
   is the providers: `x-amz-content-sha256` forms (`UNSIGNED-PAYLOAD`,
   `STREAMING-…`), path style versus virtual hosting, `aws-chunked` trailers,
   and `Content-MD5` on a few. Confab used one fake and no real server;
   the spike should run MinIO in CI.
6. **Delete is idempotent and unconditional.** Confab's `Delete` of a missing
   key is no error, as S3's. The brief's sweeper depends on that; keep it in
   the `Store` contract and in the conformance suite.
7. **Two stores in one `Files` is the real use.** Slides on disk, photos in S3:
   the brief's "a store per kind of file" (scope, Q13) is how an app says
   it. A `Store` registry keyed by name, chosen per `Put`, matches Confab's two
   methods (`Put`, `PutPhoto`) better than one global store.

## What it does not teach

Pending/claim/sweep: Confab has no sweeper, and a photo whose speaker save
failed after the `Put` is deleted by the handler (the four store-then-save
sequences in brief §1). Quotas, presigned reads and ranges are untouched.
Those stay with the spikes.
