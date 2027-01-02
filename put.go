package files

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"mime/multipart"
	"strings"

	"github.com/gabriel-vasile/mimetype"
	bolt "go.etcd.io/bbolt"
)

// sniffLen is how much of the stream the content type is sniffed from (Q4).
const sniffLen = 3072

// PutOption configures one Put.
type PutOption func(*putOptions)

type putOptions struct {
	accept   []string
	maxSize  int64
	scope    Scope
	uploader Scope
	private  *bool
}

// Accept limits the content types Put takes. "image/*" matches raster images
// only; list image/svg+xml by name.
func Accept(types ...string) PutOption {
	return func(o *putOptions) { o.accept = append(o.accept, types...) }
}

// MaxSize lowers max_size for this Put; a larger value is cut to max_size.
func MaxSize(n int64) PutOption { return func(o *putOptions) { o.maxSize = n } }

// WithScope stores the file under scope s, made with a declared kind's Of or
// All (D19, A7). Put refuses any other scope with ErrBadScope and stores
// nothing: one Of or All refused, or one read from a file whose kind this
// process doesn't declare.
func WithScope(s Scope) PutOption { return func(o *putOptions) { o.scope = s } }

// UploadedBy says who puts the file, so that it counts against what one uploader
// may have waiting to be claimed (UploaderConfig, A9). Who that is is a declared
// kind and an id, as a scope is, and often the same one, but it opens nothing:
// only WithScope does. Put refuses what WithScope refuses, with ErrBadScope; the
// zero Scope is nobody, whose files count against the limits for all alone. The
// index forgets it once the file isn't pending.
//
//	f.Put(ctx, name, r, files.WithScope(Orders.Of(order)), files.UploadedBy(Customers.Of(customer)))
func UploadedBy(s Scope) PutOption { return func(o *putOptions) { o.uploader = s } }

// Private makes the file served only by ServeLink (A1).
func Private() PutOption { t := true; return func(o *putOptions) { o.private = &t } }

// Public makes the file served by Serve, in a Files made WithPrivateDefault (A1).
func Public() PutOption { f := false; return func(o *putOptions) { o.private = &f } }

// Put stores r under a new key and leaves it pending: record first, then
// blob, then the record filled in. A file over the size limit or of a type
// outside Accept is refused and nothing is kept.
func (f *Files) Put(ctx context.Context, name string, r io.Reader, opts ...PutOption) (File, error) {
	var o putOptions
	for _, fn := range opts {
		fn(&o)
	}
	if !o.scope.storable() || !o.uploader.storable() {
		return File{}, ErrBadScope
	}
	private := f.privateDefault
	if o.private != nil {
		private = *o.private
	}
	if private {
		if _, _, err := f.linkSecrets(); err != nil {
			return File{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	limit := f.cfg.FilesMaxSize()
	if o.maxSize > 0 && o.maxSize < limit {
		limit = o.maxSize
	}

	// Sniff before anything is written, so a refused type costs no record.
	br := bufio.NewReaderSize(r, sniffLen)
	prefix, err := br.Peek(sniffLen)
	if err != nil && err != io.EOF && !errors.Is(err, bufio.ErrBufferFull) {
		return File{}, ErrBackend.Wrap(err)
	}
	ctype := mimetype.Detect(prefix).String()
	if !accepted(ctype, o.accept) {
		return File{}, ErrTypeNotAllowed
	}
	if int64(len(prefix)) > limit {
		return File{}, ErrTooLarge
	}

	key := newKey()
	now := f.now()
	// Until it is filled in, a record's Size is what the upload may still
	// grow to, so uploads in progress count fully against max_pending_bytes.
	rec := record{State: Pending, StateAt: now, Created: now, Scope: o.scope.text, Private: private,
		Name: cleanName(name, ctype), ContentType: ctype, Size: limit, Uploader: o.uploader.text}
	if err := f.write(func(files, pending *bolt.Bucket) error {
		// By a cursor, which sees what the other uploads of this batch wrote;
		// pending.Stats counts only what is on disk.
		var n, own int
		var bytes, ownBytes int64 // own: of this uploader
		c := pending.Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			n++
			if v := files.Get(k); v != nil {
				if pr, err := unmarshal(v); err == nil {
					bytes += pr.Size
					if rec.Uploader != "" && pr.Uploader == rec.Uploader {
						own++
						ownBytes += pr.Size
					}
				}
			}
		}
		// One that has nothing waiting may put a file whatever its limits are:
		// one below max_size would else refuse every file, and say that the
		// uploader has too many.
		if own > 0 {
			if most, mostBytes := f.each(); most > 0 && own >= most || mostBytes > 0 && ownBytes+limit > mostBytes {
				return ErrUploaderPending
			}
		}
		if n >= f.cfg.FilesMaxPendingFiles() || bytes+limit > f.cfg.FilesMaxPendingBytes() {
			return ErrTooManyPending
		}
		return setState(files, pending, key, rec, Pending, now)
	}); err != nil {
		if err == ErrTooManyPending || err == ErrUploaderPending {
			return File{}, err
		}
		return File{}, ErrBackend.Wrap(err)
	}
	f.record(key, Pending, "put")

	h := sha256.New()
	cr := &capReader{r: br, limit: limit, h: h}
	meta := Meta{Name: rec.Name, ContentType: ctype, Size: -1, Private: private}
	if err := f.store.Put(ctx, key, cr, meta); err != nil {
		f.forget(key) // the store kept nothing; neither does the index
		switch {
		case cr.over:
			return File{}, ErrTooLarge
		case ctx.Err() != nil:
			return File{}, ctx.Err()
		case errors.Is(err, ErrBackend):
			return File{}, err
		}
		return File{}, ErrBackend.Wrap(err)
	}
	rec.Size, rec.SHA256 = cr.n, hex.EncodeToString(h.Sum(nil))
	filled := false
	if err := f.write(func(files, pending *bolt.Bucket) error {
		filled = false
		v := files.Get([]byte(key))
		if v == nil {
			return nil
		}
		cur, err := unmarshal(v)
		if err != nil {
			return err
		}
		if cur.State != Pending {
			return nil // swept while it uploaded; the sweeper removes the record
		}
		filled = true
		// The pending_ttl bound (guarantee 2) runs from here, when Put returns.
		rec.StateAt = f.now()
		cur.Size, cur.SHA256, cur.StateAt = rec.Size, rec.SHA256, rec.StateAt
		return files.Put([]byte(key), cur.marshal())
	}); err != nil {
		// The blob and a pending record stay; the sweeper settles them.
		return File{}, ErrBackend.Wrap(err)
	}
	if !filled {
		// The upload outlasted pending_ttl and the sweeper took its record:
		// nothing may hold this key, so its blob goes too.
		if err := f.store.Delete(context.WithoutCancel(ctx), key); err != nil {
			f.log.Error("files: a blob outlived its record; Reconcile removes it", "key", key, "error", err)
		}
		return File{}, ErrBackend.Wrap(errString("files: the upload took longer than pending_ttl"))
	}
	return rec.file(key), nil
}

// each gives what one uploader may have waiting; zero is no most.
func (f *Files) each() (number int, bytes int64) {
	if c, ok := f.cfg.(UploaderConfig); ok {
		return c.FilesMaxPendingFilesEach(), c.FilesMaxPendingBytesEach()
	}
	return 0, 0
}

// PutHeader is Put for a multipart file. It reads the stream and trusts
// neither h.Size nor h.Header.
func (f *Files) PutHeader(ctx context.Context, h *multipart.FileHeader, opts ...PutOption) (File, error) {
	r, err := h.Open()
	if err != nil {
		return File{}, ErrBackend.Wrap(err)
	}
	defer r.Close()
	return f.Put(ctx, h.Filename, r, opts...)
}

// forget deletes a pending record whose blob was never stored.
func (f *Files) forget(key string) {
	_ = f.write(func(files, pending *bolt.Bucket) error {
		_ = pending.Delete([]byte(key))
		return files.Delete([]byte(key))
	})
}

// accepted reports whether ctype is in list; an empty list takes anything.
// "image/*" matches raster images only, never SVG.
func accepted(ctype string, list []string) bool {
	if len(list) == 0 {
		return true
	}
	base, _, _ := strings.Cut(ctype, ";")
	for _, a := range list {
		switch {
		case a == base:
			return true
		case strings.HasSuffix(a, "/*"):
			if strings.HasPrefix(base, strings.TrimSuffix(a, "*")) && base != "image/svg+xml" {
				return true
			}
		}
	}
	return false
}

// capReader counts and hashes the stream and fails past the limit.
type capReader struct {
	r     io.Reader
	limit int64
	n     int64
	h     hash.Hash
	over  bool
}

func (c *capReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		c.over = true
		return 0, ErrTooLarge
	}
	c.h.Write(p[:n])
	return n, err
}
