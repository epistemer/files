package s3spike

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// AWS is the maintained SDK's s3 service client and its upload manager.
type AWS struct {
	c      *s3.Client
	up     *manager.Uploader
	bucket string
}

// NewAWS builds the client. whenRequired turns off the SDK's default request
// checksums (the setting some S3-compatible providers reject).
func NewAWS(endpoint, bucket, region, ak, sk string, hc *http.Client, whenRequired bool, partSize int64, conc int) *AWS {
	opts := s3.Options{
		Region: region, BaseEndpoint: aws.String(endpoint), UsePathStyle: true, HTTPClient: hc,
		Credentials: credentials.NewStaticCredentialsProvider(ak, sk, ""),
	}
	if whenRequired {
		opts.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		opts.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	}
	c := s3.New(opts)
	return &AWS{c: c, bucket: bucket, up: manager.NewUploader(c, func(u *manager.Uploader) { u.PartSize = partSize; u.Concurrency = conc })}
}

func (a *AWS) Put(ctx context.Context, key, ct, name string, r io.Reader, size int64) error {
	_, err := a.up.Upload(ctx, &s3.PutObjectInput{
		Bucket: &a.bucket, Key: &key, Body: r, ContentType: &ct,
		Metadata: map[string]string{"name": url.QueryEscape(name)},
	})
	return err
}

func (a *AWS) GetRange(ctx context.Context, key string, off, length int64) ([]byte, error) {
	rng := fmt.Sprintf("bytes=%d-", off)
	if length >= 0 {
		rng = fmt.Sprintf("bytes=%d-%d", off, off+length-1)
	}
	out, err := a.c.GetObject(ctx, &s3.GetObjectInput{Bucket: &a.bucket, Key: &key, Range: &rng})
	if err != nil {
		return nil, err
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

func (a *AWS) Delete(ctx context.Context, key string) error {
	_, err := a.c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &a.bucket, Key: &key})
	var ae smithy.APIError
	if errors.As(err, &ae) && ae.ErrorCode() == "NoSuchKey" {
		return nil
	}
	return err
}

func (a *AWS) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	p := s3.NewListObjectsV2Paginator(a.c, &s3.ListObjectsV2Input{Bucket: &a.bucket, Prefix: &prefix})
	for p.HasMorePages() {
		pg, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, o := range pg.Contents {
			keys = append(keys, *o.Key)
		}
	}
	return keys, nil
}

func (a *AWS) Meta(ctx context.Context, key string) (string, string, int64, error) {
	h, err := a.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &a.bucket, Key: &key})
	if err != nil {
		return "", "", 0, err
	}
	name, _ := url.QueryUnescape(h.Metadata["name"])
	return name, aws.ToString(h.ContentType), aws.ToInt64(h.ContentLength), nil
}
