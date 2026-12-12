// Package files stores the files people upload, on local disk or object
// storage, tied to the records that keep them.
//
// A file is stored pending by Put, held by Claim once the record that names
// it commits, and deleted by Release or by the sweeper once no record holds
// it. A key is 32 hex digits, never a path. The design is docs/interface.md
// (locked 2026-12-11).
// Private files are served only through signed links (Link, ServeLink).
// docs/guide.md has task-oriented examples.
package files
