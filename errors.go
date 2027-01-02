package files

import "github.com/epistemer/errors"

// The errors of files (interface.md §9). ErrScope and ErrLink answer as not
// found, so they don't say a file exists.
var (
	ErrNotFound        = errors.Key("errors.files.not_found", "file not found", errors.NotFound)
	ErrTooLarge        = errors.Key("errors.files.too_large", "file is too large", errors.Invalid)
	ErrTypeNotAllowed  = errors.Key("errors.files.type_not_allowed", "file type is not allowed", errors.Invalid)
	ErrBadKey          = errors.Key("errors.files.bad_key", "file key is not valid", errors.Invalid)
	ErrTooManyPending  = errors.Key("errors.files.too_many_pending", "too many files are waiting to be saved", errors.Unavailable)
	ErrUploaderPending = errors.Key("errors.files.uploader_pending", "too many of your files are waiting to be saved", errors.RateLimited) // A9
	ErrReleased        = errors.Key("errors.files.released", "file was released", errors.Conflict)
	ErrScope           = errors.Key("errors.files.scope", "file belongs to another scope", errors.NotFound)
	ErrBadScope        = errors.Key("errors.files.bad_scope", "file scope needs a declared kind and an id", errors.Invalid)
	ErrNoInUse         = errors.Key("errors.files.no_in_use", "files needs InUse or WithoutInUse", errors.Internal)
	ErrAlreadyRunning  = errors.Key("errors.files.already_running", "file sweeper is already running", errors.Conflict)
	ErrBackend         = errors.Key("errors.files.backend", "file storage is unavailable", errors.Unavailable)
	ErrLink            = errors.Key("errors.files.link", "file link is not valid or has expired", errors.NotFound)
	ErrLinkSecret      = errors.Key("errors.files.link_secret", "files needs a link secret of at least 32 bytes for private files", errors.Internal)
	ErrBadSubject      = errors.Key("errors.files.bad_subject", "file link needs a subject", errors.Invalid)
)
