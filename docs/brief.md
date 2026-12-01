# neozp `files`: design brief

> Written on 2026-12-01, the second of the three new packages (neozp
> decision D5: messages, then files, then jobs). Decisions marked
> **epistemer** were made by epistemer. Decisions marked **(Claude)** were
> settled while writing this brief and can be overturned before the
> interface is locked. Open questions (§11) each have a default, which an
> unanswered one takes. zp appears only as counts and shapes.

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
| A file is stored, then the record fails to commit: an orphan | A stored file is *pending* until a record claims it, and a sweeper deletes pending files nothing references, after asking the app (§5.2) |
| A record is deleted, then deleting its file fails: an orphan | `Release` queues the delete in the package's own index and retries it (§5.2) |
| The sweeper deletes a file whose record committed just before a crash | It never deletes on age alone: the app's `InUse` answers first (§5.2) |
| An uploaded HTML or SVG file is served inline on the app's origin | `Serve` sends `attachment` for any type outside a short inline list, `nosniff`, and a sandbox CSP (§6) |
| The content type is whatever the client said | The type is sniffed from the bytes, and a `Put` may name the types it accepts (§4) |
| A key becomes a path (traversal), or a name does | Keys are generated and validated; the name is data and never a path (§4) |
| A name with `U+202E` or control characters reaches a `Content-Disposition` header or a page | A name is cleaned at `Put` and encoded per RFC 6266 at `Serve` (§6) |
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
| D4 | Pending and claim | A stored file is pending until `Claim`ed, and is swept only after the app confirms nothing uses it (§5.2) | open (§11 Q1) |
| D5 | Metadata | The package keeps a file's name, type, size, state and times in its own bbolt index (protobuf records), so the app needs to keep only the key | open (§11 Q2) |
| D6 | Index storage | The index is a bbolt file the app opens and passes in, like messages' outbox. Still one process (neozp D3) | (Claude), after messages D10 |
| D7 | Backends | A `Store` interface; `files` ships `local`; `files/s3` is a nested module. No cloud SDK in the root | open (§11 Q3) |
| D8 | Content type | Sniffed from the bytes at `Put` and stored; the client's claim is ignored. `Put` may take an allowlist and refuses others | open (§11 Q4) |
| D9 | Serving | `Serve` helper: attachment unless inline-safe, `nosniff`, sandbox CSP, RFC 6266 names, ranges, `?download` honoured. No authorization: the route's | (Claude), from zp's needs |
| D10 | Size | The limit is read from the stream (config `max_size`, per-`Put` override); a stream past it fails and stores nothing | (Claude) |
| D11 | Configuration | Getter interfaces per part: the core, `local.Config`, `s3.Config`. `filesschema` (nested) gives them as cfgx groups, pinned with `GoName`; credentials are `Secret` | (Claude) |
| D12 | Text | Every text a person reads (errors) is an i18n key in `errors.files.<name>`; no generator, no translations shipped | (Claude) |
| D13 | Errors | `errors` keys with kinds: not found, too large, type not allowed, bad key | (Claude) |
| D14 | Logging | `log/slog`, replaceable by the app. A log names a key and a backend, never a file name or a credential | (Claude) |
| D15 | Guarantee | A committed key's file exists until `Release`d. A crash may leave a file pending, never a record pointing at a swept file | (Claude) |
| D16 | Sweeper | The package's own loop (`Run`), as messages' delivery loop is. When jobs exists it may take the loop over; nothing here waits for it | (Claude), after messages D17 |
| D17 | Not in v0.1 | Thumbnails, fetching a URL, direct-to-S3 uploads and presigned URLs, resumable uploads, versions, quotas, virus scanning, encryption at rest (§10) | open (§11 Q5–Q7) |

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
	Created     time.Time
}

// Getters, so ui and other packages need not import File (§9).
func (f File) GetKey() string
func (f File) GetName() string
func (f File) GetContentType() string
func (f File) GetSize() int64
```

```go
// Put options.
func Accept(types ...string) PutOption // content types a file may have; "image/*" allowed
func MaxSize(n int64) PutOption        // overrides the configured limit, down or up to the hard cap

// Put stores r under a new key and leaves it pending.
func (f *Files) Put(ctx context.Context, name string, r io.Reader, opts ...PutOption) (File, error)

// PutHeader is Put for a multipart file, as ui's forms hand it over.
func (f *Files) PutHeader(ctx context.Context, h *multipart.FileHeader, opts ...PutOption) (File, error)

func (f *Files) Open(ctx context.Context, key string) (io.ReadSeekCloser, File, error) // ErrNotFound
func (f *Files) Stat(ctx context.Context, key string) (File, error)

// Claim marks files as held by a committed record. Calling it twice is fine.
func (f *Files) Claim(ctx context.Context, keys ...string) error

// Release queues the deletion of files whose record is gone. A missing file is no error.
func (f *Files) Release(ctx context.Context, keys ...string) error
```

`Put` refuses a file over the size limit (a reader past it is cut off and
nothing is kept), a type outside `Accept`, an empty name after cleaning
(it becomes a name made from the type, "file.png"), and a context already
done. `PutHeader` doesn't trust `h.Size` or `h.Header`; it reads the
stream.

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
(§5.2), is told yes, and claims the file itself.

## 5. Storage, state and the sweeper

### 5.1 The store

```go
// A Store keeps blobs under keys. Backends implement it; apps rarely call it.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, meta Meta) error // atomic: the key appears whole or not at all
	Open(ctx context.Context, key string) (io.ReadSeekCloser, error)   // ErrNotFound
	Delete(ctx context.Context, key string) error                      // a missing key is no error
	List(ctx context.Context, after string, limit int) ([]string, error)
}

type Meta struct{ ContentType, Name string }
```

- `local` writes to a temp file in the same directory, `fsync`s, and
  renames, so a crash never leaves a half file under a key. Mode `0640`,
  directory `0750`. Keys are sharded two levels (`ab/cd/abcd…`) so one
  directory doesn't hold millions of entries.
- `s3` (a nested module `files/s3`) writes with a single `PutObject` for
  small files and a multipart upload past a threshold. Name and type go
  into object metadata, as zp does, so the bucket is readable without the
  index. Open uses ranged `GetObject` for `Seek`.
- `memory` (in `filestest`) for tests.

### 5.2 The index and the sweeper

The index is a bbolt bucket of protobuf records, keyed by file key:

```
File: key, name, content type, size, created, state, state_at
state: Pending | Kept | Releasing
```

- `Put` writes the blob, then the record as `Pending`. A crash between
  leaves a blob with no record. The sweeper lists the store and deletes
  blobs with no record older than the TTL (they were never handed to
  anyone).
- `Claim` sets `Kept`. It never touches the blob.
- `Release` sets `Releasing` and, if the store is fast, deletes at once. A
  failed delete stays `Releasing`, and the sweeper retries with backoff
  until it works. This closes zp's and Confab's "delete failed after the
  record went" hole without the app doing anything.
- **The sweeper** (`Run`) looks at `Pending` files older than a TTL (a
  config value, default 24 hours). For each it calls the app's `InUse`:

  ```go
  // InUse reports which of keys any record still holds.
  type InUse func(ctx context.Context, keys []string) (map[string]bool, error)
  ```

  A key in use is set to `Kept`. A key not in use is set to `Releasing` and
  deleted. If `InUse` fails or is nil, nothing is swept: a file is never
  deleted on age alone. That is D15: the crash between "record committed"
  and "`Claim` called" cannot lose a file.
- **Reconcile** (`Reconcile(ctx)`, off by default): lists every key in the
  store and asks `InUse` about those marked `Kept`, to catch the orphan
  left when a record was deleted and the process died before `Release`.
  It is a command, not a loop, because listing a bucket costs money.
- The loop reads bbolt directly, with no cache in front, and keeps its
  transactions short. A record that can't be decoded is set aside and
  logged by key.
- Once `Releasing` is deleted, the record is removed. The deletion is
  logical in bbolt, as in messages (ADR 0003); the index holds metadata
  only, never contents.

## 6. Serving

```go
// Serve answers r with the file at key.
func (f *Files) Serve(w http.ResponseWriter, r *http.Request, key string, opts ...ServeOption) error

func Inline(types ...string) ServeOption // the types served inline; default: a short list of images, audio, video, PDF
func CacheControl(v string) ServeOption  // default "private, max-age=3600"
```

- `Content-Disposition` is `inline` only for a type in the inline list and
  without `?download`; otherwise `attachment`. The name is encoded
  (`filename*=UTF-8''…` and an ASCII fallback), so an Arabic name arrives
  intact (RFC 6266, RFC 8187).
- `X-Content-Type-Options: nosniff`; `Content-Security-Policy: default-src
  'none'; style-src 'unsafe-inline'; sandbox`; the stored content type,
  never the client's; `SVG` is attachment unless the app lists it, since it
  can carry script.
- Ranges and conditional requests through `http.ServeContent`, with the
  index's `Created` as the modification time. For S3 the ranges are the
  store's.
- A key that isn't a key, or isn't stored, is `ErrNotFound`, answered as a
  404 by handlers' error mapping. A file `Releasing` is not found.
- `Serve` checks nothing about the caller. Confab's `//h:auth session` route
  stays the gate, and a file is private by being behind it.

## 7. Configuration

Getter interfaces, one per part, so a library depends on getters and not on
a config struct. `filesschema` (a nested module) gives each as a cfgx
group, pinned with `GoName`:

| Group | Keys |
|---|---|
| `files` (core) | `backend` (enum: `local`, `s3`; required, no fallback), `max_size`, `pending_ttl`, `index` (path of the bbolt file, unless the app passes its own) |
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

// AssertNoOrphans fails t if a blob has no pending or kept record, or a kept record has no blob.
func AssertNoOrphans(t testing.TB, f *files.Files)
func AssertStored(t testing.TB, f *files.Files, key string) files.File

// Sweep runs the sweeper once, with the clock as it stands.
func Sweep(t testing.TB, f *files.Files, inUse files.InUse)
```

- `filestest` also holds conformance tests for a `Store`
  (`filestest.TestStore(t, newStore)`), run by `local`, `s3` against a
  local S3-compatible service in CI (MinIO or similar, in Docker), and
  `memory`.
- A handlers-level test (`handlerstest`) of the Confab shape: fail the
  record's commit and assert no orphan.
- `i18ntest` shows a translated error.

## 9. ui, handlers, auth, and Confab

- **ui.** files owns the getter interface (§4). ui's `ui/forms/files`
  gains `StoredOf(f interface{ GetKey() string; GetName() string;
  GetContentType() string }, href interface{ URL() string }) Stored`,
  setting `Image` from the content type. ui keeps its leaf types; nothing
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
  failure. I4's speaker photos on a second backend (neozp I4) use `s3`.

## 10. Out of v0.1

- Thumbnails and image processing (zp has them). They pull in an imaging
  dependency and a format zoo; if wanted, a nested module reading a `Store`.
- Fetching a file from a URL (zp has it). It is a server-side request
  forgery vector that needs an allowlist and size caps; an app can fetch and
  `Put`.
- Direct-to-S3 uploads, presigned URLs, resumable uploads.
- Versions, quotas, per-user storage accounting.
- Virus scanning and encryption at rest (the bucket's job).
- Copying, listing by prefix as an app feature, `DeletePrefix`. Keys are
  opaque, so prefixes mean nothing.
- More than one process (neozp D3).

## 11. Open questions, each with a default

| # | Question | Default |
|---|---|---|
| Q1 | Pending-and-claim with an `InUse` sweeper, or leave orphans to the app (as zp and Confab do)? | Pending, claim, sweep (D4, D15): the crash window is real and both apps hit it |
| Q2 | Does the package keep a file's metadata in its own index, or does the app keep name, type and size in its database (as Confab's `talk_files` does)? | The package keeps it (D5); the app may copy it. Without the index, pending and release have nothing to stand on |
| Q3 | S3 client: a maintained SDK (`aws-sdk-go-v2`), the `gocloud.dev/blob` abstraction zp uses, or a small SigV4 client of our own? | Decided by spike S1. Leaning to the SDK inside the nested module, since zp's trimmed copy shows the cost of carrying a client |
| Q4 | Content-type detection: the standard library's `http.DetectContentType` (as Confab does, 512 bytes, about a dozen types) or the `mimetype` library (zp's, hundreds of types)? | The standard library, plus a short extension table for the types it can't tell (`.svg`, `.csv`, `.docx`); `Accept` rules exist because it is coarse |
| Q5 | Thumbnails in v0.1? | No (§10); a later nested module |
| Q6 | Fetch from a URL in v0.1? | No (§10) |
| Q7 | Presigned or direct-to-bucket uploads and downloads? | No: bytes go through the app, which keeps one auth path |
| Q8 | Key shape: 32 hex digits, or a sortable ID (ULID) so `List` shows creation order? | 32 hex (D3), for what Confab has already; order comes from the index |
| Q9 | Where the index lives: a bucket in the app's bbolt file, or its own file? | Its own file (D6), as messages' outbox: no write contention with auth, no deadlock if an app calls it inside its own transaction |
| Q10 | The inline list: images other than SVG, audio, video and PDF, as the default? | Yes, and `Inline(...)` changes it per route |
| Q11 | Does files declare the getter interface (§4), or does ui keep owning the shape through `Stored`? | files declares it (neozp's rule); ui adds `StoredOf` |
| Q12 | The sweeper's TTL for pending files | 24 hours (`files.pending_ttl`) |

## 12. Spikes, before the interface is locked

- **S1. S3.** Store, open with a range, delete and list against MinIO,
  with the SDK, `gocloud.dev/blob` and a small signed client, in a nested
  module. Measure the dependency's cost in binary size and build time.
  Check path-style and a custom endpoint, and a multipart upload past a
  threshold. Record the choice as an ADR.
- **S2. The index and the sweeper.** Put, claim, release and sweep in
  bbolt with protobuf records and a test clock. Kill the process between
  the blob write and the index write, between the record's commit and
  `Claim`, and between a record's deletion and `Release`; show no file
  referenced by a record is ever deleted (D15). Measure `Put` and `Open`
  with the index in the path.
- **S3. Confab on files.** Replace `files.go` and the four sequences; run
  the forced-commit-failure test and `AssertNoOrphans`; serve an uploaded
  HTML file and an SVG and check the headers; upload an Arabic file name
  and open it in a browser.
- **S4. ui.** The `StoredOf` adapter on a talk form, and a 413 on a body
  past `//h:body`, end to end in the browser.

## 13. Risks to check early

| Risk | Check |
|---|---|
| The sweeper deletes a file whose record just committed | D15 and S2's three kill points; `InUse` is mandatory for deleting |
| The S3 dependency swamps the module | A nested module; S1 measures it |
| A provider's S3 differs (path style, checksums, headers) | S1 against MinIO, a guide for two or three real providers; zp's header workaround is a record of one |
| A name or type becomes an XSS or a header injection | D8, D9, `Serve`'s tests with `<script>`, `U+202E`, CRLF and a very long name |
| `Seek` over S3 is slow for ranges | S1 measures; ranges use `GetObject` ranges, not a download |
| Two backends drift | One conformance test run by both |
| bbolt's freed pages keep metadata after a delete | The index holds names and types, not contents; the file's blob is in the store; `Compact`, as messages' |
