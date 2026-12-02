# neozp `files`: design brief

> Written on 2026-12-01, the second of the three new packages (neozp
> decision D5: messages, then files, then jobs). Decisions marked
> **epistemer** were made by epistemer. Decisions marked **(Claude)** were
> settled while writing this brief and can be overturned before the
> interface is locked. Open questions (§11) each have a default, which an
> unanswered one takes. zp appears only as counts and shapes.
>
> Revised on 2026-12-01 after [review 0001](reviews/0001-brief.md) (Gemini 4
> Carbon (High)). Its eight findings are answered in §§3–13, and the
> questions whose defaults changed say so (Q4, Q7, Q10, Q12), with one
> question added (Q13).
>
> **Answered on 2026-12-02:** epistemer took **every default of Q1–Q13** as
> written (§11), after the spikes of 2026-12-01 ([ADRs 0001–0004](adr/)). The
> decisions that were "open" are now epistemer's. [interface.md](interface.md)
> is drafted from this brief for epistemer's lock.

## 0. How to use this brief

This is neozp's tenth package. The module path is
`github.com/epistemer/files`.

1. Read the sibling repositories for their conventions: `docs/interface.md`
   (a locked contract with a decisions table and amendments),
   `docs/roadmap.md`, `docs/status.md`, `docs/adr/`, CI. Load the `cfgx`,
   `i18n`, `errors`, `ui` and `messages` skills. messages is the closest
   model: its brief, spikes and ADRs show the shape of this work.
2. Set the module up like theirs: Go 1.27, MIT, the same CI jobs.
3. Write the design records from this brief: ADR 0001 from §§1–3,
   `docs/interface.md` from §§4–9 for epistemer to lock after the spikes
   (§12), and keep [roadmap.md](roadmap.md) current.
4. zp is private and read-only. Keep its business and its providers' names
   out of this repository. The examples use Confab or a toy shop.

## 1. What zp, Confab and ui teach

**zp** has one file system type over a blob library, with two backends
chosen by configuration: a local directory, and S3 or an S3-compatible
service (endpoint, region, bucket, an access key pair and a path-style
flag; a missing region is an error). Its surface is about twenty methods:
`Exists`, `Attributes`, `GetFile`, `Copy`, `List`, `Upload` from bytes, a
path, a multipart header or a URL, `Delete`, `DeletePrefix`, `Serve`, and
a thumbnail maker. Its `Serve` forces `attachment` for every type outside
a short list of inline-safe ones, honours `?download=1`, sets a restrictive
`Content-Security-Policy` and fixes the content type of a few extensions.
It keeps the original file name in the object's metadata, cut at 255
bytes. Keys are strings the caller builds from a record's id and a
generated name, and the caller deletes by key when a record goes. Six
of its call sites delete a file in a service function, after or before
the record changes, with nothing to say what happens when the second step
fails. It ships a trimmed copy of an S3 client of about a thousand lines to
avoid a header problem with one provider.

**Confab**, the neozp example app, has `internal/confab/files.go`: 90
lines over one directory. A `Put` writes a file under a random 32-hex key
with `O_EXCL`, sniffs its content type from the first 512 bytes, and
returns `{Key, Name, ContentType, Size}`. `Open` and `Delete` refuse any
key that isn't 32 hex digits. Confab's handlers call it in three shapes,
repeated in the talks form, the speakers form, the speaker photo import and
the API's upload route (four places):

1. `Put` the new files, **before** the record is saved.
2. Save the record in a transaction (`SaveTalk`), which also lists the
   files the record no longer keeps.
3. On failure, `Delete` what step 1 stored. On success, `Delete` the
   dropped files, ignoring errors.

A crash between 1 and 2 leaves a file nothing points to. A failed delete in
3 does the same. The talk's file name and key are rows in Confab's own
database (`talk_files`); a speaker's photo is a `photo_key` column. Serving
is a handler (`/files/{key...}`) that opens the file and calls
`http.ServeContent` with `nosniff` and a private cache header. It checks
no content-type allowlist and sets no `Content-Disposition`, so an
uploaded HTML file is served as `text/html` on the app's origin. Confab's
config is one directory (`storage.files`).

**ui** stores nothing (ADR 0012). Its forms carry stored files as
`files.Stored{Key, Name, Href, Image}` and uploaded ones as `*multipart.FileHeader`; a
key posted back keeps a file, a key the field wasn't given is dropped, and
the app must store and delete. ui's rules check size and content type of
the *header* (`rule.MaxSize`, `rule.ContentType`), which says what the
client claimed. An upload route needs a larger body than handlers' 1 MiB:
`//h:body 20MiB`.

The failure shapes this design has to make impossible:

| Failure shape | What this package does about it |
|---|---|
| A file is stored, then the record fails to commit: an orphan | A stored file is *pending* until a record claims it, and a sweeper deletes pending files nothing references, after asking the app (§5.2). The index record is written before the blob, so a crash leaves a record the sweeper finds, never a blob nothing knows |
| A record is deleted, then deleting its file fails: an orphan | `Release` queues the delete in the package's own index and retries it (§5.2) |
| The sweeper deletes a file whose record committed just before a crash, or while the sweeper runs | It never deletes on age alone: the app's `InUse` answers first and again after a grace period, and the state change is a compare-and-swap (§5.2) |
| A user posts another record's key and later drops it, deleting that record's file | `Release` asks `InUse` before it deletes; a `Scope` ties a file to who uploaded it; the form adapter accepts only keys the record already holds (§5.2, §9) |
| An uploaded HTML or SVG file is served inline on the app's origin | `Serve` sends `attachment` for any type outside a short inline list, `nosniff`, and a sandbox CSP (§6) |
| The content type is whatever the client said | The type is sniffed from the bytes by a content sniffer, never from the client's file name, and a `Put` may name the types it accepts (§4) |
| A key becomes a path (traversal), or a name does | Keys are generated and validated; the name is data and never a path (§4) |
| A name with `U+202E` or control characters reaches a `Content-Disposition` header or a page | A name is cleaned at `Put` (valid UTF-8, cut on a rune boundary) and encoded per RFC 6266 at `Serve` and for S3 metadata (§4, §6) |
| Rejected uploads fill the disk | A short `pending_ttl` and caps on pending bytes and files, with a typed error (§5.2, §7) |
| A small file is read whole into memory, or a large one is copied twice | Streaming `Put` and `Open`; a size limit read from the stream, not trusted from the header (§4) |
| Two backends mean two code paths in the app | One `Store` interface; the app picks a backend in configuration (§7) |
| An S3 secret key in a config struct, a log or an error | `cfgx.Secret`, and no error or log carries a credential (§7, §9) |
| A test needs a real directory or a real bucket | An in-memory store and assertions, including "no orphans" (§8) |

## 2. The idea

**Store a file, get a key; keep the key in your record.** `Put` takes a
reader and a name, stores the bytes, and returns a `File`: an opaque key
the package generated, the cleaned name, the sniffed content type, the
size. The app keeps the key (and, if it likes, the rest) in its own
record. The key is all it ever needs to open, serve or delete the file.

**A file belongs to a record, and the package knows when it doesn't.**
`Put` leaves the file *pending* in a small index. The app's record commits
with the key. A sweeper deletes pending files past a time-to-live, but
only after asking the app whether any record still holds the key. `Release`
queues a delete for a file whose record went away. This is the part Confab
and zp each wrote by hand, and got wrong in the same crash window.

**Backends are small.** A `Store` writes, reads, deletes and lists blobs by
key. The package ships a local directory; S3-compatible storage is a nested
module so the root imports no cloud SDK. Which backend an app uses is a
configuration value, and the app's code doesn't change.

**Serving is safe by default.** `Serve` answers a request for a file with
the headers an upload needs: attachment unless the type is known safe,
`nosniff`, a CSP sandbox, an encoded file name, range requests. Who may
fetch a file is the app's route (handlers' `authguard`), not this package.

**ui consumes what files owns.** files declares a small getter interface a
stored file implements (key, name, content type, size); ui's upload field
turns one into a `files.Stored` (§9). The dependency points from ui to
files, as neozp's rule asks.

## 3. Decisions

| # | Topic | Decision | Who |
|---|---|---|---|
| D1 | Name | `github.com/epistemer/files`, package `files` | epistemer |
| D2 | Order | Second of the three new packages, from Confab's `files.go` and ui's uploads | epistemer (neozp D5) |
| D3 | Keys | Opaque, generated by the package (128 random bits, hex), never derived from a name or a record. An app that wants a path-like layout doesn't get one | (Claude) |
| D4 | Pending and claim | A stored file is pending until `Claim`ed, and is swept only after the app confirms nothing uses it, twice, with a grace between (§5.2). `InUse` is required, unless the app opts out and accepts no sweeping | epistemer (Q1, 2026-12-02) |
| D5 | Metadata | The package keeps a file's name, type, size, state and times in its own bbolt index (protobuf records), so the app needs to keep only the key | epistemer (Q2, 2026-12-02) |
| D6 | Index storage | The index is a bbolt file the app opens and passes in, like messages' outbox. Still one process (neozp D3) | (Claude), after messages D10 |
| D7 | Backends | A `Store` interface; `files` ships `local`; `files/s3` is a nested module. No cloud SDK in the root | epistemer (Q3, 2026-12-02) |
| D8 | Content type | Sniffed from the bytes at `Put` (a content sniffer, not the file name) and stored; the client's claim is ignored. `Put` may take an allowlist and refuses others; `image/*` doesn't match SVG | epistemer (Q4, 2026-12-02) |
| D9 | Serving | `Serve` helper: attachment unless inline-safe (PDF is not), `nosniff`, sandbox CSP, RFC 6266 names, a strong `ETag`, ranges served by the store, `?download` honoured. No authorization: the route's | (Claude), from zp's needs |
| D10 | Size | The limit is read from the stream (config `max_size`, per-`Put` override); a stream past it fails and stores nothing | (Claude) |
| D11 | Configuration | Getter interfaces per part: the core, `local.Config`, `s3.Config`. `filesschema` (nested) gives them as cfgx groups, pinned with `GoName`; credentials are `Secret` | (Claude) |
| D12 | Text | Every text a person reads (errors) is an i18n key in `errors.files.<name>`; no generator, no translations shipped | (Claude) |
| D13 | Errors | `errors` keys with kinds: not found, too large, type not allowed, bad key | (Claude) |
| D14 | Logging | `log/slog`, replaceable by the app. A log names a key and a backend, never a file name or a credential | (Claude) |
| D15 | Guarantee | A committed key's file exists until `Release`d. A crash may leave a file pending, never a record pointing at a swept file; and no blob without an index record | (Claude) |
| D16 | Sweeper | The package's own loop (`Run`), as messages' delivery loop is. When jobs exists it may take the loop over; nothing here waits for it | (Claude), after messages D17 |
| D17 | Not in v0.1 | Thumbnails, fetching a URL, direct-to-S3 uploads and presigned URLs, resumable uploads, versions, per-user quotas, virus scanning, encryption at rest (§10). Store-wide caps on pending files are in | epistemer (Q5–Q7, 2026-12-02) |
| D18 | Integrity | `Put` computes a SHA-256 over the stream, keeps it in the record and the object's metadata, and uses it as the strong `ETag` (§4, §6) | (Claude), from review 0001 |
| D19 | Scope | A `Put` may carry an opaque scope (who uploaded, or what kind); `Claim`, `Release` and `Serve` may require it (§4) | epistemer (Q13, 2026-12-02) |

## 4. The model

A sketch, not a contract. Names and signatures are proposals for the
interface (M0.4).

```go
package files

// A File is a stored file.
type File struct {
	Key         string    // opaque; 32 hex digits
	Name        string    // cleaned: no path, no control or bidi characters, at most 255 bytes
	ContentType string    // sniffed from the bytes
	Size        int64
	SHA256      string    // hex, over the stored bytes
	Scope       string    // opaque, "" if none (D19)
	Created     time.Time
}

// Getters, so ui and other packages need not import File (§9).
func (f File) GetKey() string
func (f File) GetName() string
func (f File) GetContentType() string
func (f File) GetSize() int64
```

A key is valid when it matches `^[0-9a-f]{32}$`. `files.ValidKey` says so,
and every `Store` calls it first, so a key never becomes a path or a slice
bound below `Files` either (a nested module that reads a `Store` directly
gets the same check).

```go
// Put options.
func Accept(types ...string) PutOption // content types a file may have; "image/*" allowed, but never matches image/svg+xml: list that one by name
func MaxSize(n int64) PutOption        // overrides the configured limit, down or up to the hard cap
func WithScope(s string) PutOption     // ties the file to who or what uploaded it (D19)

// Put stores r under a new key and leaves it pending. It writes the index
// record first (§5.2), then the blob, then fills the record in.
func (f *Files) Put(ctx context.Context, name string, r io.Reader, opts ...PutOption) (File, error)

// PutHeader is Put for a multipart file, as ui's forms hand it over.
func (f *Files) PutHeader(ctx context.Context, h *multipart.FileHeader, opts ...PutOption) (File, error)

func (f *Files) Open(ctx context.Context, key string) (io.ReadSeekCloser, File, error) // ErrNotFound; the seeker opens ranges lazily, from the index's Size
func (f *Files) Stat(ctx context.Context, key string) (File, error)

// Claim marks files as held by a committed record. Calling it twice is fine.
// A file already Releasing is ErrReleased: a claim never resurrects it.
func (f *Files) Claim(ctx context.Context, keys ...string) error

// Release queues the deletion of files whose record is gone. A missing file is no error.
// It asks InUse first: a key another record still holds goes back to Kept.
func (f *Files) Release(ctx context.Context, keys ...string) error

// RequireScope makes Claim, Release, Open, Stat and Serve refuse a file
// whose scope differs (ErrScope); pass it to a call as an option.
func RequireScope(s string) Option
```

`Put` refuses a file over the size limit (a reader past it is cut off and
nothing is kept), a type outside `Accept`, an empty name after cleaning
(it becomes a name made from the type, "file.png"), a context already
done, and, when the store holds more pending bytes or files than the
configured caps, `ErrTooManyPending` (§5.2). `PutHeader` doesn't trust
`h.Size` or `h.Header`; it reads the stream.

**The name.** `Put` cleans it: valid UTF-8 (invalid bytes replaced), control,
bidi and path characters removed, and, past 255 bytes, the *stem* cut on a
rune boundary with the extension kept, so protobuf never sees a split rune
and `.pdf` survives. Whether to normalise to NFC pulls in
`golang.org/x/text`; the default is yes, decided by spike S2's dependency
check. S3 metadata carries the name percent-encoded, since a raw UTF-8
`x-amz-meta-*` header breaks some providers' signing.

**The content type.** Sniffed from a bounded prefix by a content sniffer
(Q4), never from the file name: a client that names a ZIP `.docx` or an XML
`.svg` doesn't get that type. `Accept("image/*")` matches raster images only.

An app's save then looks like this (Confab's `SaveTalk`, as it would read):

```go
stored, err := fs.PutHeader(ctx, h)       // pending
...
err = db.SaveTalk(ctx, in, keys(stored))  // the record commits with the keys
...
_ = fs.Claim(ctx, keys...)                // best effort; the sweeper repeats it
_ = fs.Release(ctx, dropped...)           // best effort; the queue repeats it
```

An app that forgets `Claim` loses nothing: the sweeper asks `InUse`
(§5.2), is told yes, claims the file itself and logs a warning, so a
forgotten `Claim` is noticed. `InUse` is the crash net, not a substitute for
`Claim`. A handler may `Release` the stored files at once when it fails
before the record commits (a validation error), which frees space without
waiting for the sweeper; nothing depends on it. Validate the other fields
before `PutHeader` where the form allows, so a rejected form stores nothing.

## 5. Storage, state and the sweeper

### 5.1 The store

```go
// A Store keeps blobs under keys. Backends implement it; apps rarely call it.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, meta Meta) error // atomic: the key appears whole or not at all
	// OpenRange reads length bytes from offset; length < 0 reads to the end.
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) // ErrNotFound
	Stat(ctx context.Context, key string) (Meta, error)                // ErrNotFound; size, and what the store kept of the name and type
	Delete(ctx context.Context, key string) error                      // a missing key is no error
	List(ctx context.Context, after string, limit int) ([]string, error) // for Reconcile and Rebuild only, never the sweeper
}

// Meta is what a Put hands the store and Stat returns. Size is -1 when the
// caller doesn't know it.
type Meta struct {
	ContentType, Name, SHA256 string
	Size                      int64
}
```

- `local` opens its directory with `os.OpenRoot`, so nothing resolves
  outside it. It writes to a temp file in the same directory, `fsync`s the
  file, renames it, and `fsync`s the shard directories (and a newly made
  one), so a crash never leaves a half file under a key and power loss
  after the record commits can't lose the directory entry. Leftover temp
  files (`.tmp-*`) older than the pending TTL are removed when the store
  opens and by `Reconcile`. Mode `0640`, directory `0750`. Keys are sharded
  two levels (`ab/cd/abcd…`) so one directory doesn't hold millions of
  entries.
- `s3` (a nested module `files/s3`) writes with a single `PutObject` for
  small files and a multipart upload past a threshold, with the part
  buffers bounded by a semaphore (a `Put` with unknown size buffers one
  part, at least 5 MiB). Name (percent-encoded), type and SHA-256 go into
  object metadata, as zp does for the name, so the bucket is readable
  without the index and `Rebuild` can recover it (§5.2). `OpenRange` is one
  ranged `GetObject` with the exact range, so `Serve` doesn't re-handshake
  per chunk. The SDK's default trailing checksums break several
  S3-compatible providers: the client sets request checksums to "when
  required". An optional `Presigner` interface on a store is reserved for a
  later redirect-to-presigned-GET in `Serve` (Q7).
- `memory` (in `filestest`) for tests.

### 5.2 The index and the sweeper

The index is a bbolt bucket of protobuf records, keyed by file key:

```
File: key, name, content type, size, sha256, scope, created, state, state_at
state: Pending | Kept | Releasing
```

- **`Put` writes the record first**, as `Pending` with size and type still
  unknown, then the blob, then fills the record in. A crash between the two
  leaves a record with no blob, which the sweeper finds by its age and
  clears. There is no blob without a record, so the sweeper never lists the
  store (D15; review 0001, finding 1).
- `Claim` sets `Kept`. It never touches the blob. A key already
  `Releasing` is `ErrReleased`.
- `Release` asks `InUse` first (when set): a key still held goes back to
  `Kept` and is not deleted. Otherwise it sets `Releasing` and, if the
  store is fast, deletes at once. A failed delete stays `Releasing`, and the
  sweeper retries with backoff until it works. This closes zp's and
  Confab's "delete failed after the record went" hole without the app doing
  anything, and means a posted-back key can't delete a file another
  record holds.
- **The sweeper** (`Run`) looks at `Pending` files older than a TTL (a
  config value, default 15 minutes). For each it calls the app's `InUse`:

  ```go
  // InUse reports which of keys any record still holds.
  type InUse func(ctx context.Context, keys []string) (map[string]bool, error)
  ```

  A key in use is set to `Kept`, with a warning that it was never claimed.
  A key not in use is moved `Pending` to `Releasing` by a compare-and-swap
  on `(state, state_at)` in bbolt, so a `Claim` that lands first wins. After a
  grace period (`release_grace`, default 1 minute) the sweeper asks
  `InUse` again before it deletes the blob: a record that committed
  between the first answer and the swap is found by the second. A file
  is never deleted on age alone. That is D15: the crash between "record
  committed" and "`Claim` called" cannot lose a file.
- **`InUse` is required.** `New` refuses a nil one unless the app passes
  `WithoutInUse()`, which turns the sweeper off for pending files (they stay
  until `Release`d) and logs that at start. A nil `InUse` is a choice, not a
  default. Forgetting a table in an app's `InUse` is the real risk (a
  committed file would look unused): the warning above and the test
  helpers (§8) are what catch it.
- **Caps.** `max_pending_files` and `max_pending_bytes` bound what the
  `Pending` records hold; a `Put` past either is `ErrTooManyPending`. A
  rejected 20 MiB form a second can't fill a disk in the TTL.
- **Reconcile** (`Reconcile(ctx)`, off by default): lists every key in the
  store and asks `InUse` about those marked `Kept`, to catch the orphan
  left when a record was deleted and the process died before `Release`. It
  also removes `local`'s stale temp files. It is a command, not a loop,
  because listing a bucket costs money.
- **Rebuild** (`Rebuild(ctx)`, a command): when the index file is lost,
  lists the store, reads each object's `Stat` (the S3 metadata holds the
  name, type, size and hash) and asks `InUse`; keys that are held come back
  as `Kept`. For `local`, the blobs carry no metadata, so the index file is
  what an app backs up, as it backs up its database; `Rebuild` for `local`
  restores keys and sizes only. Losing the index costs the names and types
  of local files, never the bytes.
- The loop reads bbolt directly, with no cache in front, and keeps its
  transactions short; concurrent `Put`, `Claim` and `Release` use bbolt's
  `Batch`, so they share an `fdatasync` (S2 measures it). A record that
  can't be decoded is set aside and logged by key.
- Once `Releasing` is deleted, the record is removed. The deletion is
  logical in bbolt, as in messages (ADR 0003); the index holds metadata
  only, never contents.

## 6. Serving

```go
// Serve answers r with the file at key.
func (f *Files) Serve(w http.ResponseWriter, r *http.Request, key string, opts ...ServeOption) error

func Inline(types ...string) ServeOption // the types served inline; default: a closed list of raster images, audio and video (never "image/*", never SVG or PDF)
func CacheControl(v string) ServeOption  // default "private, no-cache"
```

- `Content-Disposition` is `inline` only for a type in the inline list and
  without `?download`; otherwise `attachment`. The name is encoded
  (`filename*=UTF-8''…` and an ASCII fallback), so an Arabic name arrives
  intact (RFC 6266, RFC 8187).
- `X-Content-Type-Options: nosniff`; `Content-Security-Policy: default-src
  'none'; style-src 'unsafe-inline'; sandbox`; the stored content type,
  never the client's; `SVG` is attachment unless the app lists it, since it
  can carry script.
- **Reads the index first.** `Serve` reads the record, sets a strong
  `ETag` (the SHA-256) and `Last-Modified`, and answers `If-None-Match`,
  `If-Modified-Since` and `HEAD` without touching the store. A single
  `Range` request goes to `Store.OpenRange` with exactly that range, so S3
  reuses its connection; other requests open the whole file and use
  `http.ServeContent`. `Cache-Control` is `private, no-cache`: the browser
  revalidates each time and the answer is a cheap 304, so a shared
  browser doesn't show a file after the session ended.
- **PDF is an attachment by default.** Chromium's PDF viewer doesn't run
  under `sandbox`, and without it a PDF on the app's origin can carry
  actions. A route that wants PDFs inline passes `Inline("application/pdf")`
  and `Serve` then sends `Content-Security-Policy: default-src 'none';
  object-src 'self'`, `Cross-Origin-Resource-Policy: same-origin` and
  `X-Permitted-Cross-Domain-Policies: none`; the guide recommends a
  cookie-less asset domain for untrusted PDFs. Spike S3 checks it in a browser.
- A key that isn't a key, or isn't stored, is `ErrNotFound`, answered as a
  404 by handlers' error mapping. A file `Releasing` is not found.
- `Serve` checks nothing about the caller, apart from `RequireScope` when a
  route passes it (a file uploaded in one scope isn't served to another).
  Confab's `//h:auth session` route stays the gate, and a file is private by
  being behind it; a route serving many kinds of file passes the scope its
  caller may read, or looks the key up in its own tables first.

## 7. Configuration

Getter interfaces, one per part, so a library depends on getters and not on
a config struct. `filesschema` (a nested module) gives each as a cfgx
group, pinned with `GoName`:

| Group | Keys |
|---|---|
| `files` (core) | `backend` (enum: `local`, `s3`; required, no fallback), `max_size`, `pending_ttl` (15 minutes), `release_grace` (1 minute), `max_pending_files`, `max_pending_bytes`, `index` (path of the bbolt file, unless the app passes its own) |
| `files.local` | `dir` |
| `files.s3` | `endpoint`, `region` (required), `bucket` (required), `access_key` (`Secret`), `secret_key` (`Secret`), `path_style` |

`files/wire` builds the `Store` from `files.backend`, so an app switches
between `local` and `s3` by configuration. A missing S3 setting is an error
at startup, as zp's missing region is, and a bad credential fails on first
use with an error that names no key.

Every setting's label is an i18n key through cfgx's `App.Labels()`, as
every cfgx setting's is.

## 8. Development and tests

```go
package filestest

func New(t testing.TB, opts ...files.Option) *files.Files // in-memory store, in-memory index, a test clock
func (c *Clock) Advance(d time.Duration)

// AssertNoOrphans fails t if a blob has no record, or a kept record has no blob.
func AssertNoOrphans(t testing.TB, f *files.Files)
// AssertSettled advances the clock past the TTL and the grace, sweeps with
// inUse, and fails t if a Pending or Releasing record is left. After a
// forced commit failure this is what shows the sweeper cleans up; Pending
// alone doesn't count as settled.
func AssertSettled(t testing.TB, f *files.Files, inUse files.InUse)
func AssertStored(t testing.TB, f *files.Files, key string) files.File

// Sweep runs the sweeper once, with the clock as it stands.
func Sweep(t testing.TB, f *files.Files, inUse files.InUse)
```

- `filestest` also holds conformance tests for a `Store`
  (`filestest.TestStore(t, newStore)`: it also tries keys such as `../x`,
  `a`, and 31 and 33 hex digits, and ranges), run by `local`, `s3` against a
  local S3-compatible service in CI (MinIO or similar, in Docker), and
  `memory`.
- A handlers-level test (`handlerstest`) of the Confab shape: fail the
  record's commit and assert no orphan.
- `i18ntest` shows a translated error.

## 9. ui, handlers, auth, and Confab

- **ui.** files owns the getter interface (§4). ui's `ui/forms/files`
  gains `StoredOf(f interface{ GetKey() string; GetName() string;
  GetContentType() string }, href interface{ URL() string }) Stored`,
  setting `Image` from the content type (never for SVG). A form adapter
  accepts a posted key only if the record already holds it, or it is a
  file this request's `Put` just stored: a key a user invents or borrows
  from another record isn't kept. ui keeps its leaf types; nothing
  in ui imports files (a structural interface needs no import). An
  amendment to ui, asked of it, not made here.
- **handlers.** A route to serve files is the app's: `//h:path
  /files/{key...}`, `//h:auth session`, one line calling `Serve`. An upload
  route declares `//h:body` for its size. files adds nothing to handlers.
- **auth.** Nothing in v0.1. Per-file permissions (who may open a file) are
  the route's.
- **Confab** replaces `internal/confab/files.go`, the four `Put`/`Delete`
  sequences and its `storage.files` setting. Done when its handlers have no
  orphan-cleanup code and `AssertNoOrphans` passes after a forced commit
  failure and `AssertSettled`. I4's speaker photos on a second backend (neozp I4) use `s3`.

## 10. Out of v0.1

- Thumbnails and image processing (zp has them). They pull in an imaging
  dependency and a format zoo; if wanted, a nested module reading a `Store`.
- Fetching a file from a URL (zp has it, and Confab's photo import does
  it). It is a server-side request forgery vector, and a host allowlist
  isn't enough: DNS rebinding and redirects reach `169.254.169.254` and
  private ranges. The rules for any fetcher, an app's until a nested module
  `files/fetch` exists: check the address in `net.Dialer.Control` *after*
  resolution (refuse loopback, link-local, private and metadata
  addresses), check every redirect hop in `CheckRedirect`, send no
  credentials or cookies, and cap the time and the bytes (`io.LimitReader`).
  Confab's importer follows them in spike S3.
- Direct-to-S3 uploads, presigned URLs, resumable uploads.
- Versions, per-user quotas and storage accounting (the store-wide caps on
  pending files are in v0.1).
- Virus scanning and encryption at rest (the bucket's job).
- Copying, listing by prefix as an app feature, `DeletePrefix`. Keys are
  opaque, so prefixes mean nothing.
- More than one process (neozp D3).

## 11. The questions, and epistemer's answers (2026-12-02)

epistemer **took every default below**, including the four changed by review
0001 (Q4, Q7, Q10, Q12) and the added Q13, after the spikes (§12) left them
standing. The spikes' one proposal, a small `files/fetch` helper for Q6
([ADR 0003](adr/0003-serving-and-fetch.md)), was **not** taken: Q6 stays "no
fetching in v0.1", with the fetcher rules of §10 written down.


| # | Question | Default (taken) |
|---|---|---|
| Q1 | Pending-and-claim with an `InUse` sweeper, or leave orphans to the app (as zp and Confab do)? | Pending, claim, sweep (D4, D15): the crash window is real and both apps hit it |
| Q2 | Does the package keep a file's metadata in its own index, or does the app keep name, type and size in its database (as Confab's `talk_files` does)? | The package keeps it (D5); the app may copy it. Without the index, pending and release have nothing to stand on |
| Q3 | S3 client: a maintained SDK (`aws-sdk-go-v2`), the `gocloud.dev/blob` abstraction zp uses, or a small SigV4 client of our own? | Decided by spike S1. Leaning to the SDK inside the nested module, since zp's trimmed copy shows the cost of carrying a client |
| Q4 | Content-type detection: the standard library's `http.DetectContentType` (as Confab does, 512 bytes, about a dozen types) or the `mimetype` library (zp's, hundreds of types)? | **Changed by review 0001:** `github.com/gabriel-vasile/mimetype` (no dependencies; reads a bounded prefix and looks inside ZIPs, XML roots and ISO-BMFF brands). The standard library never answers `octet-stream` for `.svg`, `.csv` or `.docx`, so an extension table over it was dead code or let the client's file name decide, and it has no signature for AVIF, HEIC, M4A, FLAC or MOV. No extension table. `image/*` doesn't match SVG |
| Q5 | Thumbnails in v0.1? | No (§10); a later nested module |
| Q6 | Fetch from a URL in v0.1? | No (§10) |
| Q7 | Presigned or direct-to-bucket uploads and downloads? | No for v0.1: bytes go through the app. **Rationale corrected by review 0001:** a presigned *download* doesn't skip auth (the route authorises, then redirects to a short-lived signed GET with the headers signed in); it saves egress and is reserved as an optional `Presigner` on a store, for a later minor. Direct *uploads* stay out: they skip the sniffing and the cap |
| Q8 | Key shape: 32 hex digits, or a sortable ID (ULID) so `List` shows creation order? | 32 hex (D3), for what Confab has already; order comes from the index |
| Q9 | Where the index lives: a bucket in the app's bbolt file, or its own file? | Its own file (D6), as messages' outbox: no write contention with auth, no deadlock if an app calls it inside its own transaction |
| Q10 | The inline list: images other than SVG, audio, video and PDF, as the default? | **Changed by review 0001:** a closed list of concrete raster image, audio and video types, and not PDF (Chromium's viewer doesn't run under `sandbox`; §6). `Inline(...)` changes it per route, and a route that lists `application/pdf` gets the PDF headers |
| Q11 | Does files declare the getter interface (§4), or does ui keep owning the shape through `Stored`? | files declares it (neozp's rule); ui adds `StoredOf` |
| Q12 | The sweeper's TTL for pending files | **Changed by review 0001:** 15 minutes (`files.pending_ttl`), with `release_grace` 1 minute and caps on pending files and bytes. Pending lives from `Put` to the record's commit, seconds in a request; 24 hours let one client store a day of rejected uploads. Raise it for a workflow that uploads, then waits |
| Q13 | Does a `Put` carry an optional scope (D19) that `Claim`, `Release`, `Open`, `Stat` and `Serve` can require? | Yes: opaque string, no meaning to the package. Without it a key round-tripped through a form is the only barrier between two users' files, and the form adapter's subset rule is the app's |

## 12. Spikes, before the interface is locked

- **S1. S3.** Store, open with a range, delete and list against MinIO,
  with the SDK, `gocloud.dev/blob` and a small signed client, in a nested
  module. Measure the dependency's cost in binary size and build time.
  Check path-style and a custom endpoint, and a multipart upload past a
  threshold. Check that a single `Range` is one exact `GetObject` (no
  `HeadObject`, a reused connection), the request-checksum setting against
  two S3-compatible providers, and the part buffers under concurrent
  uploads. Record the choice as an ADR.
- **S2. The index and the sweeper.** Put, claim, release and sweep in
  bbolt with protobuf records and a test clock. Kill the process between
  the record write and the blob write, between the blob and the record's
  fill-in, between the record's commit and `Claim`, and between a record's
  deletion and `Release`; show no file referenced by a record is ever
  deleted and no blob is left without a record (D15). Race a `Claim` and a
  sweep on one key, and a record that commits between the sweeper's two
  `InUse` calls. Measure `Put` and `Open` with the index in the path, with
  and without `Batch`; check whether NFC needs `golang.org/x/text`.
- **S3. Confab on files.** Replace `files.go` and the four sequences; run
  the forced-commit-failure test and `AssertNoOrphans`; serve an uploaded
  HTML file and an SVG and check the headers; upload an Arabic file name
  (and a 300-byte one) and open it in a browser; open an inline PDF with and
  without `Inline("application/pdf")` in Chromium and Firefox; make
  Confab's photo import refuse a redirect to a private address.
- **S4. ui.** The `StoredOf` adapter on a talk form, and a 413 on a body
  past `//h:body`, end to end in the browser.

### Spike results (2026-12-01)

- **S1** ([ADR 0001](adr/0001-s3-client.md)): the AWS SDK for Go v2 in a nested
  module, with request checksums `WhenRequired`; `gocloud.dev/blob` is rejected
  (trailing checksums with no setting, four times the memory, 23 MB). Q3's
  default stands. Run against versitygw; MinIO's images can't be pulled.
- **S2** ([ADR 0002](adr/0002-index-and-sweeper.md)): D15 holds at eight kill
  points and 300 interleavings under `-race`, within a bound the guide must state
  (commit within `pending_ttl` of `Put`). `Batch` is ten times faster under
  concurrency. Q12 (15 minutes) stands.
- **S3** ([ADR 0003](adr/0003-serving-and-fetch.md)): §6's headers hold in
  Chromium; a dialer-level fetch helper refuses private, mapped and redirected
  addresses (a proposal for Q6). Firefox and Confab-on-files are not done.
- **S4** ([ADR 0004](adr/0004-ui-adapter.md)): `StoredOf` is twenty lines; ui
  already answers 413. The files-backed browser run waits for the library.

## 13. Risks to check early

| Risk | Check |
|---|---|
| The sweeper deletes a file whose record just committed | D15 and S2's kill points and races; `InUse` is mandatory, asked twice with a grace, and the state change is a compare-and-swap |
| An app's `InUse` forgets a table, so committed files look unused | The warning when the sweeper rescues an unclaimed key; `AssertSettled` in the app's tests; the guide says `InUse` must cover every column that holds a key |
| A user drops another record's key | `Release` consults `InUse`; scope (Q13); the adapter's subset rule |
| Disk or bucket fills with rejected uploads | 15-minute TTL and the pending caps (S2 measures) |
| The index is lost with the S3 objects intact | `Rebuild` reads the object metadata (S1 checks every provider keeps it) |
| The S3 dependency swamps the module | A nested module; S1 measures it |
| A provider's S3 differs (path style, checksums, headers) | S1 against MinIO, a guide for two or three real providers; zp's header workaround is a record of one |
| A name or type becomes an XSS or a header injection | D8, D9, `Serve`'s tests with `<script>`, `U+202E`, CRLF and a very long name |
| `Seek` over S3 is slow for ranges | S1 measures; ranges use `GetObject` ranges, not a download |
| Two backends drift | One conformance test run by both |
| bbolt's freed pages keep metadata after a delete | The index holds names and types, not contents; the file's blob is in the store; `Compact`, as messages' |

## 14. What changed on 2026-12-02

| Where | Was | Is |
|---|---|---|
| Header, §3, §11 | decisions D4, D5, D7, D8, D17, D19 and Q1–Q13 open | all answered by epistemer: every default taken |
| §10, Q6 | the spike's `files/fetch` proposal pending | not taken: no fetching in v0.1; the rules for an app's fetcher stay in §10 |
| roadmap | M0.3 spikes done | M0.3b answers done; M0.4a `interface.md` drafted for the lock |
