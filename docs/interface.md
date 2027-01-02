# files — Developer Interface (v0.1, locked)

> Status: **locked on 2026-12-11** under neozp D18, which locks it once it
> covers private files: amendment A1 (§12) does, and §11's eight points take
> their defaults. Drafted on 2026-12-02 from the design brief
> ([brief.md](brief.md) §§4–9, with epistemer's answers of the same day: every
> default of Q1–Q13 taken) and the spikes ([ADRs 0001–0004](adr/)). A change
> now needs an amendment, recorded in §12; under neozp D19 an additive one is
> the package's call and epistemer can overturn it, and a breaking one is
> epistemer's.
>
> The section numbers follow the brief's where they can.

## 1. Modules and packages

| Module | Package | What | Depends on |
|---|---|---|---|
| `github.com/epistemer/files` | `files` | `Files`, `File`, `Put`, `PutHeader`, `Open`, `Stat`, `Claim`, `Release`, the sweeper (`Run`, `Reconcile`, `Rebuild`), `Serve`, private files and their links (`Private`, `Link`, `ServeLink`, §6.1), the `Store` interface, errors (§4–§6, §9) | `bbolt`, `cfgx` (its `Secret` type only, as auth's root), `errors`, `i18n`, `mimetype`, `golang.org/x/text` (NFC) |
| | `files/local` | the local directory `Store` over `os.OpenRoot` (§5.1) | |
| | `files/filestest` | in-memory `Store` and index, test clock, `Assert*`, the `Store` conformance suite (§8) | |
| `github.com/epistemer/files/s3` | `s3` | the S3-compatible `Store` over the AWS SDK for Go v2 (ADR 0001) | `files`, `aws-sdk-go-v2` |
| `github.com/epistemer/files/wire` | `wire` | builds the `Store` from `files.backend` (§7); a module of its own (A5) | `files`, `files/local`, `files/s3` |
| `github.com/epistemer/files/filesschema` | `filesschema` | the cfgx fragments for `files`, `files.local`, `files.s3` (§7) | `files`, `cfgx/dsl` |

The root imports no cloud SDK and no `cfgx/dsl`. `files/fetch` (a guarded URL
fetcher) is **not** in v0.1 (Q6): §10 says the rules an app's fetcher follows.
The ui side (`StoredOf`) is a ui amendment, not part of this module (§9).

## 2. Guarantees

1. **A committed key's file exists until `Release`d (D15).** A crash can leave a
   file pending, never a record pointing at a swept file, and never a blob
   without an index record: `Put` writes the record before the blob.
2. **A file is never deleted on age alone.** The sweeper asks the app's `InUse`,
   moves `Pending` to `Releasing` by a compare-and-swap on `(state, state_at)`,
   waits `release_grace`, and asks `InUse` again before it deletes the blob.
   The guarantee holds within one stated bound: the record commits within
   `pending_ttl` of `Put` returning (ADR 0002, A3).
3. **`Release` never deletes a file another record holds.** It asks `InUse`
   first; a key still held goes back to `Kept`.
4. **A key is never a path.** Every `Store` calls `ValidKey` first
   (`^[0-9a-f]{32}$`); `local` opens its directory with `os.OpenRoot`.
5. **The content type is sniffed from the bytes, never from the file name.** The
   client's claim is ignored. `Accept("image/*")` never matches SVG.
6. **Integrity.** `Put` computes a SHA-256 over the stream and keeps it in the
   record; it is the strong `ETag`. The object's metadata holds it only when
   the store is given it (A5).
7. **Bounded growth.** `max_size` is read from the stream, not the header;
   `max_pending_files` and `max_pending_bytes` bound pending records
   (`ErrTooManyPending`), and `max_pending_files_each` and
   `max_pending_bytes_each` what one uploader has of them
   (`ErrUploaderPending`, A9); `pending_ttl` is 15 minutes.
8. **Safe serving by default.** `Serve` sends `attachment` outside a closed
   inline list (PDF and SVG are attachments), `nosniff`, a sandbox CSP, an
   RFC 6266 file name, a strong `ETag`, `private, no-cache`.
9. **Durable local writes.** `local.Put` writes a temp file, `fsync`s it,
   renames it and `fsync`s the shard directories.
10. **No credential, name or file content in a log or an error.** Logs
    (`log/slog`) name a key and a backend; an error never carries a secret.
11. **Records are protobuf in bbolt.** The index holds metadata only, never
    contents (messages' ADR 0003 explains why a bbolt delete is logical).
12. **A private file is served only through a link (A1).** `Serve` answers
    `ErrNotFound` for a private file, whatever the route; `Open` and `Stat`
    still give the app its bytes. A file is private when put with `Private()`,
    or with no `Public()` in a `Files` made `WithPrivateDefault()`; `Rebuild`
    brings back every file whose store kept no flag as private. A link names
    one file, one subject (who opens it) and an expiry no later than
    `link_ttl` from when it was made; it is signed with the link secret, so it
    can't be guessed or changed, and `ServeLink` refuses a forged, expired or
    other subject's link the same way it refuses a missing file. Rotating the
    secret (the previous one still checks) ends no link early; dropping the
    previous one ends them all.

## 3. Decisions

The brief's §3 numbering holds. All decisions D4, D5, D7, D8, D17 and D19 that
were open are now **epistemer's** (2026-12-02); the rest are (Claude), from the
brief, and can be overturned at the lock.

## 4. `files` — the model

```go
package files // import "github.com/epistemer/files"

// File is a stored file.
type File struct {
	Key         string    // 32 hex digits, generated; opaque
	Name        string    // cleaned: valid UTF-8, NFC, no path, control or bidi characters, at most 255 bytes
	ContentType string    // sniffed from the bytes
	Size        int64
	SHA256      string    // hex, over the stored bytes
	Scope       Scope     // A7: a declared kind and an id; zero if none (D19)
	Private     bool      // A1: served only by ServeLink
	Created     time.Time
}

// The getters the ui adapter reads (§9): the interface files owns.
func (f File) GetKey() string
func (f File) GetName() string
func (f File) GetContentType() string
func (f File) GetSize() int64

// ValidKey reports whether k is a generated key. Every Store calls it first.
func ValidKey(k string) bool

type Files struct{ /* unexported */ }

func New(s Store, index *bbolt.DB, cfg Config, inUse InUse, opts ...Option) (*Files, error)
func WithoutInUse() Option          // an explicit opt out: no sweeping of pending files (logged at start)
func WithClock(c Clock) Option      // tests
func WithLogger(l *slog.Logger) Option
func WithRecorder(r Recorder) Option
func WithPrivateDefault() Option    // A1: every Put is private unless it says Public()

// InUse reports which of keys any record still holds. It is required (D4).
type InUse func(ctx context.Context, keys []string) (map[string]bool, error)

// Put options.
type PutOption func(*putOptions)
func Accept(types ...string) PutOption // content types; "image/*" matches raster images only; list image/svg+xml by name
func MaxSize(n int64) PutOption        // down, or up to the hard cap
func WithScope(s Scope) PutOption      // D19, A7
func Private() PutOption               // A1: served only by ServeLink (§6.1); needs the link secret
func Public() PutOption                // A1: served by Serve, in a Files made WithPrivateDefault

// Put stores r under a new key and leaves it pending: record first, then blob,
// then the record filled in.
func (f *Files) Put(ctx context.Context, name string, r io.Reader, opts ...PutOption) (File, error)
// PutHeader is Put for a multipart file; it reads the stream and trusts neither h.Size nor h.Header.
func (f *Files) PutHeader(ctx context.Context, h *multipart.FileHeader, opts ...PutOption) (File, error)

// Open returns the file's bytes and record. The seeker opens ranges lazily from the record's Size.
func (f *Files) Open(ctx context.Context, key string, opts ...CallOption) (io.ReadSeekCloser, File, error)
func (f *Files) Stat(ctx context.Context, key string, opts ...CallOption) (File, error)

// Claim marks files held by a committed record. Twice is fine. A Releasing file is ErrReleased.
func (f *Files) Claim(ctx context.Context, keys []string, opts ...CallOption) error
// Release queues the deletion of files whose record is gone; it asks InUse first.
func (f *Files) Release(ctx context.Context, keys []string, opts ...CallOption) error

// CallOption applies to Claim, Release, Open, Stat and Serve.
type CallOption func(*callOptions)
func RequireScope(s Scope) CallOption  // ErrScope if the file's scope differs
```

`Put` refuses a file over `max_size` (nothing is kept), a type outside
`Accept` (`ErrTypeNotAllowed`), a done context, and a store over its pending
caps (`ErrTooManyPending`); an empty name after cleaning becomes one made from
the type ("file.png"). The name is cut at 255 bytes on a rune boundary, the
stem shortened and the extension kept. The content type is sniffed from a
bounded prefix by `mimetype` (Q4); there is no extension table.

An app's save reads (Confab's `SaveTalk`):

```go
stored, err := fs.PutHeader(ctx, h)          // pending
err = db.SaveTalk(ctx, in, keys(stored))     // the record commits with the keys
_ = fs.Claim(ctx, keys(stored))              // best effort; the sweeper repeats it
_ = fs.Release(ctx, dropped)                 // best effort; the queue repeats it
```

A forgotten `Claim` loses nothing: the sweeper asks `InUse`, is told yes, claims
the file and logs a warning.

## 5. Storage, state and the sweeper

### 5.1 The `Store`

```go
// Store keeps blobs under keys. Backends implement it; apps rarely call it.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, meta Meta) error // atomic: whole or not at all
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) // length < 0: to the end; ErrNotFound
	Stat(ctx context.Context, key string) (Meta, error)                // ErrNotFound
	Delete(ctx context.Context, key string) error                      // a missing key is no error
	List(ctx context.Context, after string, limit int) ([]string, error) // for Reconcile and Rebuild only
}

type Meta struct {
	ContentType, Name, SHA256 string
	Size                      int64 // -1 if unknown
	Private                   bool  // A1; a store that keeps no metadata reports true
}

// Presigner is an optional interface a Store may implement; v0.1's Serve does
// not use it (Q7).
type Presigner interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration, h http.Header) (string, error)
}
```

- **`files/local`**: `local.New(cfg local.Config) (*Store, error)`; sharded
  `ab/cd/abcd…`; `os.OpenRoot`; temp file, `fsync`, rename, `fsync` of the shard
  directories; stale `.tmp-*` older than `pending_ttl` removed at open and by
  `Reconcile`; mode `0640`, directories `0750`.
- **`files/s3`**: `s3.New(ctx, cfg s3.Config, opts ...s3.Option) (*Store, error)` (A5); single
  `PutObject` for small files, multipart above a threshold with part buffers
  bounded by a semaphore; name (percent-encoded), type and SHA-256 in object
  metadata, and the private flag (A1); one exact ranged `GetObject` per `OpenRange`; request checksums set
  to "when required" (ADR 0001).
- **`filestest`'s `memory`** for tests.

### 5.2 The index and the sweeper

The index is a bbolt bucket of protobuf records in a file the app opens and
passes to `New` (D6; its own file by default in `wire`), keyed by file key:

```
File: key, name, content type, size, sha256, scope, private, created, state, state_at
state: Pending | Kept | Releasing
```

- `Put` writes the record `Pending` first, then the blob, then fills the
  record in. `Claim` sets `Kept` (`ErrReleased` on a `Releasing` key).
- `Release` asks `InUse` first; a held key goes back to `Kept`; otherwise it
  sets `Releasing`, and the sweeper deletes it after `release_grace`, asking
  `InUse` again first (A3); a failed delete stays `Releasing` and the sweeper
  retries a grace later.
- `(*Files).Run(ctx) error` is the sweeper's loop (D16): `Pending` files older
  than `pending_ttl` are checked with `InUse`; a held one becomes `Kept` with a
  warning; an unheld one goes `Pending` to `Releasing` by compare-and-swap, and
  after `release_grace` is checked again before the blob is deleted. It reads
  bbolt directly, with short transactions, and uses `bbolt`'s `Batch` for
  concurrent writers. An undecodable record is set aside and logged by key. A
  second `Run` is `ErrAlreadyRunning`.
- `(*Files).Reconcile(ctx) error` (a command, off by default): lists the store,
  asks `InUse` about `Kept` records to find the orphan left when a record was
  deleted and the process died before `Release`, and removes `local`'s stale
  temp files.
- `(*Files).Rebuild(ctx) error` (a command): when the index file is lost,
  lists the store, reads each object's `Stat` and asks `InUse`; held keys
  return as `Kept`. For `local` the blobs carry no metadata, so only keys and
  sizes come back: the index file is what an app backs up. A file whose
  store kept no private flag (every `local` file, and an S3 object without
  the metadata) comes back private (A1): an app puts its public images again.
- `(*Files).Compact(ctx)` reclaims the index file, as messages' does.
- When jobs exists the app may run the sweeper as a task of an `Every` job
  instead of `Run`; the package imports nothing of it (neozp D15).

```go
type Recorder func(Event)
type Event struct {
	Time  time.Time
	Key   string
	State State  // Pending, Kept, Releasing, Deleted
	Cause string // "put", "claim", "release", "sweep", "rescue", "reconcile", "rebuild"
}
```

## 6. Serving

```go
// Serve answers r with the file at key.
func (f *Files) Serve(w http.ResponseWriter, r *http.Request, key string, opts ...ServeOption) error

type ServeOption func(*serveOptions)
func Inline(types ...string) ServeOption // default: a closed list of raster images, audio and video (never "image/*", SVG or PDF)
func CacheControl(v string) ServeOption  // default "private, no-cache"
func ServeScope(s Scope) ServeOption     // = RequireScope for Serve
```

Headers: `Content-Disposition` `inline` only for an inline-listed type without
`?download`, else `attachment`, the name as `filename*=UTF-8''…` with an ASCII
fallback; `X-Content-Type-Options: nosniff`; `Content-Security-Policy:
default-src 'none'; style-src 'unsafe-inline'; sandbox`; the stored content
type; a strong `ETag` (the SHA-256), `Last-Modified`, `If-None-Match`,
`If-Modified-Since` and `HEAD` answered from the index without opening the
store; a single `Range` goes to `Store.OpenRange` with exactly that range. A
route passing `Inline("application/pdf")` gets, for a PDF it shows inline
(not with `?download`), `Content-Security-Policy:
default-src 'none'; object-src 'self'`, `Cross-Origin-Resource-Policy:
same-origin` and `X-Permitted-Cross-Domain-Policies: none`. A key that isn't one
or isn't stored, or is `Releasing`, or is private (A1), is `ErrNotFound`.
`Serve` authorises nobody: the route does (handlers' `authguard`).

### 6.1 Private files and their links (A1)

A private file is stored with `Put(..., Private())`, or with no `Public()` in
a `Files` made `WithPrivateDefault()`, which is what an app holding private
files uses: forgetting an option then hides a file rather than showing it.
Nothing serves a private file but a link: the app decides who may open it,
records the opening, and makes a link for that person; the link's route
serves it.

```go
// Link makes a link to the file at key for subject, the one who will open it
// (the app's own name for them, such as "staff:12"; not empty). It is signed
// with the link secret and expires after link_ttl, or sooner with ValidFor.
// The file need not be private. It reads the index only, so an app may call
// it inside its own transaction.
func (f *Files) Link(ctx context.Context, key, subject string, opts ...LinkOption) (Link, error)

type Link struct {
	Token   string    // unpadded base64url, 87 characters; the app puts it in its route's path
	ID      string    // 16 hex digits, random per link; the app may write it in its record of the opening
	Expires time.Time
}

type LinkOption func(*linkOptions)
func ValidFor(d time.Duration) LinkOption // shorter than link_ttl; a longer one is cut to it; d <= 0 means link_ttl
func LinkScope(s Scope) LinkOption        // = RequireScope for Link

// ServeLink answers r with the file the token names, if the token is a valid,
// unexpired link for subject (the one the request's session names).
func (f *Files) ServeLink(w http.ResponseWriter, r *http.Request, token, subject string, opts ...ServeOption) error
```

- **The token** is unpadded base64url of 33 bytes of payload and a 32-byte
  MAC: a version byte (1), the key (16 bytes, the hex key decoded), the
  link's ID (8 bytes) and the expiry (8 bytes, big-endian Unix seconds). The
  MAC is HMAC-SHA256 under the link secret over `"files.link.v1" ‖ payload ‖
  len(subject) (4 bytes, big-endian) ‖ subject`. The subject is not in the
  token at all: `ServeLink` knows it from the session and a token for anyone
  else fails its MAC. Decoding is strict (any other length or alphabet is
  `ErrLink`); the MAC is compared in constant time, first under the secret,
  then under the previous one; the expiry is checked after the MAC, and the
  index is read only after both, so a forged token costs no read.
- **Errors.** `Link`: `ErrNotFound` for a missing or `Releasing` key,
  `ErrScope` on a `LinkScope` mismatch, `ErrBadScope` on a refused one (A8),
  `ErrLinkSecret` when the secret is unset or too short, `ErrBadSubject` for
  an empty subject. `ServeLink`:
  `ErrLinkSecret` as for `Link`; `ErrBackend` when the store fails; and
  `ErrLink` for everything else (an empty subject, a malformed, forged,
  expired or other subject's token, a file gone, `Releasing` or outside
  `ServeScope`), which answers as not found and doesn't say which.
- **Headers.** `ServeLink` sends what `Serve` sends (the same `Inline` list,
  `ETag`, ranges and `HEAD`), but `Cache-Control: private, no-store` and
  `Referrer-Policy: no-referrer`, since the address carries the token; a
  `CacheControl` option is ignored by `ServeLink`. The link keeps working for
  each range request a viewer makes until it expires; a viewer left open
  past `link_ttl` (a long video) has to ask the app again.
- **Revocation.** A link can't be withdrawn one at a time; it lives at most
  `link_ttl`, an hour at most. Dropping both secrets ends every link.
- **The record of an opening is the app's**, written in its own transaction
  when it decides to make the link: files' index is bbolt and can't join that
  transaction (neozp D3), and the decision to let someone in is the app's. A
  link is short and bound to one subject, so the record of the grant is the
  record of the opening. The app makes the link inside that transaction, so
  a failed `Link` rolls the record back, and may write `Link.ID` in it.
- **The token in an address.** The route that redirects to a link sends
  `Cache-Control: no-store` with its `303`, and the app's access log writes
  the link route's path without the token. files' own logs never carry one.
- **Public images** are files put with `Public()` (or put in a `Files`
  without `WithPrivateDefault`), served by the ordinary `Serve` route. A
  private file is never served by `Serve`, so a route that is handed a
  private key still shows nothing private.

An app's two routes read (a toy shop's order document):

```go
// GET /orders/{id}/files/{key}: the app's rules, then a link
func (h *Orders) Document(w http.ResponseWriter, r *http.Request) error {
	actor := session.Actor(r)
	id, key := orderID(r), r.PathValue("key")
	var l files.Link
	err := h.db.InTx(r.Context(), func(tx pgx.Tx) error {
		// checks the role and that key is a document of order id, and
		// audits the opening
		if err := h.orders.OpenDocument(r.Context(), tx, actor, id, key); err != nil {
			return err
		}
		var err error
		l, err = h.files.Link(r.Context(), key, subject(actor)) // "staff:12", "customer:40"
		return err
	})
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/files/l/"+l.Token, http.StatusSeeOther)
	return nil
}

// GET /files/l/{token}, //h:auth session
func (h *Files) Open(w http.ResponseWriter, r *http.Request) error {
	return h.files.ServeLink(w, r, r.PathValue("token"), subject(session.Actor(r)))
}
```

## 7. Configuration, `files/filesschema`, `files/wire`

```go
package files

type Config interface {
	FilesMaxSize() int64
	FilesPendingTTL() time.Duration
	FilesReleaseGrace() time.Duration
	FilesMaxPendingFiles() int
	FilesMaxPendingBytes() int64
	FilesLinkTTL() time.Duration          // A1
	FilesLinkSecret() cfgx.Secret         // A1; at least 32 bytes
	FilesLinkSecretPrevious() cfgx.Secret // A1; at least 32 bytes when set; checks old links during a rotation
}

// package local
type Config interface{ FilesLocalDir() string }

// package s3
type Config interface {
	FilesS3Endpoint() string
	FilesS3Region() string
	FilesS3Bucket() string
	FilesS3AccessKey() cfgx.Secret
	FilesS3SecretKey() cfgx.Secret
	FilesS3PathStyle() bool
}

// package wire
type StoreConfig interface {
	FilesBackend() files.Backend // BackendLocal | BackendS3, required, no fallback
	local.Config
	s3.Config
}
func NewStore(ctx context.Context, cfg StoreConfig, logger *slog.Logger) (files.Store, error)
```

| Group | Key | Type & modifiers | Default | Getter |
|---|---|---|---|---|
| `files` | `backend` | `Enum(local, s3)`, `Required()` | none | `FilesBackend()` |
| | `max_size` | `Bytes`, `Min(1KiB)` | `20 MiB` | `FilesMaxSize()` |
| | `pending_ttl` | `Duration`, `Min(1m)` | `15m` | `FilesPendingTTL()` |
| | `release_grace` | `Duration`, `Min(1s)` | `1m` | `FilesReleaseGrace()` |
| | `max_pending_files` | `Int`, `Min(1)` | `1000` | `FilesMaxPendingFiles()` |
| | `max_pending_bytes` | `Bytes`, `Min(1MiB)` | `1 GiB` | `FilesMaxPendingBytes()` |
| | `max_pending_files_each` | `Int`, `Min(0)` | `0`, no limit | `FilesMaxPendingFilesEach()` (A9) |
| | `max_pending_bytes_each` | `Bytes`, `Min(0)` | `0`, no limit | `FilesMaxPendingBytesEach()` (A9) |
| | `index` | `Path` | `files-index.db` | `FilesIndex() string` |
| | `link_ttl` | `Duration`, `Min(10s)`, `Max(1h)` | `5m` | `FilesLinkTTL()` (A1) |
| | `link_secret` | `Secret` | unset | `FilesLinkSecret()` (A1) |
| | `link_secret_previous` | `Secret` | unset | `FilesLinkSecretPrevious()` (A1) |
| `files.local` | `dir` | `Path` | `files` | `FilesLocalDir()` |
| `files.s3` | `endpoint`, `bucket`, `region` | `String`; `bucket` and `region` `Required()` | | `FilesS3…()` |
| | `access_key`, `secret_key` | `Secret` | unset | `FilesS3AccessKey()`, `…SecretKey()` |
| | `path_style` | `Bool` | `false` | `FilesS3PathStyle()` |

`filesschema` is a nested module; its groups are pinned with `GoName`. A
missing S3 setting is an error at startup; a bad credential fails at first use
with an error that names no key. The getters are read at each call, so a
changed `link_secret` or `link_ttl` takes effect without a restart. The link
secret is unset by default: an app with no private files needs none, and a
private `Put`, `Link` and `ServeLink` answer `ErrLinkSecret` until it is set,
so a private file isn't stored while nothing could open it. Each secret is
checked at every read, not only at `New`: one set shorter than 32 bytes is
refused as if unset (and logged, without its value), so a bad reload fails
closed. Unsetting the secret later leaves private files stored and unservable
until it is set again. The two getters are read one after the other, so a
link checked during a rotation may fail once.

## 8. `files/filestest`

```go
package filestest

func New(t testing.TB, opts ...files.Option) *files.Files // in-memory store and index, a test clock
type Clock struct{ /* unexported */ }
func (c *Clock) Advance(d time.Duration)

func AssertNoOrphans(t testing.TB, f *files.Files) // no blob without a record, no Kept record without a blob
// AssertSettled advances the clock past pending_ttl and release_grace, sweeps with
// inUse and fails if a Pending or Releasing record is left (a bare Pending record does not count).
func AssertSettled(t testing.TB, f *files.Files, inUse files.InUse)
func AssertStored(t testing.TB, f *files.Files, key string) files.File
func Sweep(t testing.TB, f *files.Files, inUse files.InUse) // one pass, clock as it stands

// TestStore is the conformance suite of a Store, run by local, s3 (against an
// S3-compatible service in CI) and memory: keys such as "../x", "a", 31 and 33
// hex digits, ranges, atomicity, a missing key.
func TestStore(t *testing.T, newStore func(t *testing.T) files.Store)
```

Also: the spikes' tests (eight kill points, 300 `Claim`-versus-sweep
interleavings under `-race`, ADR 0002) as the sweeper's first tests; a forced
commit failure then `AssertSettled`; the serving header tests with `<script>`,
`U+202E`, CRLF and a very long name; `i18ntest` on every error.

## 9. ui, handlers, auth and Confab

- **ui** gains `StoredOf(f interface{ GetKey() string; GetName() string;
  GetContentType() string }, href interface{ URL() string }) Stored` in
  `ui/forms/files`, setting `Image` from the content type, never for SVG (ADR
  0004, about twenty lines): an amendment to ui, asked of it, not made here. A
  form adapter keeps a posted key only if the record already holds it or this
  request's `Put` just stored it.
- **handlers**: the serving route is the app's, `//h:path /files/{key...}`,
  `//h:auth session`, one line calling `Serve`; an upload route declares
  `//h:body`. Nothing is added to handlers.
- **auth**: nothing in v0.1.
- **Confab** replaces `internal/confab/files.go`, its four `Put`/`Delete`
  sequences and `storage.files`; done when its handlers have no orphan cleanup
  and `AssertSettled` passes after a forced commit failure.

### Errors (`errors.files.*`)

| Variable | Key | English text | Kind | Meaning |
|---|---|---|---|---|
| `ErrNotFound` | `errors.files.not_found` | `file not found` | `NotFound` | not a key, not stored, or `Releasing` |
| `ErrTooLarge` | `errors.files.too_large` | `file is too large` | `Invalid` | past `max_size` |
| `ErrTypeNotAllowed` | `errors.files.type_not_allowed` | `file type is not allowed` | `Invalid` | outside `Accept` |
| `ErrBadKey` | `errors.files.bad_key` | `file key is not valid` | `Invalid` | `ValidKey` is false |
| `ErrTooManyPending` | `errors.files.too_many_pending` | `too many files are waiting to be saved` | `Unavailable` | pending caps reached |
| `ErrUploaderPending` | `errors.files.uploader_pending` | `too many of your files are waiting to be saved` | `RateLimited` | the uploader of `UploadedBy` has as many waiting as one may (A9) |
| `ErrReleased` | `errors.files.released` | `file was released` | `Conflict` | `Claim` of a `Releasing` file |
| `ErrScope` | `errors.files.scope` | `file belongs to another scope` | `NotFound` | `RequireScope` mismatch (answers as not found: it doesn't say the file exists) |
| `ErrBadScope` | `errors.files.bad_scope` | `file scope needs a declared kind and an id` | `Invalid` | a scope `Of` or `All` refused, in any call but `ServeLink`; `WithScope` of a kind not declared (A8) |
| `ErrNoInUse` | `errors.files.no_in_use` | `files needs InUse or WithoutInUse` | `Internal` | `New` with a nil `InUse` and no opt-out |
| `ErrAlreadyRunning` | `errors.files.already_running` | `file sweeper is already running` | `Conflict` | `Run` twice |
| `ErrBackend` | `errors.files.backend` | `file storage is unavailable` | `Unavailable` | a store failure (wraps the cause; no credential) |
| `ErrLink` | `errors.files.link` | `file link is not valid or has expired` | `NotFound` | `ServeLink`: every refusal but the two above and `ErrBackend` (§6.1, A1) |
| `ErrLinkSecret` | `errors.files.link_secret` | `files needs a link secret of at least 32 bytes for private files` | `Internal` | a private `Put`, `Link` or `ServeLink` with the secret unset or short (A1) |
| `ErrBadSubject` | `errors.files.bad_subject` | `file link needs a subject` | `Invalid` | `Link` with an empty subject (A1) |

## 10. Out of v0.1

Thumbnails and image processing; fetching a file from a URL (`files/fetch`, a
guarded dialer, per-hop redirect checks and byte caps: §10 of the brief writes
the rules an app's fetcher follows, and ADR 0003 has the working code);
direct-to-S3 and presigned uploads, resumable uploads; presigned downloads (an
optional `Presigner` is reserved; a private file is never presigned, since a
presigned address is the bucket's and can't be bound to a subject); versions, per-user quotas, storage
accounting; virus scanning and encryption at rest; copying, prefix listing,
`DeletePrefix`; more than one process (neozp D3).

## 11. Open points before the lock

Each has a default; an unanswered one takes it.

1. **The `Claim` and `Release` signature.** Default: a slice of keys and
   `...CallOption` (§4), so a scope can be required. Alternative: variadic keys
   and no options (then scope is checked only at `Put` and `Serve`).
2. **`Files.New`'s arguments.** Default: the `Store`, the bbolt index, a config
   getter, and the required `InUse`. Alternative: `Config` carries the index path
   and `New` opens it.
3. **`golang.org/x/text` for NFC.** Default: yes, in the root (ADR 0002).
   Alternative: clean names without NFC.
4. **`Recorder` and `Event`.** Default: yes, as messages has one, so an
   activity page can show sweeps. Alternative: logs only in v0.1.
5. **`Compact`.** Default: yes, as messages'.
6. **The hard cap on `MaxSize`.** Default: `max_size`'s own value times 1, so a
   per-`Put` `MaxSize` can only lower it; a larger one needs a `files.hard_max`
   key. Alternative: no cap on `MaxSize` (an app that opts in takes the risk).
7. **`ServeScope`.** Default: a `ServeOption` that mirrors `RequireScope`, so
   `Serve` takes one kind of option. Alternative: `Serve` takes `CallOption`.
8. **Where the sweeper runs.** Default: its own `Run` loop (D16); when jobs
   exists, an app may run it as a job's task. No jobs import.

## 12. Amendments

### A1. Private files (2026-12-11, neozp D18)

An app may keep private documents: each may be opened only by its uploader
and by roles the app names, through an address that can't be guessed and
expires, and each opening by staff is recorded. Before A1 `Serve` checked no one and signed
downloads were only reserved. A1 adds, without changing anything already
drafted: `File.Private`, `WithPrivateDefault`, `Private()` and `Public()`
(§4), `Meta.Private` and how `Rebuild` treats a missing flag (§5), the method
and type `Link`, `LinkOption`, `ValidFor`, `LinkScope` and `ServeLink`
(§6.1), guarantee 12 (§2), the `private` field of the index record (§5.2),
three settings (§7) and three errors (§9). The root now imports cfgx for its
`Secret` type, as auth's does.

Decided by Claude under neozp D19 (additive), each overturnable by epistemer:

1. **Links go through the app, not the bucket.** A presigned S3 address
   can't be bound to a subject and skips the headers; Q7's reserved
   `Presigner` stays for public files.
2. **A link is bound to a subject, which is required and not in the token.**
   A link copied into a chat or a log opens nothing for anyone else, and the
   address shows no name or role.
3. **The record of an opening is the app's** (§6.1): a function
   such as the shop's `orders.OpenDocument` writes it in the business
   transaction, which files' bbolt index can't join. No hook in
   files; the app makes the link inside that transaction.
4. **A link stays good until it expires,** for every range request, rather
   than once: a PDF or video viewer asks many times. `link_ttl` is 5
   minutes, at most an hour, since a link can't be withdrawn early.
5. **Private fails closed.** `Serve` refuses a private file outright rather
   than leaving it to routes; `WithPrivateDefault` makes a forgotten option
   hide a file; `Rebuild` brings back a file with no flag as private; a short
   secret is refused at every read.
6. **One error for every bad link** (`ErrLink`, answering as not found), so a
   probe learns nothing about which part failed.

A review by a second Claude session (same model family; the other family's
CLI isn't reachable from where A1 was written) found twelve points before
it landed; all twelve are handled above (the flag through `Rebuild`, the
link made inside the app's transaction, `WithPrivateDefault`, the subject
kept out of the token, secrets checked at every read, the token's layout,
each error case, the token in logs and redirects, a one-hour cap, the word
"served", `File.Private`, and public images without scopes).

### A2. What M1 adds beside the drafted names (2026-12-11, additive)

Building M1 needed a few exported names the draft didn't list; each is
additive (neozp D19) and epistemer can overturn it:

- `files.KeyLen` (32) and `files.MaxNameLen` (255), the two limits §4 states.
- `files.Clock`, the interface `WithClock` takes: `Now() time.Time`.
- `local.(*Store).Close`, which releases the directory, and
  `local.(*Store).RemoveTemp(before time.Time) (int, error)`, which removes
  the temp files a crashed `Put` left. `local.New` calls it for files older
  than 15 minutes (the default `pending_ttl`); `Reconcile` will call it with
  the app's.
- `filestest.NewMemory()`, the in-memory `Store`, and `filestest.NewClock(t)`,
  so an app's own tests and the conformance suite can use them before M2
  brings `filestest.New`.
- A file name loses carriage returns and line feeds outright (they are
  control characters), rather than turning into spaces.

### A3. What M2 adds beside the drafted names (2026-12-11, additive)

Building M2 needed these; each is additive (neozp D19) and epistemer can
overturn it:

- `(*Files).Sweep(ctx) error`, one pass of the sweeper. `Run` calls it on its
  interval; an app that runs the sweeper as a jobs task (neozp D15) calls it
  from there, and tests call it directly.
- `(*Files).Each(ctx, func(Entry) error) error` and `Entry{Key, State,
  StateAt, File}`, a read of every record in key order, for an activity page,
  an export and the tests' assertions.
- `State.String()`.
- `Compact` takes the destination, as messages' does: `(*Files).Compact(ctx,
  dst *bolt.DB) error`. The app opens an empty file as `dst`, closes both
  afterwards, moves `dst` over the old file and calls `New` again. The draft
  wrote `Compact(ctx)` and said "as messages' does"; messages' needs the
  destination, so this follows it.
- In `filestest`: `Config` (a plain struct that meets `files.Config`) and
  `DefaultConfig()`, whose `LinkSecret` is set; `NewWith(t, cfg, opts...)`
  beside `New(t, opts...)`; and `ClockOf`, `StoreOf`, `SetInUse` and
  `Held(keys...)`, which reach the clock, store and `InUse` behind a `Files`
  that `New` made. `Held()` with no keys holds nothing.
- Times in a `File` are UTC with no monotonic reading, so a `File` that `Put`
  returns equals the one `Stat` reads back.

A review of M2 found three ways a file could be lost; closing them changed
what the draft said in three places, each toward keeping files:

- `Release` no longer deletes at once. Between its `InUse` question and the
  delete, another record could commit and `Claim` the key, and the file
  would go anyway. It now only marks the file `Releasing`; the sweeper
  deletes it after `release_grace` with a second question, as it does for
  pending files, so guarantee 3 holds within the same bound as guarantee 2.
- Deleting a blob and taking its key back to `Kept` exclude each other
  (a lock per key), so a rescue never keeps a record whose blob is going.
- The `pending_ttl` bound runs from when `Put` returns, not from when the
  upload started: filling the record in refreshes its `state_at`. An upload
  that outlasts `pending_ttl` loses its record to the sweeper and `Put`
  deletes the blob and fails, rather than leaving a blob with no record.
- `max_pending_bytes` counts an upload in progress at its limit (`max_size`
  or a lower `MaxSize`) until it is filled in, so concurrent uploads can't
  pass the cap together.
- `Rebuild` under `WithoutInUse` brings files back `Kept`, since nothing
  would sweep a pending one.

### A4. What M3 adds and settles (2026-12-11, additive)

Building `Serve`, `Link` and `ServeLink` settled these; each is additive
(neozp D19) and epistemer can overturn it:

- `Inline(types...)` replaces the default list rather than adding to it, as
  ADR 0003's spike did, so a route says exactly what it shows inline.
  `files.DefaultInline()` returns a copy of the default list, so a route that
  wants images and PDF writes `Inline(append(files.DefaultInline(),
  "application/pdf")...)`. The default list is PNG, JPEG, GIF, WebP and AVIF;
  MP3, Ogg, MP4, FLAC and WAV audio; MP4, WebM and Ogg video.
- `Inline` matches by media type, so `Inline("text/plain")` lists the sniffed
  `text/plain; charset=utf-8`.
- `?download` with any value, or none, sends an attachment.
- `Serve` checks that a file is private before it checks the scope, so a
  route in another scope gets `ErrNotFound` for a private file, never
  `ErrScope`.
- A `Range` with more than one range, or another unit, is answered whole
  (`200`), as RFC 9110 allows; one range past the end is `416` with
  `Content-Range: bytes */size`. Positions are digits only (a sign is
  `416`), and one too large to hold runs to the end of the file. `If-Range` is honoured with a strong
  comparison. `Last-Modified` is the time the file was put.
- `Content-Disposition` always carries an ASCII `filename` (other characters,
  `"`, `\` and `%` become `_`), and `filename*=UTF-8''…` too when the name
  isn't plain ASCII.
- `Link.Expires` is in whole seconds, as the token carries it, rounded up so
  a link never expires before its ttl; `link_ttl`
  over an hour is cut to an hour and zero or less means 5 minutes, beside the
  config's own bounds.
- When the store has lost a file the index still lists, `Serve` returns
  `ErrNotFound`, `ServeLink` returns `ErrLink`, both log it, and neither has
  written a header the route's error page would inherit.
- The Chromium checks live in `internal/chrometest`, a module of their own so
  chromedp never becomes a dependency of files. CI runs them on Linux with
  Chrome installed; elsewhere they skip.

### A5. What M4 adds and settles (2026-12-11, additive)

Building `files/s3` and `files/wire` settled these; each is additive (neozp
D19) and epistemer can overturn it:

- **`files/wire` is a module of its own** (`github.com/epistemer/files/wire`,
  same import path). §1 put it in the root module, but it imports `files/s3`,
  and the root imports no cloud SDK; a module of its own keeps both. It is
  tagged `wire/vX.Y.Z` beside `s3/vX.Y.Z`.
- **`files.Backend`** is a string type in the root with `BackendLocal`
  (`"local"`) and `BackendS3` (`"s3"`). `wire.NewStore` refuses an unset or
  unknown backend; there is no fallback. A nil logger means `slog.Default()`.
  The local store holds its directory open, so the result is an `io.Closer`
  when the backend has something to close.
- **`s3.New` takes options**: `WithHTTPClient`, `WithLogger` and
  `WithMaxUploads(n)` (default 4).
- **Credentials:** both keys set means those keys; neither set means the
  SDK's default chain (environment, shared files, an instance role), so a
  deployment on a cloud with roles needs no keys in config; one set and not
  the other is an error at startup.
- **The multipart upload is written in `files/s3`**, not taken from the
  SDK's upload manager, which AWS has deprecated (ADR 0001 named it). A file
  that fits in one 5 MiB part is one `PutObject`; a larger one is a
  multipart upload sent part after part, so each upload holds one 5 MiB
  buffer and `WithMaxUploads` bounds the memory (20 MiB by default). A
  failed or cancelled upload is aborted, within 30 seconds even when the
  context is done; if the abort itself fails it is logged, and the guide asks
  for a bucket lifecycle rule that removes unfinished uploads. When the call
  that commits the object fails, the object may have been stored anyway, so
  `Put` deletes the key before it returns the error. A part buffer holds one
  byte past the part, so a file of exactly 5 MiB is one `PutObject`. S3 takes
  at most 10,000 parts, so a file above about 48.8 GiB is refused with
  `ErrBackend`; `max_size` should stay below that.
- **The upload bound is per `Store`**, not package-wide as ADR 0001 sketched,
  and an upload holds its place while it reads the caller's stream, so slow
  uploaders can make others wait; the guide says so.
- **A whole read sends no `Range`**, since S3 refuses `bytes=0-` on an empty
  object; a range starting at or past the end reads as nothing, as a local
  file does. The conformance suite gained an empty-file case.
- **The credential needs `s3:ListBucket`** as well as get, put and delete:
  without it AWS answers a missing key with `403`, which would read as
  `ErrBackend` rather than `ErrNotFound`, and `List` needs it anyway. The
  guide says so.
- **Metadata:** `name` (percent-encoded once), `private` (`true` or
  `false`) and `sha256` when the `Meta` carries one. `files.Put` streams, so
  it knows the SHA-256 only after the store has the object and passes none;
  the index keeps it, and `Rebuild` hashes an object whose metadata has none.
  An object with no `private` key wasn't written by `Put`: it reports private
  (A1) and no content type, so `Rebuild` sniffs it.
- **`List`** skips objects whose names aren't keys, so a bucket can hold other
  things, and keeps asking, 1,000 names at a time, until it has `limit` keys
  or the bucket ends, so only the last page is short.
- **Tests:** the conformance suite and the S3 cases (a 255-byte name, one
  `GET` per range, multipart, a reader failing mid-stream leaves no object and
  no unfinished upload, an error that comes with a part's last bytes fails
  the upload, a lost commit answer leaves nothing, exactly 5 MiB is one
  request, a bad credential is `ErrBackend` without the secret)
  run against an in-process fake S3 everywhere, and against versitygw in CI.

### A6. What M5 adds and settles (2026-12-11, additive)

- **`files.s3.bucket` and `files.s3.region` aren't `Required()` in cfgx**,
  though §7's table says so: cfgx would then demand them of an app whose
  backend is `local`, since both groups are nested whenever `files/wire` is
  used. `s3.New` refuses either missing at startup, so "a missing S3 setting
  is an error at startup" still holds, for the backend actually chosen.
- **`filesschema`'s getters** are those of §7's table. `FilesIndex() string`
  is in the table but not in `files.Config`: `files.New` takes an open index,
  and the app passes the path to `bolt.Open`. `local.dir` completes as a directory.
- **The skill is `.claude/skills/files/SKILL.md`** (a copy for agy in `.agents/`), as messages' is, and the guide is
  `docs/guide.md`: the `InUse` rule, the commit-within-`pending_ttl` bound,
  the S3 notes of A5 and the rules for an app's URL fetcher (§10).

### A7. Declared scope kinds (2026-12-16, breaking, v0.2.0)

D19's scope was an opaque string, so an app wrote `"merchant:" + id` in one
place and parsed it back in another, and a misspelled kind was a file no
`RequireScope` would ever match: a bug found in review, not at build. neozp's
rule is declarations over strings, so the kind is now declared and typed.

```go
type ScopeKind struct{ /* unexported name */ }
func DeclareScopeKind(name string) ScopeKind  // panics on a bad or repeated name
func ScopeKinds() []ScopeKind                 // every declared kind, sorted
func LookupScopeKind(name string) (ScopeKind, bool)
func (k ScopeKind) Of(id string) Scope        // refuses an empty id, and a kind not declared (A8)
func (k ScopeKind) All() Scope                // the kind as a whole; refuses a kind not declared (A8)
func (k ScopeKind) Name() string; String() string; IsZero() bool

type Scope struct{ /* the stored text (A8) */ }
func (s Scope) Kind() ScopeKind; ID() string; IsZero() bool
func (s Scope) String() string                // "kind:id", "kind", or ""
func (s Scope) MarshalText() ([]byte, error)  // no UnmarshalText
```

`WithScope`, `RequireScope`, `ServeScope`, `LinkScope` and `File.Scope` take
a `Scope`. Decided for epistemer (Claude), on his standing rule to take the
default and list it:

- **A kind name** is 1 to 64 bytes: a-z first, then a-z, 0-9, `.`, `_`, `-`.
  No `:`, so the stored text splits at its first `:`; an id may hold `:`.
- **Storage is unchanged:** the record still keeps the text, field 6, so files
  stored by v0.1 keep their scope ("merchant:4" reads back as kind merchant,
  id 4). A file read back keeps a kind this process doesn't declare; `Kind()`
  still names it.
- **The id stays a string:** what the kind's id is (a number, a UUID) is the
  app's, as before.
- **No `UnmarshalText`:** a scope from a form or URL is made with a declared
  kind's `Of`, so outside text can't name a kind the app didn't declare.
- **The zero `Scope`** is no scope, as `""` was; `RequireScope(files.Scope{})`
  matches only unscoped files.

### A8. Scopes that fail closed (2026-12-22, part of the same breaking v0.2.0)

The cross-model review of A7 found three ways a mistake at run time widened a
scope without a word: an empty id gave the kind's own scope, so two callers
whose id was missing shared files; the zero `ScopeKind`, which
`LookupScopeKind` gives for an unknown name, gave the zero `Scope`, so a file
was stored unscoped and matched as unscoped; and a scope read from a v0.1
record lost its exact text, so `"merchant:"` read back equal to the kind as a
whole and no longer matched its own file. Decided for epistemer (Claude), on
his standing rule to take the default and list it:

```go
func (k ScopeKind) Of(id string) Scope // an empty id, or a kind not declared: a refused scope
func (k ScopeKind) All() Scope         // the kind as a whole, stored as "kind"
var ErrBadScope                        // errors.files.bad_scope, Invalid
```

- **`Of` refuses an empty id and a kind this process doesn't declare:** the
  zero kind, or one an older file's `Scope.Kind()` gives. `All` refuses the
  same kinds. It doesn't panic, since an
  id comes from a request: it returns a refused `Scope`, which is never zero
  and equals no scope of a file. `Put` with one stores nothing, and `Open`,
  `Stat`, `Claim`, `Release`, `Serve` and `Link` fail, all with `ErrBadScope`,
  before they look for the file, so the answer doesn't say whether there is
  one. `ServeLink` answers `ErrLink`, as for everything else (§6.1).
  `MarshalText` of one is `ErrBadScope`, its `Kind()` is zero and its `ID()`
  empty, so it can't be read as the kind as a whole.
- **`All()` is the kind as a whole,** what `Of("")` meant: a kind with one
  scope only, such as a catalog. The stored text is the same, `"kind"`. It
  isn't a wildcard: `All()` doesn't match the files of `Of("4")`.
- **A `Scope` keeps its stored text exactly.** Any scope v0.1 stored
  (`"merchant:"`, `":x"`, `"Tenant:4"`) reads back as itself, encodes to JSON
  as itself, is zero only when it is `""`, and reaches its own file through
  `RequireScope(file.Scope)`.
- **`Put` stores only a declared kind's scope.** A scope read from a file
  whose kind this process doesn't declare, or that has an empty id, is
  `ErrBadScope` in `WithScope`; the file that has it stays readable. v0.1's
  scopes were any string: one whose part before the first `:` isn't a valid
  kind name can't be declared, so code reaches its file with no scope option
  or with the scope read from the file, and a new file needs a declared kind.
- **The zero `Scope` is unchanged:** `files.Scope{}` written out still means
  no scope, and `RequireScope(files.Scope{})` still matches only unscoped
  files. No `Of` or `All` produces it, but a `files.Scope` variable or field
  nobody set is one: it stores a file unscoped and matches unscoped files, so
  build a scope where it is used, with `Of`, instead of filling it in later.

### A9. An empty index, and a most for each uploader (proposed 2027-01-02, for epistemer to lock before the release)

Two things an app needs and couldn't ask for: whether an index holds anybody's
files, and a limit on what one uploader has waiting, beside `max_pending_files` and
`max_pending_bytes`, which are one allowance for everybody.

```go
func Empty(index *bbolt.DB) (bool, error) // no file in any state; writes nothing

func UploadedBy(s Scope) PutOption        // who puts the file: a declared kind and an id

type UploaderConfig interface {           // optional, beside Config; zero is no limit
	FilesMaxPendingFilesEach() int
	FilesMaxPendingBytesEach() int64
}
var ErrUploaderPending                    // errors.files.uploader_pending, RateLimited
```

- **`Empty` takes the index, not a `Files`.** `New` writes its buckets, and an
  app asks this of an index that may be another database's. It reads one key. A
  record that was set aside because it doesn't decode counts: somebody's blob is
  behind it.
- **An uploader is a `Scope`,** because that is the package's typed kind and id:
  a misspelled kind doesn't build, and an empty id is `ErrBadScope` and not
  nobody. It isn't the file's scope, though it is often the same one: an order's
  file belongs to the order and is put by a customer. It opens nothing, and isn't
  in `File`.
- **The count is taken in the transaction that writes the record,** as the one for
  all is. An upload in progress counts at its limit. `Claim`, `Release`, the
  sweeper and a `Put` that fails free it, as they take the file from the pending
  ones.
- **The record keeps the uploader (field 10) only while the file is pending.**
  Nothing needs it later, and who uploaded what is the app's to keep. A record
  without one, such as an older one or one that `Rebuild` made, counts against the
  limits for all alone.
- **Nothing waiting, one file goes in,** whatever the limits for one are. With
  `max_pending_bytes_each` below `max_size` every file would else be refused, and
  the uploader told of files that it doesn't have.
- **Its own error,** so that an app can tell one busy uploader (429) from a store
  that is full for everybody (503).
- **The defaults change nothing:** both settings are 0, and a `Put` without
  `UploadedBy` counts for nobody.

What was weighed: counting by `WithScope`, which needs no new option, but limits
by what a file belongs to, where many may upload to one and some files have none;
and the two getters in `Config`, which would stop every app's build that writes
its own `Config`.
