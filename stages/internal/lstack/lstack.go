// Package lstack gives stage tests AWS clients pointed at LocalStack.
// The endpoint comes from AWS_ENDPOINT_URL (default http://localhost:4566).
package lstack

import (
	"context"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config returns an aws.Config for LocalStack with dummy credentials.
func Config(t *testing.T) aws.Config {
	t.Helper()
	if os.Getenv("AWS_ENDPOINT_URL") == "" {
		t.Setenv("AWS_ENDPOINT_URL", "http://localhost:4566")
	}
	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion("us-east-1"),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	if err != nil {
		t.Fatalf("aws config: %v", err)
	}
	return cfg
}

// S3 returns a path-style S3 client (LocalStack needs path-style addressing).
func S3(t *testing.T) *s3.Client {
	return s3.NewFromConfig(Config(t), func(o *s3.Options) { o.UsePathStyle = true })
}

// Firehose returns a Firehose client.
func Firehose(t *testing.T) *firehose.Client { return firehose.NewFromConfig(Config(t)) }
