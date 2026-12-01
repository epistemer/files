// Package s3spike is spike S1: three ways to talk to an S3-compatible store,
// each behind the same small interface, so the brief's Q3 can be answered with
// measurements. Throwaway code.
package s3spike

import (
	"context"
	"io"
)

// Client is the least the files Store needs from a bucket.
type Client interface {
	// Put stores size bytes from r. size is known (Meta.Size) or -1.
	Put(ctx context.Context, key, contentType, name string, r io.Reader, size int64) error
	// GetRange reads length bytes from offset (length < 0: to the end).
	GetRange(ctx context.Context, key string, offset, length int64) ([]byte, error)
	// Delete of a missing key is no error.
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) ([]string, error)
	// Meta returns the object's metadata the index can be rebuilt from.
	Meta(ctx context.Context, key string) (name, contentType string, size int64, err error)
}
