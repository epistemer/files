package s3spike

import (
	"context"
	"io"
	"net/http"
	"net/url"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"gocloud.dev/blob"
	"gocloud.dev/blob/s3blob"
)

// Cloud is gocloud.dev/blob over its s3blob driver (which is the AWS SDK
// underneath).
type Cloud struct {
	b    *blob.Bucket
	conc int
}

func NewCloud(endpoint, bucket, region, ak, sk string, hc *http.Client, whenRequired bool, conc int) (*Cloud, error) {
	opts := awss3.Options{
		Region: region, BaseEndpoint: aws.String(endpoint), UsePathStyle: true, HTTPClient: hc,
		Credentials: credentials.NewStaticCredentialsProvider(ak, sk, ""),
	}
	if whenRequired {
		opts.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		opts.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	}
	b, err := s3blob.OpenBucketV2(context.Background(), awss3.New(opts), bucket, nil)
	return &Cloud{b: b, conc: conc}, err
}

func (c *Cloud) Put(ctx context.Context, key, ct, name string, r io.Reader, size int64) error {
	w, err := c.b.NewWriter(ctx, key, &blob.WriterOptions{MaxConcurrency: c.conc, ContentType: ct, Metadata: map[string]string{"name": url.QueryEscape(name)}})
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func (c *Cloud) GetRange(ctx context.Context, key string, off, length int64) ([]byte, error) {
	r, err := c.b.NewRangeReader(ctx, key, off, length, nil)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (c *Cloud) Delete(ctx context.Context, key string) error {
	err := c.b.Delete(ctx, key)
	if err != nil && isNotFound(err) {
		return nil
	}
	return err
}

func isNotFound(err error) bool { return err != nil && blobCode(err) == "NotFound" }

func (c *Cloud) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	it := c.b.List(&blob.ListOptions{Prefix: prefix})
	for {
		o, err := it.Next(ctx)
		if err == io.EOF {
			return keys, nil
		}
		if err != nil {
			return nil, err
		}
		keys = append(keys, o.Key)
	}
}

func (c *Cloud) Meta(ctx context.Context, key string) (string, string, int64, error) {
	a, err := c.b.Attributes(ctx, key)
	if err != nil {
		return "", "", 0, err
	}
	name, _ := url.QueryUnescape(a.Metadata["name"])
	return name, a.ContentType, a.Size, nil
}
