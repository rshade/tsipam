package awsvpc

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

// ClientFromConfig exposes clientFromConfig, so tests build a real SDK client
// with the same credential marking as production.
func ClientFromConfig(cfg aws.Config, optFns ...func(*ec2.Options)) Client {
	return clientFromConfig(cfg, optFns...)
}
