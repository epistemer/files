---
name: files
description: How to use files (github.com/epistemer/files), neozp's file storage package for the files people upload, kept on local disk or in an S3-compatible bucket and tied to the records that hold them. Use it when storing uploads (Put, PutHeader, Accept, MaxSize, WithScope, UploadedBy), declaring scope kinds and link subjects once at package level (DeclareScopeKind, ScopeKind.Of, ScopeKind.All, Scope, LookupScopeKind, ScopeKinds), reading files back (Open, Stat, Each, Entry, State, RequireScope), keeping or dropping them with their records (Claim, Release, InUse, the sweeper Run or Sweep, Reconcile, Rebuild, Compact, Recorder and Event), serving them (Serve, Inline, DefaultInline, CacheControl, ServeScope, ?download), private files and their signed links (Private, Public, WithPrivateDefault, Link, ValidFor, LinkScope, ServeLink, link_secret rotation), wiring the store (files/wire NewStore, files/local, files/s3 WithMaxUploads, files.backend, BackendLocal, BackendS3), adding filesschema to a cfgx schema, asking whether an index is empty (Empty), answering its errors (errors.files.*), or testing with filestest (New, NewWith, Held, Sweep, AssertSettled, AssertStored, AssertNoOrphans, TestStore).
---

# Using files

Written for **files v0.2.0**, with `s3/v0.1.0`, `wire/v0.1.0` and
`filesschema/v0.1.0`, cfgx `v0.5.0`, errors `v0.2.0` and bbolt. v0.2.0 is
breaking: a scope is a declared kind and an id, not a string (A7, A8), so the
scope examples here don't compile on v0.1. Look at the version in the app's
`go.mod`; if it's newer, read the repo's `CHANGELOG.md`. The source is
https://github.com/epistemer/files; `docs/interface.md` is the full contract
(locked 2026-12-11, amendments A1–A8 in §12) and `docs/guide.md` has
task-oriented examples. Load the `cfgx` and `errors` skills too.

Release tags this skill is written for: `v0.1.1`, `v0.2.0`, `filesschema/v0.1.0`, `s3/v0.1.0`, `wire/v0.1.0`.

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
  forgets makes live files look unused. `WithoutInUse()` opts out: pending
  files are then never swept, and `Release` deletes without asking (logged
  at start).
- **`Release` queues a deletion**: with `InUse` it asks it, and the sweeper deletes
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

// main calls it, and prints its error
func run(ctx context.Context, cfg *settings.Serve, logger *slog.Logger) error {
	store, err := wire.NewStore(ctx, cfg, logger) // files.backend: local | s3, required
	if err != nil {
		return err
	}
	if c, ok := store.(io.Closer); ok {
		defer c.Close()
	}
	index, err := bolt.Open(cfg.FilesIndex(), 0o600, nil)
	if err != nil {
		return err
	}
	defer index.Close()
	fs, err := files.New(store, index, cfg, app.FilesInUse, files.WithPrivateDefault())
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	swept := make(chan error, 1)
	go func() { swept <- fs.Run(ctx) }() // the sweeper
	err = serve(ctx, fs)                 // the app's own server, until ctx ends
	stop()
	return errors.Join(err, <-swept) // before index closes; Run gives nil when ctx ends
}
```

- `files/wire`, `files/s3` and `filesschema` are **nested modules**; the root
  imports no cloud SDK. Tag names: `vX`, `s3/vX`, `wire/vX`, `filesschema/vX`.
- `cfg.FilesBackend()` is a typed `files.Backend` (`files.BackendLocal`,
  `files.BackendS3`): compare with those, never with `"s3"`.
- `files.Empty(index)` (A9) says whether an index holds no file in any state. It
  writes nothing, so ask it before `files.New`, which does.
- Options: `WithLogger(l)`, `WithRecorder(func(files.Event))` (each state
  change: `Key`, `State`, `Cause`, `Time`), `WithClock(c)` for tests,
  `WithoutInUse()`. Instead of `fs.Run`, a jobs task may call
  `fs.Sweep(ctx)` on a schedule; `Run` twice is `ErrAlreadyRunning`.
- Settings (`files.*`): `backend`, `max_size` (20 MiB), `pending_ttl` (15m),
  `release_grace` (1m), `max_pending_files` (1000), `max_pending_bytes`
  (1 GiB), `max_pending_files_each` and `max_pending_bytes_each` (0, no limit;
  A9, newer than v0.2.0), `index` (`files-index.db`), `link_ttl` (5m), `link_secret` and
  `link_secret_previous` (32 bytes or more), `local.dir` (`files`), and
  `s3.endpoint`, `s3.bucket`, `s3.region`, `s3.access_key`, `s3.secret_key`,
  `s3.path_style`. filesschema pins the getters' names (`FilesPendingTTL`,
  `FilesLinkTTL`), so they don't depend on the app's initialisms.
- Each getter is read at every call, so a changed `link_secret` or
  `link_ttl` applies without a restart; a secret under 32 bytes counts as
  unset (logged, fails closed).
- S3: both keys or neither (the SDK's default chain). The credential needs
  `s3:ListBucket` too (without it a missing key reads as `ErrBackend`). Add
  a lifecycle rule for unfinished uploads. Keep `max_size` under about
  48 GiB. Each upload holds a 5 MiB buffer; `s3.WithMaxUploads(n)` (default
  4) bounds them. Objects whose names aren't file keys are skipped, so the
  bucket may be shared.

## Names declared once

neozp's rule: a name is declared once as a typed package-level value and
used by its Go identifier, so a typo fails the build, not a code review.
A scope is a declared kind and an id; a link's `subject` is still a plain
string, so the app builds it in one place:

```go
// package app, next to the records that hold the keys
var (
	AvatarFiles  = files.DeclareScopeKind("avatar") // one per kind of thing that owns files
	CatalogFiles = files.DeclareScopeKind("catalog")
)

// the only place "staff:" appears; Link and ServeLink both call it
func StaffSubject(id int64) string { return "staff:" + strconv.FormatInt(id, 10) }
```

A scope goes in an option of the call:

| Option | Calls |
|---|---|
| `files.WithScope(AvatarFiles.Of(userID))` | `Put`, `PutHeader`: tags the file |
| `files.RequireScope(…)` | `Open`, `Stat`, `Claim`, `Release` |
| `files.ServeScope(…)` | `Serve`, `ServeLink` |
| `files.LinkScope(…)` | `Link` |


- `DeclareScopeKind` panics on a bad name (a-z first, then a-z, 0-9, `.`, `_`,
  `-`; at most 64 bytes) or a repeated one: call it at package level only, in
  tests too.
- **`Of("")` is refused**, so an id missing at run time reaches no file: every
  call given that scope is `ErrBadScope` (`ServeLink`: `ErrLink`). So is `Of`
  or `All` on a kind that isn't declared: the zero one `LookupScopeKind`
  returns with `false`, or an old file's `Scope.Kind()`.
- `CatalogFiles.All()` is the scope of a file that belongs to the kind as a
  whole. It isn't a wildcard: it doesn't match the files of `Of("4")`.
- `files.Scope{}` is no scope: `WithScope` stores the file unscoped and
  `RequireScope` matches **every unscoped file**. A `Scope` variable or field
  nobody set is one, so build the scope in the call, with `Of`.
- `file.Scope` gives `Kind()`, `ID()`, `IsZero()`, `String()` and
  `MarshalText` (`ErrBadScope` for a refused scope). There is no
  `UnmarshalText`: take an id from a request, never a scope, and make the
  scope with `Of`.
- The index keeps the text `kind:id`, or `kind` for `All()`, so files stored by v0.1 as `"avatar:4"` are
  `AvatarFiles.Of("4")`. An older text that no declared
  kind's `Of` or `All` gives (an undeclared kind, or `"avatar:"` with nothing
  after the colon) still matches `RequireScope(file.Scope)`, but
  `Put` refuses it with `ErrBadScope`.
- `ScopeKinds()` lists the declared kinds. Kind names are stored: treat them
  as permanent.
- Use the framework's typed values where they exist: `files.Err*` with
  `errors.Is`, `files.Pending`/`Kept`/`Releasing`/`Deleted` for `State`,
  `files.BackendLocal`/`BackendS3`, and the generated route builders from
  handlers for the link route (`http.Redirect(w, r, approutes.FileLink(l.Token).URL(), …)`,
  where `FileLink` is the builder handlers generated for your `//h:path`
  route) instead of `"/files/l/"+token`.
- `Event.Cause` is a plain string (`"put"`, `"claim"`, `"release"`,
  `"sweep"`, `"rescue"`, `"reconcile"`, `"rebuild"`); a recorder that
  switches on it declares the values it uses once as constants.
- MIME types in `Accept` and `Inline` are standard names, not app names;
  still keep an app's own lists in one package-level var.

## Saving and dropping

```go
f, err := fs.PutHeader(ctx, h, files.Accept("image/*"), files.Public(), files.WithScope(AvatarFiles.Of(userID)))
if err != nil {
	return err
}
if err := db.SaveAvatar(ctx, user, f.Key); err != nil { // commit within pending_ttl of Put
	return err // the sweeper removes the file
}
_ = fs.Claim(ctx, []string{f.Key}) // best effort: InUse finds the record
if oldKey != "" {
	_ = fs.Release(ctx, []string{oldKey}) // after the record without it commits
}
```

- `Accept("image/*")` is raster images only; SVG must be named.
- `Put` reads the size from the stream and sniffs the type; `PutHeader`
  trusts neither `h.Size` nor `h.Header`. An empty name becomes `file.<ext>`
  from the type; names are cut at 255 bytes, keeping the extension.
- A record that commits later than `pending_ttl` plus `release_grace` loses
  its file, and `Claim` answers `ErrNotFound`. `Put` when the form is sent,
  not when the file is picked.
- `MaxSize(n)` lowers the limit per call. `WithScope(s)` tags a file;
  `RequireScope(s)` / `ServeScope(s)` / `LinkScope(s)` refuse other scopes.
- `UploadedBy(Customers.Of(id))` (A9, newer than v0.2.0) says who puts the file,
  as a declared kind and an id, so that `max_pending_*_each` keeps one uploader
  from using up `max_pending_*`, which all share (`ErrUploaderPending`, 429). It
  isn't the scope, opens nothing, and the index forgets it once the file isn't
  pending. Settings from `filesschema` have the limits; a hand-written `Config`
  adds `files.UploaderConfig`'s two getters, or sets none.
- `Private()` and `Public()` choose per call; `WithPrivateDefault()` makes
  private the default. A private `Put` needs the link secret.
- Errors (`errors.files.*`): `ErrTooLarge`, `ErrTypeNotAllowed`,
  `ErrTooManyPending`, `ErrUploaderPending`, `ErrNotFound`, `ErrReleased` (a `Claim` of a releasing
  file), `ErrScope`, `ErrBadScope`, `ErrBadKey`, `ErrBackend`, `ErrLink`, `ErrLinkSecret`,
  `ErrBadSubject`, `ErrNoInUse`, `ErrAlreadyRunning`. `ErrScope` and `ErrLink`
  answer as not found.

## Reading

- `Open(ctx, key, opts...)` returns an `io.ReadSeekCloser` (ranges opened
  lazily) and the `File`; `Stat` only the `File` (`Key`, `Name`,
  `ContentType`, `Size`, `SHA256`, `Scope`, `Private`, `Created`). Both take
  `RequireScope`. A `Releasing` file is `ErrNotFound`.
- `Each(ctx, func(files.Entry) error)` walks the index in key order,
  Pending and Releasing included (`Entry.State`, `Entry.StateAt`): for an
  activity page.
- `files.ValidKey(k)` checks a key's form (32 lowercase hex digits) before
  you store one a client posted; a form keeps a posted key only if the record
  already holds it or this request's `Put` stored it.

## Serving

- `Serve(w, r, key, opts...)` authorises nobody: the route does. It sends
  `attachment` unless the type is inline-listed (raster images, audio, video
  by default; the default list never holds SVG, HTML or PDF), `nosniff`, a
  sandbox CSP, a strong `ETag`; `HEAD` and conditionals come from the index,
  and one range goes to the store as exactly that range.
- `Inline(types...)` **replaces** the list; add to it with
  `Inline(append(files.DefaultInline(), "application/pdf")...)`.
- `?download` forces an attachment with the strict sandbox CSP, for a PDF
  too (v0.1.1); the relaxed PDF policy and its two cross-origin headers go
  only with a PDF shown inline. `CacheControl(v)` sets `Serve`'s cache
  header (`private, no-cache` by default); `ServeLink` ignores it.
- `ServeLink` sends `private, no-store` and `Referrer-Policy: no-referrer`.
  Keep tokens out of access logs; send `Cache-Control: no-store` on the
  redirect.
- `Link` reads the index only, so call it inside the transaction that
  records the opening. `ValidFor(d)` shortens a link (never past
  `link_ttl`). `Link.ID` is random per link; write it in that record.
  `Link`'s errors: `ErrBadSubject` (empty subject), `ErrLinkSecret`,
  `ErrNotFound`, `ErrBadKey`, `ErrScope` and
  `ErrBadScope` (with `LinkScope`), `ErrBackend`.
  `ServeLink` answers everything wrong with the link or its file as
  `ErrLink` (not found), and doesn't say which.
- Rotate the secret: move it to `link_secret_previous`, set a new one, drop
  the previous after `link_ttl`. A link can't be withdrawn one at a time.

## Maintenance commands

`Reconcile` finds orphans (blob without a record, kept file no record holds)
and trusts `InUse` completely. `Rebuild` restores a lost index from the store;
files whose store kept no private flag (every `local` file) come back
private. `Compact(ctx, dst)` reclaims the index. Back up the index file.

## Tests

`filestest.New(t, opts...)` gives `Files` over a memory store, an index in
`t.TempDir()`, `DefaultConfig()` (with a test link secret) and a test clock
(`filestest.ClockOf(t, fs).Advance(d)`); `NewWith(t, cfg)` takes a changed
`*filestest.Config`, and `StoreOf(t, fs)` the memory store.
`filestest.Held(keys...)` is an `InUse` holding exactly those keys;
`Sweep(t, fs, inUse)` runs one pass with the clock as it stands.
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
- Don't repeat a scope kind or a subject literal; declare it once (above).
- Don't check for an empty id yourself and pass `files.Scope{}` instead: that
  reaches unscoped files. Pass the id to `Of` and answer the error.

## Working with Gemini (agy)

agy reads workspace skills from `.agents/skills/`, so this file has an
identical copy at `.agents/skills/files/SKILL.md`, and the repository's
`GEMINI.md` tells Gemini to read it. When you brief Gemini on files code, name
that path and ask it to read the file first; don't paste the file into the
brief.

## Keeping this skill current

This file lives in files's repository at `.claude/skills/files/SKILL.md`
(https://github.com/epistemer/files), with an identical copy for agy at
`.agents/skills/files/SKILL.md`. When the exported API changes, update this file
in the same pull request and copy it over the `.agents` copy. When you
prepare a release, bump the "Written for" line and add the new tag to the
line "Release tags this skill is written for:". CI (neozp's
`tools/agents/check`) fails when the copies differ, when the API changed but
this file didn't, and when a release or a pushed tag isn't on that line. Apps vendor
it with neozp's `tools/skills/sync`.
