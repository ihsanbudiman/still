// Package files serves private project attachments through the authenticated API.
package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/logging"
)

// Store operates on private, unique keys. Delete must tolerate a missing key.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

type rustFS struct {
	client *s3.Client
	bucket string
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// FromEnv does not probe storage or load the AWS environment/profile chain.
// The operator provisions the private bucket independently of application startup.
func FromEnv() (Store, error) {
	endpoint := os.Getenv("STILL_S3_ENDPOINT")
	if endpoint == "" {
		return nil, nil
	}
	bucket := os.Getenv("STILL_S3_BUCKET")
	access, secret := os.Getenv("STILL_S3_ACCESS_KEY"), os.Getenv("STILL_S3_SECRET_KEY")
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		!bucketName.MatchString(bucket) || strings.Contains(bucket, "..") || access == "" || secret == "" {
		return nil, errors.New("invalid private file storage configuration")
	}
	// Never forward signed requests to a proxy or a redirect target. Disable
	// optional AWS checksum framing for compatibility with path-style RustFS.
	client := s3.New(s3.Options{
		Region: "us-east-1", BaseEndpoint: aws.String(strings.TrimSuffix(endpoint, "/")), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(access, secret, ""),
		Logger:      logging.Nop{}, RetryMaxAttempts: 2,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		HTTPClient: &http.Client{
			Transport:     &http.Transport{IdleConnTimeout: 90 * time.Second, DisableCompression: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	})
	return &rustFS{client: client, bucket: bucket}, nil
}

func (s *rustFS) Put(ctx context.Context, key string, data []byte) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.bucket, Key: &key, Body: bytes.NewReader(data)})
	return err
}

func (s *rustFS) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (s *rustFS) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key})
	return err
}
