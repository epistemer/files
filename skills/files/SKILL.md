---
name: files
description: How to use files (github.com/epistemer/files), neozp's file storage package for the files people upload, kept on local disk or in an S3-compatible bucket and tied to the records that hold them. Use it when storing uploads (Put, PutHeader, Accept, MaxSize, WithScope), keeping or dropping them with their records (Claim, Release, InUse, the sweeper Run, Reconcile, Rebuild, Compact), serving them (Serve, Inline, CacheControl, ServeScope), private files and their signed links (Private, Public, WithPrivateDefault, Link, ValidFor, ServeLink, link_secret), wiring the store (files/wire, files/local, files/s3, files.backend), adding filesschema to a cfgx schema, or testing with filestest (New, AssertSettled, AssertNoOrphans, TestStore).
---

# Using files

Written for **files v0.1.0** (2026-12, amendments A1–A6 in
`docs/interface.md` §12), with `s3/v0.1.0`, `wire/v0.1.0` and
`filesschema/v0.1.0`, alongside `cfgx`, `errors`, `i18n` and `bbolt`. Look at
the version in the app's `go.mod`; if it's newer, read the repo's
`CHANGELOG.md`. `docs/interface.md` is the full contract (locked) and
`docs/guide.md` has task-oriented examples. Load the `cfgx` and `errors`
skills too.

## The model

- **A file is bytes in a `Store` plus a record in files' own index** (a bbolt
  file the app opens and passes to `files.New`). The key is 32 random hex
  digits; the app stores it in its own records. Names are cleaned, types are
  sniffed from the bytes, sizes are read from the stream.
- **Pending, then kept.** `Put` leaves a file `Pending`. The app commits the
  record holding the key, then calls `Claim` (best effort). A pending file no
  record holds is deleted by the sweeper after `pending_ttl` (15 minutes)
  and `release_grace` (1 minute).
- **`InUse` is required.** It answers which of a batch of keys any committed
  record holds. files asks it before every deletion, so a forgotten `Claim`
  loses nothing. It must cover **every column that holds a file key**; one it
  forgets makes live files look unused. `WithoutInUse()` opts out (nothing
  pending is ever deleted).
- **`Release` queues a deletion**: it asks `InUse`, and the sweeper deletes
  after `release_grace` (1 minute), asking again first.
- **One process.** The index is bbolt; files isn't for several processes.
- **Private files are served only through links** (A1). `Serve` answers
  not found for them. The app checks access, records the opening in its own
  transaction, calls `Link(ctx, key, subject)` and redirects to a route that
  calls `ServeLink(w, r, token, subject)`. A link is bound to one subject and
  lives `link_ttl` (5 minutes, an hour at most).

## Wiring

```go
// schema
var Files = filesschema.Group(filesschema.Local(), filesschema.S3())

// main
store, err := wire.NewStore(ctx, cfg, logger)       // files.backend: local | s3, required
index, err := bolt.Open(cfg.FilesIndex(), 0o600, nil)
fs, err := files.New(store, index, cfg, app.FilesInUse, files.WithPrivateDefault())
go fs.Run(ctx)                                       // the sweeper
```

- `files/wire`, `files/s3` and `filesschema` are **nested modules**; the root
  imports no cloud SDK. Tag names: `vX`, `s3/vX`, `wire/vX`, `filesschema/vX`.
- Settings (`files.*`): `backend`, `max_size` (20 MiB), `pending_ttl` (15m),
  `release_grace` (1m), `max_pending_files` (1000), `max_pending_bytes`
  (1 GiB), `index` (`files-index.db`), `link_ttl` (5m), `link_secret` and
  `link_secret_previous` (32 bytes or more), `local.dir` (`files`), and
  `s3.endpoint`, `s3.bucket`, `s3.region`, `s3.access_key`, `s3.secret_key`,
  `s3.path_style`.
- S3: both keys or neither (the SDK's default chain). The credential needs
  `s3:ListBucket` too. Add a lifecycle rule for unfinished uploads. Keep
  `max_size` under about 48 GiB.

## Saving and dropping

```go
f, err := fs.PutHeader(ctx, h, files.Accept("image/*"), files.Public())
err = db.SaveAvatar(ctx, user, f.Key)    // commit within pending_ttl of Put
_ = fs.Claim(ctx, []string{f.Key})
_ = fs.Release(ctx, []string{oldKey})   // after the record without it commits
```

- `Accept("image/*")` is raster images only; SVG must be named.
- `MaxSize(n)` lowers the limit per call. `WithScope(s)` tags a file;
  `RequireScope(s)` / `ServeScope(s)` / `LinkScope(s)` refuse other scopes.
  A scope is a declared kind and an id, never a string:
  `var Tickets = files.DeclareScopeKind("ticket")` once, then
  `files.WithScope(Tickets.Of(id))`. `ScopeKinds()` and `LookupScopeKind`
  list and find the kinds.
- `Of("")` is refused: every call given it is `ErrBadScope` (`ServeLink`:
  `ErrLink`), so a missing id reaches no file. For a kind as a whole, such as
  one catalog, call `Catalog.All()`; it isn't a wildcard over the kind's ids.
- `Private()` and `Public()` choose per call; `WithPrivateDefault()` makes
  private the default. A private `Put` needs the link secret.
- Errors (`errors.files.*`): `ErrTooLarge`, `ErrTypeNotAllowed`,
  `ErrTooManyPending`, `ErrNotFound`, `ErrReleased` (a `Claim` of a releasing
  file), `ErrScope`, `ErrBadKey`, `ErrBackend`, `ErrLink`, `ErrLinkSecret`,
  `ErrBadScope`, `ErrBadSubject`, `ErrNoInUse`, `ErrAlreadyRunning`. `ErrScope` and `ErrLink`
  answer as not found.

## Serving

- `Serve(w, r, key, opts...)` authorises nobody: the route does. It sends
  `attachment` unless the type is inline-listed (raster images, audio, video
  by default; the default list never holds SVG, HTML or PDF), `nosniff`, a
  sandbox CSP, a strong `ETag`; `HEAD` and conditionals come from the index,
  and one range goes to the store as exactly that range.
- `Inline(types...)` **replaces** the list; add to it with
  `Inline(append(files.DefaultInline(), "application/pdf")...)`.
- `?download` forces an attachment. `CacheControl(v)` sets `Serve`'s cache
  header (`private, no-cache` by default).
- `ServeLink` sends `private, no-store` and `Referrer-Policy: no-referrer`.
  Keep tokens out of access logs; send `Cache-Control: no-store` on the
  redirect.

## Maintenance commands

`Reconcile` finds orphans (blob without a record, kept file no record holds)
and trusts `InUse` completely. `Rebuild` restores a lost index from the store;
files whose store kept no private flag (every `local` file) come back
private. `Compact(ctx, dst)` reclaims the index. Back up the index file.

## Tests

`filestest.New(t)` gives `Files` over a memory store, an index in
`t.TempDir()` and a test clock (`filestest.ClockOf(t, fs).Advance(d)`).
`AssertSettled(t, fs, inUse)` sweeps past both TTLs. To check that `InUse`
covers a column, save without `Claim`, call `AssertSettled`, then
`AssertStored` on the key: a column `InUse` forgets lets the sweeper delete
it. `AssertNoOrphans` checks the store against the index. A new
`Store` runs `filestest.TestStore(t, newStore)`.

## Don't

- Don't call `Store` methods from app code; go through `Files`.
- Don't serve a private file by any route but `ServeLink`, and don't presign
  one.
- Don't fetch a URL into files without the rules in `docs/guide.md` §8
  (check addresses after resolution and on every redirect, http and https
  only, no proxy, caps on time and bytes).
- Don't add a key-holding column without adding it to `InUse`.
