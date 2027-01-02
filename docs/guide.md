# Using files

Task-oriented examples for **files v0.1.0**, with `s3/v0.1.0`, `wire/v0.1.0`
and `filesschema/v0.1.0`. [interface.md](interface.md) is the contract (locked
2026-12-11, with amendments A1–A6 in §12); this guide is how to use it.

## 1. Wiring an app

Declare the settings with `filesschema`, open the index, build the store with
`files/wire`, and make one `Files` for the process (files runs in one process:
neozp D3).

```go
// schema/schema.go
var Files = filesschema.Group(filesschema.Local(), filesschema.S3())
var Serve = dsl.Command("Serve").Uses(Files /* , … */)
```

```go
// main.go
store, err := wire.NewStore(ctx, cfg, logger) // files.backend: local or s3, required
if err != nil {
	return err
}
if c, ok := store.(io.Closer); ok {
	defer c.Close()
}
index, err := bolt.Open(cfg.FilesIndex(), 0o600, &bolt.Options{Timeout: time.Second})
if err != nil {
	return err
}
defer index.Close()

fs, err := files.New(store, index, cfg, app.FilesInUse,
	files.WithLogger(logger), files.WithPrivateDefault())
if err != nil {
	return err
}
go func() { _ = fs.Run(ctx) }() // the sweeper; or a jobs Every task calling fs.Sweep
```

`WithPrivateDefault()` is for an app that holds any private file: a `Put`
without `Public()` is then private, so a forgotten option hides a file rather
than showing it (§4 of this guide).

The index is the file to back up. A `local` store keeps only the bytes, so
after losing the index `Rebuild` brings back keys and sizes but not names, and
every file comes back private.

## 2. `InUse`: the one function files can't write for you

files never guesses whether a file is used: it asks the app. `InUse` gets a
batch of keys and answers which of them **any** committed record still holds.

```go
func (a *App) FilesInUse(ctx context.Context, keys []string) (map[string]bool, error) {
	held := map[string]bool{}
	for _, q := range []string{
		`SELECT avatar_key FROM users WHERE avatar_key = ANY($1)`,
		`SELECT file_key FROM order_documents WHERE file_key = ANY($1)`,
		`SELECT image_key FROM products WHERE image_key = ANY($1)`,
	} {
		rows, err := a.db.Query(ctx, q, keys)
		if err != nil {
			return nil, err // the sweeper leaves the files alone and tries again
		}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				rows.Close()
				return nil, err
			}
			held[k] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return held, nil
}
```

**The rule:** `InUse` must look at every column that can hold a file key. A
column it forgets makes live files look unused, and `Reconcile` (or a late
sweep) deletes them. When you add a column that holds a key, add it here in
the same change. A test catches a forgotten column by leaving out `Claim`:
put the file, save the record, then call `filestest.AssertSettled` with your
`InUse` (it sweeps past both TTLs) and `filestest.AssertStored` on the key. If
`InUse` missed the column, the sweeper deleted the file and `AssertStored`
fails (§7).

An error from `InUse` deletes nothing: the files wait for the next pass.

## 3. Saving a record with its files

The order is always: put the file (it is pending), commit the record that
holds its key, then claim it.

```go
stored, err := fs.PutHeader(ctx, header, files.Accept("image/*"), files.Public())
if err != nil {
	return err // ErrTooLarge, ErrTypeNotAllowed, ErrTooManyPending, ErrUploaderPending
}
if err := db.SaveAvatar(ctx, userID, stored.Key); err != nil {
	return err // the file stays pending; the sweeper deletes it after pending_ttl and release_grace
}
_ = fs.Claim(ctx, []string{stored.Key}) // best effort: the sweeper repeats it
```

To replace or drop a file, commit the record without the old key, then
release it:

```go
if err := db.SaveAvatar(ctx, userID, stored.Key); err != nil {
	return err
}
_ = fs.Release(ctx, []string{oldKey}) // asks InUse; deletes after release_grace
```

A forgotten `Claim` loses nothing: the sweeper asks `InUse`, is told yes,
keeps the file and logs a warning. A forgotten `Release` leaves an orphan
that `Reconcile` finds.

**The bound:** commit the record within `pending_ttl` (15 minutes by default)
of `Put` returning. A record that commits later than `pending_ttl` plus
`release_grace` loses its file, and `Claim` answers `ErrNotFound` so the app
learns it was late (ADR 0002). A form that stays open for long should `Put`
when it is sent, not when the file is picked, or the app raises
`files.pending_ttl`.

`Put` reads the size from the stream, not the header, and sniffs the type from
the bytes. `Accept("image/*")` matches raster images only; list
`image/svg+xml` by name if you really want SVG. A name is cleaned (NFC, no
path, no control or bidi characters, at most 255 bytes); an empty one becomes
`file.png` from the type.

**One uploader and the others.** Files that are put and never saved wait for
`pending_ttl`, and `files.max_pending_files` and `files.max_pending_bytes` bound
all of them together. So that one person can't use that up, say who uploads, and
set a limit for one:

```go
stored, err := fs.PutHeader(ctx, header, files.UploadedBy(Customers.Of(customerID)))
```

`files.max_pending_files_each` and `files.max_pending_bytes_each` are 0 by default,
which is no limit. Keep the bytes at `files.max_size` or more: an upload counts at
its greatest size until it is stored, so under a smaller limit an uploader gets one
file in at a time. Over them `Put` answers `ErrUploaderPending`. For somebody who
isn't signed in, a kind of its own and the address they come from will do. An app
with a hand-written `Config` adds `UploaderConfig`'s two getters.

**An index from elsewhere.** `files.Empty(index)` says whether it holds any file,
before `files.New` writes to it: for an app that checks, after a restore, that its
index and its database belong together.

## 4. Showing a file: `Serve` and private links

A public file (an avatar, a product image) is served by an ordinary route:

```go
// GET /files/{key}
func (h *Files) Get(w http.ResponseWriter, r *http.Request) error {
	return h.files.Serve(w, r, r.PathValue("key"))
}
```

`Serve` authorises nobody: put the route behind the app's own guard if the
files aren't for everyone. It sends `attachment` unless the type is on the
route's inline list (raster images, audio and video by default; the default
list never holds SVG, HTML or PDF), `nosniff`, a sandbox CSP and a strong
`ETag`. It answers `HEAD` and conditional requests from the index, and sends
one range to the store as exactly that range.

To show PDFs inline on one route, list them, and prefer a cookie-less asset
domain for PDFs people upload:

```go
return h.files.Serve(w, r, key, files.Inline(append(files.DefaultInline(), "application/pdf")...))
```

A **private** file (a contract, an invoice, an order's document) is never
served by `Serve`. The app checks who may open it, records the opening in
its own transaction, makes a link for that person and redirects:

```go
// GET /orders/{id}/files/{key}
var l files.Link
err := h.db.InTx(ctx, func(tx pgx.Tx) error {
	if err := h.orders.OpenDocument(ctx, tx, actor, id, key); err != nil {
		return err // checks the role and that the key belongs to the order; audits
	}
	var err error
	l, err = h.files.Link(ctx, key, "staff:"+actor.ID)
	return err
})
if err != nil {
	return err
}
w.Header().Set("Cache-Control", "no-store")
http.Redirect(w, r, "/files/l/"+l.Token, http.StatusSeeOther)
```

```go
// GET /files/l/{token}, behind the session guard
return h.files.ServeLink(w, r, r.PathValue("token"), "staff:"+session.Actor(r).ID)
```

- The subject is the app's own name for who opens the link. A link made for
  `staff:12` fails for anyone else. Every failure of the link or its file is
  `ErrLink`, answered as not found; an unset secret is `ErrLinkSecret` and a
  store failure `ErrBackend`.
- A link lives `files.link_ttl` (5 minutes by default, an hour at most), or
  less with `ValidFor`. It can't be withdrawn one at a time.
- Keep the token out of the access log: log the link route's path without it.
- Private files need `files.link_secret` (at least 32 bytes). To rotate it,
  move the old one to `link_secret_previous`, set a new one, and drop the
  previous one after `link_ttl`.

## 5. Choosing and running the S3 backend

```toml
[files]
backend = "s3"

[files.s3]
endpoint = "https://s3.eu-central-1.example.com" # empty for AWS itself
bucket = "app-files"
region = "eu-central-1"
path_style = true # most S3-compatible services want it
# access_key and secret_key: both, or neither for the SDK's default chain
```

- **Permissions.** The credential needs get, put, delete and list on the
  bucket (`s3:GetObject`, `s3:PutObject`, `s3:DeleteObject`,
  `s3:ListBucket`, and `s3:AbortMultipartUpload`). Without `ListBucket`, AWS
  answers a missing key with `403`, which files reads as a store failure
  rather than "not found".
- **A lifecycle rule** that removes unfinished multipart uploads after a day.
  files aborts a failed upload itself, but an abort can fail too.
- **Size.** files sends 5 MiB parts and S3 takes at most 10,000 parts in one
  upload, so keep `files.max_size` below about 48 GiB.
- **Memory.** Each upload holds one 5 MiB buffer, and `s3.WithMaxUploads`
  (default 4) bounds the uploads in flight. An upload holds its place while it
  reads the client's stream, so behind a slow network raise it.
- **The bucket may be shared:** objects whose names aren't file keys are
  skipped. Keys are opaque; don't rely on prefixes.
- A missing bucket or region is an error at startup; a bad credential fails at
  the first use with `ErrBackend`, whose message names no key.
- files' S3 store is tested against versitygw in CI. For another provider,
  run the conformance suite once against it (§7).

## 6. Maintenance

- **`Run`** is the sweeper. Without `InUse` (`WithoutInUse()`, logged at start)
  it never deletes a pending file; it only finishes releases.
- **`Reconcile`** (a command the app runs when it chooses, never on its own) lists the store and finds
  orphans: blobs with no record, and kept files no record holds (a record
  deleted before `Release` ran). It trusts `InUse` completely.
- **`Rebuild`** (a command) is for a lost index: it lists the store, reads each
  object and asks `InUse`; held keys come back kept. Files whose store kept no
  private flag come back private; put public images again.
- **`Compact`** copies the index to a fresh file to reclaim space.

## 7. Tests

```go
func TestSaveAvatar(t *testing.T) {
	fs := filestest.New(t) // in-memory store, an index in t.TempDir(), a test clock
	app := newApp(t, fs)
	key := app.saveAvatarWithoutClaim(t, "me.png", png)
	filestest.AssertSettled(t, fs, app.FilesInUse) // sweeps past pending_ttl and release_grace
	filestest.AssertStored(t, fs, key)             // fails if InUse missed the column
	filestest.AssertNoOrphans(t, fs)
}
```

A new `Store` runs the conformance suite:

```go
func TestConformance(t *testing.T) {
	filestest.TestStore(t, func(t *testing.T) files.Store { return newStore(t) })
}
```

## 8. Fetching a file from a URL

files has no fetcher in v0.1 (Q6): fetching a URL a user typed is a
server-side request forgery risk, and a host allowlist isn't enough. An app's
own fetcher follows these rules; ADR 0003 explains them and
`spikes/s3-serve/serve.go`'s `FetchClient` is working code:

- Check the address in `net.Dialer.Control`, **after** resolution: refuse
  loopback, link-local, private and metadata addresses (`169.254.169.254`,
  `fd00:ec2::254`). Checking the host name before resolving misses DNS
  rebinding.
- Take only `http` and `https`, on the first address and on every redirect.
- Check every redirect hop in `CheckRedirect` the same way, and cap the hops.
- Use no proxy (`Proxy: nil` on the transport): through a proxy the dialer
  sees only the proxy's address.
- Send no credentials, cookies or the app's own headers.
- Cap the time (`http.Client.Timeout`) and the bytes (`io.LimitReader`, or
  just `Put` with `MaxSize`, which reads the stream).
- Then `Put` the body like any upload: the type is sniffed from the bytes, so
  the remote `Content-Type` doesn't matter.
