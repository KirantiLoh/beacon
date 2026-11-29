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
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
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

// DynamoDB returns a DynamoDB client.
func DynamoDB(t *testing.T) *dynamodb.Client { return dynamodb.NewFromConfig(Config(t)) }

// APIGateway returns an API Gateway (REST, v1) client.
func APIGateway(t *testing.T) *apigateway.Client { return apigateway.NewFromConfig(Config(t)) }

// SFN returns a Step Functions client.
func SFN(t *testing.T) *sfn.Client { return sfn.NewFromConfig(Config(t)) }

// CloudWatch returns a CloudWatch client.
func CloudWatch(t *testing.T) *cloudwatch.Client { return cloudwatch.NewFromConfig(Config(t)) }

// EventBridge returns an EventBridge client.
func EventBridge(t *testing.T) *eventbridge.Client { return eventbridge.NewFromConfig(Config(t)) }

// IAM returns an IAM client.
func IAM(t *testing.T) *iam.Client { return iam.NewFromConfig(Config(t)) }

// KMS returns a KMS client.
func KMS(t *testing.T) *kms.Client { return kms.NewFromConfig(Config(t)) }

// OpenSearch returns an OpenSearch Service (control plane) client.
func OpenSearch(t *testing.T) *opensearch.Client { return opensearch.NewFromConfig(Config(t)) }

// Endpoint returns the LocalStack base URL, e.g. http://localhost:4566.
func Endpoint() string {
	if e := os.Getenv("AWS_ENDPOINT_URL"); e != "" {
		return e
	}
	return "http://localhost:4566"
}
