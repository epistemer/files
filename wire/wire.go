// Package wire builds files' Store from files.backend (interface.md §7). It
// is a module of its own because it imports files/s3, and the root module
// imports no cloud SDK (A5).
package wire

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/epistemer/files"
	"github.com/epistemer/files/local"
	"github.com/epistemer/files/s3"
)

// StoreConfig is what NewStore reads.
type StoreConfig interface {
	FilesBackend() files.Backend // BackendLocal | BackendS3, required, no fallback
	local.Config
	s3.Config
}

// NewStore builds the Store files.backend names. An unset or unknown backend
// is an error, as is a missing setting of the chosen backend; there is no
// fallback. The local Store holds its directory open: the result implements
// io.Closer when the backend has something to close.
func NewStore(ctx context.Context, cfg StoreConfig, logger *slog.Logger) (files.Store, error) {
	if logger == nil {
		logger = slog.Default()
	}
	switch b := cfg.FilesBackend(); b {
	case files.BackendLocal:
		s, err := local.New(cfg)
		if err != nil {
			return nil, err
		}
		logger.InfoContext(ctx, "files: store opened", "backend", string(b))
		return s, nil
	case files.BackendS3:
		s, err := s3.New(ctx, cfg, s3.WithLogger(logger))
		if err != nil {
			return nil, err
		}
		logger.InfoContext(ctx, "files: store opened", "backend", string(b))
		return s, nil
	case "":
		return nil, errors.New("files/wire: files.backend is required (local or s3)")
	default:
		return nil, fmt.Errorf("files/wire: files.backend %q is not local or s3", string(b))
	}
}
