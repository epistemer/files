package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/epistemer/cfgx"
	"github.com/epistemer/cfgx/cfgxtest"
	bolt "go.etcd.io/bbolt"

	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
	"github.com/epistemer/files/local"
)

// M5's done-when for filesschema: a generated config satisfies files.Config,
// local.Config and the getters of s3.Config and wire.StoreConfig, named here
// so filesschema needn't build the AWS SDK.
var (
	_ files.Config = (*Serve)(nil)
	_ local.Config = (*Serve)(nil)
	_ interface {
		FilesBackend() files.Backend
		FilesIndex() string
		FilesMaxPendingFilesEach() int // files.UploaderConfig
		FilesMaxPendingBytesEach() int64
		FilesS3Endpoint() string
		FilesS3Region() string
		FilesS3Bucket() string
		FilesS3AccessKey() cfgx.Secret
		FilesS3SecretKey() cfgx.Secret
		FilesS3PathStyle() bool
	} = (*Serve)(nil)
)

func TestGenerated(t *testing.T) { cfgxtest.AssertGenerated(t) }

// Loaded with only files.backend set, the config has §7's defaults, and
// files.New accepts it.
func TestDefaults(t *testing.T) {
	s, err := LoadServe(context.Background(), cfgx.WithEnv(map[string]string{"TOY_FILES_BACKEND": "local"}))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want any }{
		"backend":                {s.FilesBackend(), files.BackendLocal},
		"max_size":               {s.FilesMaxSize(), int64(20 << 20)},
		"pending_ttl":            {s.FilesPendingTTL(), 15 * time.Minute},
		"release_grace":          {s.FilesReleaseGrace(), time.Minute},
		"max_pending_files":      {s.FilesMaxPendingFiles(), 1000},
		"max_pending_bytes":      {s.FilesMaxPendingBytes(), int64(1 << 30)},
		"max_pending_files_each": {s.FilesMaxPendingFilesEach(), 0},
		"max_pending_bytes_each": {s.FilesMaxPendingBytesEach(), int64(0)},
		"index":                  {s.FilesIndex(), "files-index.db"},
		"link_ttl":               {s.FilesLinkTTL(), 5 * time.Minute},
		"local.dir":              {s.FilesLocalDir(), "files"},
		"s3.path_style":          {s.FilesS3PathStyle(), false},
	} {
		if c.got != c.want {
			t.Errorf("%s = %v; want %v", name, c.got, c.want)
		}
	}
	if s.FilesLinkSecret().IsSet() || s.FilesLinkSecretPrevious().IsSet() || s.FilesS3AccessKey().IsSet() {
		t.Error("a secret is set by default")
	}
	db, err := bolt.Open(filepath.Join(t.TempDir(), "files.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := files.New(filestest.NewMemory(), db, s, nil, files.WithoutInUse()); err != nil {
		t.Errorf("files.New refused the defaults: %v", err)
	}
}

// files.backend is required and takes only local or s3; ranges hold.
func TestRefused(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"no backend":         {},
		"unknown backend":    {"TOY_FILES_BACKEND": "gcs"},
		"link_ttl too long":  {"TOY_FILES_BACKEND": "local", "TOY_FILES_LINK_TTL": "2h"},
		"max_size too small": {"TOY_FILES_BACKEND": "local", "TOY_FILES_MAX_SIZE": "10"},
		"pending_ttl short":  {"TOY_FILES_BACKEND": "local", "TOY_FILES_PENDING_TTL": "10s"},
	} {
		if _, err := LoadServe(context.Background(), cfgx.WithEnv(env)); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	s, err := LoadServe(context.Background(), cfgx.WithEnv(map[string]string{
		"TOY_FILES_BACKEND":       "s3",
		"TOY_FILES_S3_BUCKET":     "b",
		"TOY_FILES_S3_REGION":     "eu-west-1",
		"TOY_FILES_S3_SECRET_KEY": "very-secret-value",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.FilesBackend() != files.BackendS3 || s.FilesS3Bucket() != "b" || s.FilesS3Region() != "eu-west-1" {
		t.Errorf("s3 settings: %q %q %q", s.FilesBackend(), s.FilesS3Bucket(), s.FilesS3Region())
	}
	if strings.Contains(s.FilesS3SecretKey().String(), "very-secret") {
		t.Error("the secret shows in String")
	}
}
