// Package s3 maps Plateau configuration to the official AWS SDK v2 S3 client
// with dual-endpoint support (internal API endpoint + public presign/read endpoint).
package s3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	s3pb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/s3/v1"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"google.golang.org/protobuf/proto"
)

// Client wraps an internal S3 API client alongside a public-origin PresignClient
// so browser presigned PUT URLs sign the exact Host header seen by reverse proxies.
type Client struct {
	API     *s3.Client
	Presign *s3.PresignClient

	bucket         string
	publicEndpoint string
	usePathStyle   bool
}

// NewOptional constructs an optional S3 Client from generated Plateau config.
//
// Return semantics:
//   - (nil, nil, nil) — S3 is not configured (config nil or empty endpoint).
//   - (nil, nil, err) — invalid configuration.
//   - (client, cleanup, nil) — constructed successfully; caller invokes cleanup on shutdown.
func NewOptional(cfg *s3pb.S3) (*Client, func(), error) {
	if cfg == nil || strings.TrimSpace(cfg.GetEndpoint()) == "" {
		return nil, nil, nil
	}

	config := proto.Clone(cfg).(*s3pb.S3)
	if err := config.Apply(); err != nil {
		return nil, nil, fmt.Errorf("s3: config: %w", err)
	}

	endpoint, err := validateEndpoint("endpoint", config.GetEndpoint())
	if err != nil {
		return nil, nil, err
	}

	publicEndpoint := endpoint
	if rawPublic := strings.TrimSpace(config.GetPublicEndpoint()); rawPublic != "" {
		publicEndpoint, err = validateEndpoint("public_endpoint", rawPublic)
		if err != nil {
			return nil, nil, err
		}
	}

	bucket := strings.TrimSpace(config.GetBucket())
	if bucket == "" {
		return nil, nil, fmt.Errorf("s3: bucket is required when endpoint is configured")
	}
	accessKeyID := strings.TrimSpace(config.GetAccessKeyId())
	secretAccessKey := strings.TrimSpace(config.GetSecretAccessKey())
	if accessKeyID == "" || secretAccessKey == "" {
		return nil, nil, fmt.Errorf("s3: access_key_id and secret_access_key are required when endpoint is configured")
	}

	region := strings.TrimSpace(config.GetRegion())
	if region == "" {
		region = "us-east-1"
	}
	usePathStyle := config.GetUsePathStyle()
	timeout := config.GetTimeout().AsDuration()
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	httpClient := &http.Client{Timeout: timeout}
	creds := aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, ""))

	apiClient := s3.New(s3.Options{
		Region:       region,
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: usePathStyle,
		Credentials:  creds,
		HTTPClient:   httpClient,
	})

	presignBase := apiClient
	if publicEndpoint != endpoint {
		presignBase = s3.New(s3.Options{
			Region:       region,
			BaseEndpoint: aws.String(publicEndpoint),
			UsePathStyle: usePathStyle,
			Credentials:  creds,
			HTTPClient:   httpClient,
		})
	}

	return &Client{
		API:            apiClient,
		Presign:        s3.NewPresignClient(presignBase),
		bucket:         bucket,
		publicEndpoint: publicEndpoint,
		usePathStyle:   usePathStyle,
	}, httpClient.CloseIdleConnections, nil
}

// New constructs a required S3 Client and fails if endpoint is unconfigured.
func New(cfg *s3pb.S3) (*Client, func(), error) {
	client, cleanup, err := NewOptional(cfg)
	if err != nil {
		return nil, nil, err
	}
	if client == nil {
		return nil, nil, fmt.Errorf("s3: endpoint configuration is required")
	}
	return client, cleanup, nil
}

// Bucket returns the configured bucket name.
func (c *Client) Bucket() string {
	return c.bucket
}

// ObjectURL formats the canonical public GET URL for an object key under the configured bucket.
func (c *Client) ObjectURL(key string) string {
	escapedKey := escapeObjectKey(key)
	if c.usePathStyle {
		return c.publicEndpoint + "/" + url.PathEscape(c.bucket) + "/" + escapedKey
	}
	parsed, err := url.Parse(c.publicEndpoint)
	if err != nil {
		return c.publicEndpoint + "/" + escapedKey
	}
	parsed.Host = c.bucket + "." + parsed.Host
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/" + escapedKey
	return parsed.String()
}

// EnsurePublicReadBucket idempotently creates the configured bucket and applies an anonymous
// s3:GetObject bucket policy suitable for public blog media and attachments.
func (c *Client) EnsurePublicReadBucket(ctx context.Context) error {
	_, err := c.API.HeadBucket(ctx, &s3.HeadBucketInput{
		Bucket: aws.String(c.bucket),
	})
	if err != nil {
		if !isBucketMissingError(err) {
			return fmt.Errorf("s3: head bucket %q: %w", c.bucket, err)
		}
		if _, createErr := c.API.CreateBucket(ctx, &s3.CreateBucketInput{
			Bucket: aws.String(c.bucket),
		}); createErr != nil && !isBucketExistsError(createErr) {
			return fmt.Errorf("s3: create bucket %q: %w", c.bucket, createErr)
		}
	}

	policyDoc := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{
			{
				"Sid":       "PublicReadObjects",
				"Effect":    "Allow",
				"Principal": "*",
				"Action":    []string{"s3:GetObject"},
				"Resource":  []string{fmt.Sprintf("arn:aws:s3:::%s/*", c.bucket)},
			},
		},
	}
	policyBytes, err := json.Marshal(policyDoc)
	if err != nil {
		return fmt.Errorf("s3: marshal bucket policy: %w", err)
	}
	if _, err := c.API.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{
		Bucket: aws.String(c.bucket),
		Policy: aws.String(string(policyBytes)),
	}); err != nil {
		return fmt.Errorf("s3: put bucket policy %q: %w", c.bucket, err)
	}
	return nil
}

func validateEndpoint(fieldName, raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.ParseRequestURI(trimmed)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" ||
		(!strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https")) {
		return "", fmt.Errorf("s3: invalid %s %q", fieldName, raw)
	}
	return trimmed, nil
}

func escapeObjectKey(key string) string {
	cleaned := strings.TrimLeft(key, "/")
	if cleaned == "" {
		return ""
	}
	segments := strings.Split(cleaned, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

func isBucketMissingError(err error) bool {
	var notFound *types.NotFound
	var noSuchBucket *types.NoSuchBucket
	if errors.As(err, &notFound) || errors.As(err, &noSuchBucket) {
		return true
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound
}

func isBucketExistsError(err error) bool {
	var owned *types.BucketAlreadyOwnedByYou
	var exists *types.BucketAlreadyExists
	return errors.As(err, &owned) || errors.As(err, &exists)
}
