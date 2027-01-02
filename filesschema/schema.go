// Package filesschema declares files' settings for a cfgx app, so every app
// declares them the same way (interface.md §7):
//
//	var Files = filesschema.Group(filesschema.Local(), filesschema.S3())
//	var Serve = dsl.Command("Serve").Uses(Files /* , … */)
//
// The generated settings then satisfy files.Config, local.Config, s3.Config
// and wire.StoreConfig. An app that keeps files only on disk may leave
// S3() out, and one that keeps them only in a bucket may leave Local() out;
// wire.StoreConfig needs both, so an app that builds its store with
// files/wire nests both, and only the chosen backend's settings are read.
//
// The group is pinned with GoName("Files") and the S3 group with
// GoName("S3"), so the getter names (FilesS3Bucket, FilesLinkTTL) don't
// depend on the app's Initialisms.
//
// Ranges a single key can state are checked when cfgx loads. The link
// secret's length is checked by files at each read (A1), and the chosen
// backend's required settings by files/wire, since a required key in a
// group the app doesn't use would stop it from starting.
package filesschema

import (
	"time"

	"github.com/epistemer/cfgx/dsl"
	"github.com/epistemer/files"
)

const (
	kib = 1 << 10
	mib = 1 << 20
	gib = 1 << 30
)

// Group returns the cfgx group files: its keys, defaults and ranges.
// members are nested in it, such as Local() and S3().
func Group(members ...dsl.Member) *dsl.GroupDef {
	keys := []dsl.Member{
		dsl.Enum("backend", "Where files are kept: local (a directory) or s3 (a bucket)",
			files.BackendLocal, files.BackendS3).Required(),
		dsl.ByteSize("max_size", "Largest file a Put accepts").Default(20 * mib).Min(kib),
		dsl.Duration("pending_ttl", "How long a put file may wait to be claimed before the sweeper removes it").Default(15 * time.Minute).Min(time.Minute).GoName("PendingTTL"),
		dsl.Duration("release_grace", "How long a released file is kept before it is deleted").Default(time.Minute).Min(time.Second),
		dsl.Int("max_pending_files", "Most files waiting to be claimed at once").Default(1000).Min(1),
		dsl.ByteSize("max_pending_bytes", "Most bytes waiting to be claimed at once").Default(gib).Min(mib),
		dsl.Int("max_pending_files_each", "Most files of one uploader waiting to be claimed at once, where the app says who uploads; 0 for no limit but the one for all").Default(0).Min(0),
		dsl.ByteSize("max_pending_bytes_each", "Most bytes of one uploader waiting to be claimed at once, where the app says who uploads; 0 for no limit but the one for all. One file is always let in").Default(0).Min(0),
		dsl.Path("index", "The index file (bbolt)").Default("files-index.db"),
		dsl.Duration("link_ttl", "Lifetime of a link to a private file").Default(5*time.Minute).Range(10*time.Second, time.Hour).GoName("LinkTTL"),
		dsl.Secret("link_secret", "Key that signs links to private files, at least 32 bytes; private files need it"),
		dsl.Secret("link_secret_previous", "Previous link key, while rotating; links signed with it still open"),
	}
	return dsl.Group("files", "Stored files", append(keys, members...)...).GoName("Files")
}

// Local returns the group local, the directory files/local keeps files in.
func Local() *dsl.GroupDef {
	return dsl.Group("local", "Files kept in a local directory",
		dsl.Path("dir", "Directory the files are kept in").Default("files").Complete(dsl.Dirs()),
	)
}

// S3 returns the group s3, the bucket files/s3 keeps files in. bucket and
// region are required by files/s3 when files.backend is s3; with neither
// key set, the SDK's default credential chain is used (A5).
func S3() *dsl.GroupDef {
	return dsl.Group("s3", "Files kept in an S3-compatible bucket",
		dsl.String("endpoint", "Endpoint URL; empty for AWS itself"),
		dsl.String("bucket", "Bucket the files are kept in"),
		dsl.String("region", "Bucket's region"),
		dsl.Secret("access_key", "Access key ID; with secret_key, or neither for the default credential chain"),
		dsl.Secret("secret_key", "Secret access key"),
		dsl.Bool("path_style", "Address the bucket in the path, as most S3-compatible services want"),
	).GoName("S3")
}
