package files

import (
	"context"
	"io"
	"net/http"
	"time"
)

// Store keeps blobs under keys. Backends implement it; apps rarely call it.
// Every method refuses a key that isn't ValidKey with ErrBadKey before it
// touches storage. filestest.TestStore is the conformance suite.
type Store interface {
	// Put stores r under key, whole or not at all: a failed or cancelled
	// Put leaves nothing that Stat, OpenRange or List can see.
	Put(ctx context.Context, key string, r io.Reader, meta Meta) error
	// OpenRange reads length bytes from offset; length < 0 reads to the end.
	// ErrNotFound for a missing key.
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error)
	// Stat returns what the store kept about key. ErrNotFound for a missing key.
	Stat(ctx context.Context, key string) (Meta, error)
	// Delete removes key; a missing key is no error.
	Delete(ctx context.Context, key string) error
	// List returns up to limit stored keys greater than after, in ascending
	// order. For Reconcile and Rebuild only.
	List(ctx context.Context, after string, limit int) ([]string, error)
}

// Meta is what a store keeps beside a blob.
type Meta struct {
	ContentType, Name, SHA256 string
	Size                      int64 // -1 if unknown
	Private                   bool  // A1; a store that keeps no metadata reports true
}

// Presigner is an optional interface a Store may implement; v0.1's Serve does
// not use it (Q7), and a private file is never presigned (A1).
type Presigner interface {
	PresignGet(ctx context.Context, key string, ttl time.Duration, h http.Header) (string, error)
}

// Backend names the Store that files/wire builds from files.backend (§7).
type Backend string

// The backends files/wire knows. files.backend is required: there is no
// fallback, so an app that forgot it fails at startup.
const (
	BackendLocal Backend = "local"
	BackendS3    Backend = "s3"
)
