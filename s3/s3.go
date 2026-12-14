// Package s3 is files' Store over an S3-compatible bucket, through the AWS
// SDK for Go v2 (ADR 0001). It is a module of its own so an app that keeps
// files on disk never builds the SDK.
//
// Settings follow ADR 0001: path-style addressing when asked, a custom
// endpoint, request and response checksums only when the operation requires
// them (some S3-compatible providers refuse the SDK's default trailers), 5 MiB
// parts sent one after another, and a bound on the uploads in flight so
// memory stays bounded. The multipart upload is written here rather than
// through the SDK's upload manager, which is deprecated (A5).
package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/epistemer/cfgx"
	"github.com/epistemer/files"
)

// Config is what New reads (interface.md §7).
type Config interface {
	FilesS3Endpoint() string
	FilesS3Region() string
	FilesS3Bucket() string
	FilesS3AccessKey() cfgx.Secret
	FilesS3SecretKey() cfgx.Secret
	FilesS3PathStyle() bool
}

// Store keeps each file as one object named by its key.
type Store struct {
	c       *s3.Client
	bucket  string
	uploads chan struct{}
	log     *slog.Logger
}

// Option changes New.
type Option func(*options)

type options struct {
	hc         *http.Client
	maxUploads int
	log        *slog.Logger
}

// WithHTTPClient sets the client the SDK sends requests with.
func WithHTTPClient(hc *http.Client) Option { return func(o *options) { o.hc = hc } }

// WithMaxUploads bounds the uploads in flight on this Store (default 4).
// Each holds one 5 MiB part buffer, so the default holds uploads to 20 MiB of
// memory; more wait their turn. An upload holds its place while it reads the
// caller's stream, so slow uploaders can make others wait.
func WithMaxUploads(n int) Option { return func(o *options) { o.maxUploads = n } }

// WithLogger sets the logger (default slog.Default; nil keeps the default).
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		if l != nil {
			o.log = l
		}
	}
}

const (
	partSize    = 5 << 20 // the smallest part S3 takes
	abortWithin = 30 * time.Second
	metaName    = "name"
	metaPrivate = "private"
	metaSHA256  = "sha256"
)

// New checks the settings and builds the client. A missing bucket or region
// is an error here; a bad credential fails at first use. With neither key
// set it uses the SDK's default credential chain (environment, shared files,
// an instance role); with one set and not the other it fails.
func New(ctx context.Context, cfg Config, opts ...Option) (*Store, error) {
	o := options{maxUploads: 4, log: slog.Default()}
	for _, fn := range opts {
		fn(&o)
	}
	bucket, region := cfg.FilesS3Bucket(), cfg.FilesS3Region()
	switch {
	case bucket == "":
		return nil, errors.New("files/s3: files.s3.bucket is required")
	case region == "":
		return nil, errors.New("files/s3: files.s3.region is required")
	case o.maxUploads < 1:
		return nil, errors.New("files/s3: WithMaxUploads needs at least 1")
	}
	ak, sk := cfg.FilesS3AccessKey(), cfg.FilesS3SecretKey()
	var creds aws.CredentialsProvider
	switch {
	case ak.IsSet() && sk.IsSet():
		creds = credentials.NewStaticCredentialsProvider(ak.Reveal(), sk.Reveal(), "")
	case ak.IsSet() || sk.IsSet():
		return nil, errors.New("files/s3: set both files.s3.access_key and files.s3.secret_key, or neither")
	default:
		ac, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
		if err != nil {
			return nil, fmt.Errorf("files/s3: the default credential chain: %w", err)
		}
		creds = ac.Credentials
	}
	so := s3.Options{
		Region:                     region,
		Credentials:                creds,
		UsePathStyle:               cfg.FilesS3PathStyle(),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if e := cfg.FilesS3Endpoint(); e != "" {
		so.BaseEndpoint = aws.String(e)
	}
	if o.hc != nil {
		so.HTTPClient = o.hc
	}
	return &Store{
		c:       s3.New(so),
		bucket:  bucket,
		uploads: make(chan struct{}, o.maxUploads),
		log:     o.log,
	}, nil
}

var _ files.Store = (*Store)(nil)

// A part buffer holds one byte more than a part, so Put can tell a file of
// exactly 5 MiB (one PutObject) from a larger one.
var parts = sync.Pool{New: func() any { b := make([]byte, partSize+1); return &b }}

// maxParts is S3's limit on the parts of one upload: at 5 MiB a part, a file
// above about 48.8 GiB can't be stored (A5).
const maxParts = 10000

// fill reads into b until it is full or r fails. Unlike io.ReadFull it keeps
// an error that arrives with the last bytes, so a reader that fails exactly
// at a part boundary still fails the Put.
func fill(r io.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Put uploads r whole or not at all: one PutObject when it fits in a part,
// otherwise a multipart upload, part after part, aborted if anything fails.
// The name goes in the object's metadata percent-encoded once, with the
// private flag and, when meta carries it, the SHA-256.
//
// If the call that commits the object (PutObject or the multipart upload's
// completion) fails, the object may still have been stored, so Put deletes
// the key before it returns the error. files.Put's keys are always new; a
// caller that overwrites a key loses the old object when this happens.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, meta files.Meta) error {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	select {
	case s.uploads <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.uploads }()
	bp := parts.Get().(*[]byte)
	defer parts.Put(bp)
	buf := *bp

	md := map[string]string{metaPrivate: strconv.FormatBool(meta.Private)}
	if meta.Name != "" {
		md[metaName] = url.QueryEscape(meta.Name)
	}
	if meta.SHA256 != "" {
		md[metaSHA256] = meta.SHA256
	}
	var ctype *string
	if meta.ContentType != "" {
		ctype = aws.String(meta.ContentType)
	}

	n, err := fill(r, buf)
	if err != nil && err != io.EOF {
		return s.putErr(ctx, err)
	}
	eof := err == io.EOF
	if n <= partSize {
		_, err = s.c.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key,
			Body: bytes.NewReader(buf[:n]), ContentLength: aws.Int64(int64(n)), ContentType: ctype, Metadata: md})
		if err != nil {
			s.undo(ctx, key)
		}
		return s.putErr(ctx, err)
	}

	mu, err := s.c.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.bucket, Key: &key, ContentType: ctype, Metadata: md})
	if err != nil {
		return s.putErr(ctx, err)
	}
	var done []types.CompletedPart
	for pn := int32(1); ; pn++ {
		if pn > maxParts {
			return s.abort(ctx, key, mu.UploadId, errors.New("files/s3: a file of more than 10000 parts of 5 MiB"))
		}
		k := min(n, partSize)
		up, err := s.c.UploadPart(ctx, &s3.UploadPartInput{Bucket: &s.bucket, Key: &key, UploadId: mu.UploadId,
			PartNumber: aws.Int32(pn), Body: bytes.NewReader(buf[:k]), ContentLength: aws.Int64(int64(k))})
		if err != nil {
			return s.abort(ctx, key, mu.UploadId, err)
		}
		done = append(done, types.CompletedPart{ETag: up.ETag, PartNumber: aws.Int32(pn)})
		rest := n - k // 0, or the one byte read past the part
		if rest > 0 {
			buf[0] = buf[partSize]
		}
		if eof {
			if rest == 0 {
				break
			}
			n = rest // a last part of one byte
			continue
		}
		m, err := fill(r, buf[rest:])
		n = rest + m
		if err == io.EOF {
			eof = true
		} else if err != nil {
			return s.abort(ctx, key, mu.UploadId, err)
		}
		if n == 0 {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return s.abort(ctx, key, mu.UploadId, err)
	}
	if _, err := s.c.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: &s.bucket, Key: &key,
		UploadId: mu.UploadId, MultipartUpload: &types.CompletedMultipartUpload{Parts: done}}); err != nil {
		// Abort first: if the complete is still going on, the abort stops
		// it; deleting first could let it land after the delete.
		err = s.abort(ctx, key, mu.UploadId, err)
		s.undo(ctx, key)
		return err
	}
	return nil
}

// undo deletes key after a commit call failed, in case the store kept the
// object anyway (the answer was lost, or the context ended after the store
// committed). It runs even when ctx is done, within abortWithin.
func (s *Store) undo(ctx context.Context, key string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortWithin)
	defer cancel()
	if _, err := s.c.DeleteObject(dctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
		s.log.WarnContext(ctx, "files/s3: delete after a failed upload failed; Reconcile removes the object", "key", key, "err", s.wrap(err))
	}
}

// abort ends a multipart upload that failed, so its parts aren't kept (and
// billed), and returns the error that failed it. It runs even when ctx is
// done, within abortWithin.
func (s *Store) abort(ctx context.Context, key string, id *string, cause error) error {
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortWithin)
	defer cancel()
	if _, err := s.c.AbortMultipartUpload(actx, &s3.AbortMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: id}); err != nil {
		s.log.WarnContext(ctx, "files/s3: abort of a failed upload failed; the bucket's lifecycle rule removes its parts", "key", key, "err", s.wrap(err))
	}
	return s.putErr(ctx, cause)
}

func (s *Store) putErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, files.ErrBackend):
		return err
	}
	return files.ErrBackend.Wrap(err)
}

// ctxErr finds a cancellation inside the SDK's error, so a caller that gave
// up sees its own context error rather than a store failure.
func ctxErr(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return nil
}

// OpenRange sends one GetObject with exactly that range.
func (s *Store) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	if !files.ValidKey(key) {
		return nil, files.ErrBadKey
	}
	if offset < 0 {
		return nil, files.ErrBackend.Wrap(errors.New("files/s3: negative offset"))
	}
	if length == 0 {
		if _, err := s.Stat(ctx, key); err != nil {
			return nil, err
		}
		return io.NopCloser(strings.NewReader("")), nil
	}
	if length > 0 && length-1 > math.MaxInt64-offset {
		// The range runs past any object there can be: read to the end.
		length = -1
	}
	in := &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}
	if offset > 0 || length > 0 {
		// The whole object goes without a Range: S3 refuses "bytes=0-" on an
		// empty object.
		rng := "bytes=" + strconv.FormatInt(offset, 10) + "-"
		if length > 0 {
			rng += strconv.FormatInt(offset+length-1, 10)
		}
		in.Range = &rng
	}
	out, err := s.c.GetObject(ctx, in)
	if err != nil {
		var ae smithy.APIError
		if errors.As(err, &ae) && ae.ErrorCode() == "InvalidRange" {
			// The range starts at or past the end: nothing to read, as a
			// local file gives, unless the object is missing.
			if _, err := s.Stat(ctx, key); err != nil {
				return nil, err
			}
			return io.NopCloser(strings.NewReader("")), nil
		}
		return nil, s.wrap(err)
	}
	return out.Body, nil
}

// Stat reads the object's head. An object without the private flag in its
// metadata wasn't written by Put: it reports private (A1) and no type.
func (s *Store) Stat(ctx context.Context, key string) (files.Meta, error) {
	if !files.ValidKey(key) {
		return files.Meta{}, files.ErrBadKey
	}
	out, err := s.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return files.Meta{}, s.wrap(err)
	}
	m := files.Meta{Size: -1, Private: true, ContentType: aws.ToString(out.ContentType)}
	if out.ContentLength != nil {
		m.Size = *out.ContentLength
	}
	md := lower(out.Metadata)
	v, ours := md[metaPrivate]
	if ours {
		if p, err := strconv.ParseBool(v); err == nil {
			m.Private = p
		}
	} else {
		// Not written by Put: the provider's default type says nothing, so
		// leave it empty and let Rebuild sniff the content.
		m.ContentType = ""
	}
	if v, ok := md[metaName]; ok {
		if n, err := url.QueryUnescape(v); err == nil {
			m.Name = n
		}
	}
	if v := md[metaSHA256]; len(v) == 64 {
		m.SHA256 = v
	}
	if m.ContentType == "binary/octet-stream" { // S3's own default, not a sniffed type
		m.ContentType = ""
	}
	return m, nil
}

// lower keys the metadata in lower case: providers differ in what they return.
func lower(md map[string]string) map[string]string {
	out := make(map[string]string, len(md))
	for k, v := range md {
		out[strings.ToLower(k)] = v
	}
	return out
}

// Delete removes the object; a missing one is no error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if !files.ValidKey(key) {
		return files.ErrBadKey
	}
	if _, err := s.c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
		if err := s.wrap(err); !errors.Is(err, files.ErrNotFound) {
			return err
		}
	}
	return nil
}

// List returns up to limit keys after after, in ascending order. Objects
// whose names aren't keys are skipped, so a bucket can be shared; a page is
// empty only when nothing is left.
// listPage is the most names one ListObjectsV2 call returns; a test lowers
// it.
var listPage int32 = 1000

// Keys are KeyLen lower-case hex digits, so every key sorts between
// firstKey and lastKey, and beforeKeys sorts just before all of them.
var (
	firstKey   = strings.Repeat("0", files.KeyLen)
	lastKey    = strings.Repeat("f", files.KeyLen)
	beforeKeys = "/" // '/' is the byte before '0'
)

func (s *Store) List(ctx context.Context, after string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	var keys []string
	start := after
	if start < firstKey {
		// Names that sort before the smallest key can't be keys.
		start = beforeKeys
	}
	for len(keys) < limit {
		in := &s3.ListObjectsV2Input{Bucket: &s.bucket, MaxKeys: aws.Int32(listPage)}
		if start != "" {
			in.StartAfter = aws.String(start)
		}
		out, err := s.c.ListObjectsV2(ctx, in)
		if err != nil {
			return nil, s.wrap(err)
		}
		for _, o := range out.Contents {
			k := aws.ToString(o.Key)
			if k > lastKey {
				// The bucket is listed in order: nothing later is a key.
				return keys, nil
			}
			start = k
			if files.ValidKey(k) {
				keys = append(keys, k)
				if len(keys) == limit {
					return keys, nil
				}
			}
		}
		if !aws.ToBool(out.IsTruncated) || len(out.Contents) == 0 {
			break
		}
	}
	return keys, nil
}

// wrap turns a missing object into files.ErrNotFound and anything else into
// files.ErrBackend, keeping the SDK's error for errors.As.
func (s *Store) wrap(err error) error {
	if c := ctxErr(err); c != nil {
		return c
	}
	var ae smithy.APIError
	if errors.As(err, &ae) {
		switch ae.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return files.ErrNotFound
		}
	}
	return files.ErrBackend.Wrap(err)
}
