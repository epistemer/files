// Package filestest holds what a test of files or of an app that uses it
// needs: an in-memory Store, a test clock and the Store conformance suite.
// files.New's in-memory variant and the Assert helpers come with M2.
package filestest

import (
	"bytes"
	"context"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/epistemer/files"
)

// Memory is an in-memory Store. It keeps metadata, as S3 does.
type Memory struct {
	mu    sync.Mutex
	blobs map[string]blob
}

type blob struct {
	data []byte
	meta files.Meta
}

var _ files.Store = (*Memory)(nil)

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{blobs: map[string]blob{}} }

// Put stores r under key, whole or not at all.
func (m *Memory) Put(ctx context.Context, key string, r io.Reader, meta files.Meta) error {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return files.ErrBackend.Wrap(err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	meta.Size = int64(len(data))
	m.mu.Lock()
	m.blobs[key] = blob{data: data, meta: meta}
	m.mu.Unlock()
	return nil
}

// OpenRange reads length bytes from offset; length < 0 reads to the end.
func (m *Memory) OpenRange(_ context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	if !files.ValidKey(key) {
		return nil, files.ErrBadKey
	}
	m.mu.Lock()
	b, ok := m.blobs[key]
	m.mu.Unlock()
	if !ok {
		return nil, files.ErrNotFound
	}
	data := b.data[min(max(offset, 0), int64(len(b.data))):]
	if length >= 0 && length < int64(len(data)) {
		data = data[:length]
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// Stat returns the kept metadata.
func (m *Memory) Stat(_ context.Context, key string) (files.Meta, error) {
	if !files.ValidKey(key) {
		return files.Meta{}, files.ErrBadKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.blobs[key]
	if !ok {
		return files.Meta{}, files.ErrNotFound
	}
	return b.meta, nil
}

// Delete removes key; a missing key is no error.
func (m *Memory) Delete(_ context.Context, key string) error {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	m.mu.Lock()
	delete(m.blobs, key)
	m.mu.Unlock()
	return nil
}

// List returns up to limit keys greater than after, ascending.
func (m *Memory) List(_ context.Context, after string, limit int) ([]string, error) {
	m.mu.Lock()
	keys := make([]string, 0, len(m.blobs))
	for k := range m.blobs {
		if k > after {
			keys = append(keys, k)
		}
	}
	m.mu.Unlock()
	slices.Sort(keys)
	if limit < len(keys) {
		keys = keys[:max(limit, 0)]
	}
	return keys, nil
}

// Clock is a test clock: it stands still until Advance moves it.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

var _ files.Clock = (*Clock)(nil)

// NewClock returns a clock set to t.
func NewClock(t time.Time) *Clock { return &Clock{now: t} }

// Now returns the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock on by d.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// Keys returns every stored key, sorted.
func (m *Memory) Keys() []string {
	keys, _ := m.List(context.Background(), "", int(^uint(0)>>1))
	return keys
}
