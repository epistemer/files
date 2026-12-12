package wire

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
	"github.com/epistemer/files/local"
	"github.com/epistemer/files/s3"
)

type cfg struct {
	backend files.Backend
	dir     string
	bucket  string
	region  string
}

func (c cfg) FilesBackend() files.Backend   { return c.backend }
func (c cfg) FilesLocalDir() string         { return c.dir }
func (c cfg) FilesS3Endpoint() string       { return "http://127.0.0.1:1" }
func (c cfg) FilesS3Region() string         { return c.region }
func (c cfg) FilesS3Bucket() string         { return c.bucket }
func (c cfg) FilesS3AccessKey() cfgx.Secret { return cfgx.NewSecret("a") }
func (c cfg) FilesS3SecretKey() cfgx.Secret { return cfgx.NewSecret("b") }
func (c cfg) FilesS3PathStyle() bool        { return true }

func TestNewStore(t *testing.T) {
	ctx := context.Background()
	s, err := NewStore(ctx, cfg{backend: files.BackendLocal, dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*local.Store); !ok {
		t.Errorf("local: got %T", s)
	}
	if c, ok := s.(io.Closer); !ok {
		t.Error("the local store is no io.Closer")
	} else {
		_ = c.Close()
	}
	s, err = NewStore(ctx, cfg{backend: files.BackendS3, bucket: "b", region: "us-east-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*s3.Store); !ok {
		t.Errorf("s3: got %T", s)
	}
	for name, c := range map[string]cfg{
		"no backend":      {dir: t.TempDir()},
		"unknown backend": {backend: "gcs"},
		"s3, no bucket":   {backend: files.BackendS3, region: "us-east-1"},
		"local, no dir":   {backend: files.BackendLocal},
	} {
		if _, err := NewStore(ctx, c, nil); err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "fallback") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
