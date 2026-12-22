package files

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// File is a stored file.
type File struct {
	Key         string // 32 hex digits, generated; opaque
	Name        string // cleaned: valid UTF-8, NFC, no path, control or bidi characters, at most 255 bytes
	ContentType string // sniffed from the bytes
	Size        int64
	SHA256      string // hex, over the stored bytes
	Scope       Scope  // a declared kind and an id; zero if none (D19)
	Private     bool   // A1: served only by ServeLink
	Created     time.Time
}

// GetKey returns the file's key: one of the getters ui's StoredOf reads.
func (f File) GetKey() string { return f.Key }

// GetName returns the file's cleaned name.
func (f File) GetName() string { return f.Name }

// GetContentType returns the sniffed content type.
func (f File) GetContentType() string { return f.ContentType }

// GetSize returns the size in bytes.
func (f File) GetSize() int64 { return f.Size }

// KeyLen is the length of a key: 32 lowercase hex digits (128 random bits).
const KeyLen = 32

// ValidKey reports whether k is a generated key. Every Store calls it first.
func ValidKey(k string) bool {
	if len(k) != KeyLen {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// newKey returns a fresh random key.
func newKey() string {
	var b [KeyLen / 2]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails (Go 1.24)
	return hex.EncodeToString(b[:])
}

// Clock tells the time; WithClock replaces it in tests.
type Clock interface{ Now() time.Time }
