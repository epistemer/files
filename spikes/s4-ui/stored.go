// Package stored is spike S4: the StoredOf adapter, from a files record to ui's
// forms/files.Stored, as brief §9 sketches it. Throwaway.
package stored

import (
	"mime"
	"strings"

	"github.com/epistemer/ui/forms/files"
)

// File is the part of files' record the adapter reads.
type File struct {
	Key, Name, Type string
}

// Link is where a stored file opens: the app's Serve route for the key.
type Link func(key string) string

type href string

func (h href) URL() string { return string(h) }

// StoredOf adapts a record. Image is true for a raster image only: SVG can
// carry script, so it is never shown as a thumbnail (an <img> doesn't run it,
// but the brief's rule is one answer for "is this an image").
func StoredOf(f File, link Link) files.Stored {
	mt, _, _ := mime.ParseMediaType(f.Type)
	return files.Stored{Key: f.Key, Name: f.Name, Href: href(link(f.Key)),
		Image: strings.HasPrefix(mt, "image/") && mt != "image/svg+xml"}
}
