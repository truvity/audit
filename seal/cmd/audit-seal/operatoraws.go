package main

// The AWS clients of the commands of an operator (record 0051). A command runs in a person's own environment, so nothing there says
// where a service is or whom to trust for it: no endpoint of the environment or of a profile is taken, and a custom CA bundle is a
// refusal.

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/appconfigdata"
	awsdynamodb "github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	awssqs "github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"atoom.id/key/awskms"
	"atoom.id/source/appconfig"
	storedyn "atoom.id/store/dynamodb"
)

// awsHTTPClient is a seam of the tests, which watch where a real client sends its call; nil is the SDK's own.
var awsHTTPClient aws.HTTPClient

// operatorAWS is the SDK's configuration of a command: its credentials and its region, without an endpoint or a CA bundle.
func operatorAWS(ctx context.Context) (aws.Config, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return aws.Config{}, err
	}
	for _, source := range cfg.ConfigSources {
		var bundle string
		switch c := source.(type) {
		case awsconfig.EnvConfig:
			bundle = c.CustomCABundle
		case awsconfig.SharedConfig:
			bundle = c.CustomCABundle
		}
		if bundle != "" {
			return aws.Config{}, errors.New("a custom CA bundle is configured (AWS_CA_BUNDLE, or ca_bundle in a profile): " +
				"an operator's command does not take one")
		}
	}
	cfg.BaseEndpoint = nil
	if awsHTTPClient != nil {
		cfg.HTTPClient = awsHTTPClient
	}
	return cfg, nil
}

// Each client takes the endpoint of its service from the SDK alone: the options function runs after the SDK has read the environment
// and the profile, and takes what it read away.

func operatorSTS(ctx context.Context) (stsAPI, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return sts.NewFromConfig(cfg, func(o *sts.Options) { o.BaseEndpoint = nil }), nil
}

func operatorKMS(ctx context.Context) (awskms.API, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return kms.NewFromConfig(cfg, func(o *kms.Options) { o.BaseEndpoint = nil }), nil
}

func operatorDynamoDB(ctx context.Context) (storedyn.API, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return awsdynamodb.NewFromConfig(cfg, func(o *awsdynamodb.Options) { o.BaseEndpoint = nil }), nil
}

func operatorAppConfig(ctx context.Context) (appconfig.API, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return appconfigdata.NewFromConfig(cfg, func(o *appconfigdata.Options) { o.BaseEndpoint = nil }), nil
}

func operatorS3(ctx context.Context, pathStyle bool) (*awss3.Client, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return awss3.NewFromConfig(cfg, func(o *awss3.Options) { o.BaseEndpoint, o.UsePathStyle = nil, pathStyle }), nil
}

func operatorSQS(ctx context.Context) (*awssqs.Client, error) {
	cfg, err := operatorAWS(ctx)
	if err != nil {
		return nil, err
	}
	return awssqs.NewFromConfig(cfg, func(o *awssqs.Options) { o.BaseEndpoint = nil }), nil
}
