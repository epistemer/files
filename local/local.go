// Package local is the files Store over a local directory.
//
// Blobs are sharded as ab/cd/abcd… under the directory, which is opened with
// os.OpenRoot so that no key can reach outside it. Put writes a temp file,
// syncs it, renames it into place and syncs the shard directories. A local
// blob keeps no metadata: Stat reports its size and Private true (A1).
package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/epistemer/files"
)

// Config is what local needs from the app's settings.
type Config interface{ FilesLocalDir() string }

const (
	tmpPrefix = ".tmp-"
	fileMode  = 0o640
	dirMode   = 0o750
	// staleAfter is how old a temp file left by a crash must be before New
	// removes it: files' default pending_ttl. Reconcile uses the app's.
	staleAfter = 15 * time.Minute
)

// Store is the local directory store.
type Store struct {
	root *os.Root
}

var _ files.Store = (*Store)(nil)

// New opens (creating if needed) the directory cfg names and removes temp
// files older than 15 minutes that a crash left behind.
func New(cfg Config) (*Store, error) {
	dir := cfg.FilesLocalDir()
	if dir == "" {
		return nil, files.ErrBackend.Wrap(errString("local: no directory"))
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, files.ErrBackend.Wrap(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, files.ErrBackend.Wrap(err)
	}
	s := &Store{root: root}
	if _, err := s.RemoveTemp(time.Now().Add(-staleAfter)); err != nil {
		_ = root.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the directory.
func (s *Store) Close() error { return s.root.Close() }

func shard(key string) string { return key[0:2] + "/" + key[2:4] }

// Put stores r under key atomically.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, _ files.Meta) (err error) {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	dir := shard(key)
	if err := s.root.MkdirAll(dir, dirMode); err != nil {
		return files.ErrBackend.Wrap(err)
	}
	tmp := dir + "/" + tmpPrefix + randHex()
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return files.ErrBackend.Wrap(err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = s.root.Remove(tmp)
		}
	}()
	if _, err = io.Copy(f, ctxReader{ctx, r}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return files.ErrBackend.Wrap(err)
	}
	if err = f.Sync(); err != nil {
		return files.ErrBackend.Wrap(err)
	}
	if err = f.Close(); err != nil {
		return files.ErrBackend.Wrap(err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.root.Rename(tmp, dir+"/"+key); err != nil {
		return files.ErrBackend.Wrap(err)
	}
	// Sync the shard directories, so the rename and any new directory survive
	// a crash. Windows can't open a directory for syncing; there the rename
	// is as durable as the file system makes it.
	for _, d := range []string{dir, key[0:2], "."} {
		syncDir(s.root, d)
	}
	return nil
}

func syncDir(root *os.Root, dir string) {
	d, err := root.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// OpenRange reads length bytes of key from offset; length < 0 reads to the end.
func (s *Store) OpenRange(_ context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	if !files.ValidKey(key) {
		return nil, files.ErrBadKey
	}
	f, err := s.root.Open(shard(key) + "/" + key)
	if err != nil {
		return nil, notFoundOr(err)
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, files.ErrBackend.Wrap(err)
		}
	}
	if length < 0 {
		return f, nil
	}
	return limited{io.LimitReader(f, length), f}, nil
}

// Stat returns the blob's size. A local blob keeps no other metadata, so
// Private is true (A1: an unknown flag fails closed).
func (s *Store) Stat(_ context.Context, key string) (files.Meta, error) {
	if !files.ValidKey(key) {
		return files.Meta{}, files.ErrBadKey
	}
	fi, err := s.root.Stat(shard(key) + "/" + key)
	if err != nil {
		return files.Meta{}, notFoundOr(err)
	}
	return files.Meta{Size: fi.Size(), Private: true}, nil
}

// Delete removes key; a missing key is no error.
func (s *Store) Delete(_ context.Context, key string) error {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	if err := s.root.Remove(shard(key) + "/" + key); err != nil && !os.IsNotExist(err) {
		return files.ErrBackend.Wrap(err)
	}
	return nil
}

// List returns up to limit keys greater than after, ascending. The shards
// sort as their keys do, so a walk in name order is key order.
func (s *Store) List(ctx context.Context, after string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	var out []string
	tops, err := s.dirNames(".")
	if err != nil {
		return nil, err
	}
	for _, a := range tops {
		if len(a) != 2 || (after != "" && a < after[:min(2, len(after))]) {
			continue
		}
		subs, err := s.dirNames(a)
		if err != nil {
			return nil, err
		}
		for _, b := range subs {
			if len(b) != 2 || (len(after) >= 4 && a+b < after[:4]) {
				continue
			}
			names, err := s.dirNames(a + "/" + b)
			if err != nil {
				return nil, err
			}
			for _, k := range names {
				if !files.ValidKey(k) || k[:4] != a+b || k <= after {
					continue
				}
				out = append(out, k)
				if len(out) == limit {
					return out, nil
				}
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// RemoveTemp removes temp files that a crashed Put left, last modified
// before before, and returns how many it removed. New calls it; Reconcile
// calls it with the app's pending_ttl.
func (s *Store) RemoveTemp(before time.Time) (int, error) {
	n := 0
	err := fs.WalkDir(s.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasPrefix(d.Name(), tmpPrefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.ModTime().Before(before) {
			return nil
		}
		if err := s.root.Remove(p); err == nil {
			n++
		}
		return nil
	})
	if err != nil {
		return n, files.ErrBackend.Wrap(err)
	}
	return n, nil
}

func (s *Store) dirNames(dir string) ([]string, error) {
	d, err := s.root.Open(path.Clean(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, files.ErrBackend.Wrap(err)
	}
	defer d.Close()
	ents, err := d.ReadDir(-1)
	if err != nil {
		return nil, files.ErrBackend.Wrap(err)
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names, nil
}

func notFoundOr(err error) error {
	if os.IsNotExist(err) {
		return files.ErrNotFound
	}
	return files.ErrBackend.Wrap(err)
}

func randHex() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type errString string

func (e errString) Error() string { return string(e) }

type limited struct {
	io.Reader
	io.Closer
}

// ctxReader stops a copy when ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
