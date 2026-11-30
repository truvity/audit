module github.com/truvity/audit/writer

go 1.27.0

toolchain go1.27.4

require (
	connectrpc.com/connect v1.21.1
	filippo.io/torchwood v0.10.0
	github.com/aws/aws-sdk-go-v2 v1.48.2
	github.com/aws/aws-sdk-go-v2/config v1.33.20
	github.com/aws/aws-sdk-go-v2/service/appconfigdata v1.32.11
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.74.3
	github.com/aws/aws-sdk-go-v2/service/s3 v1.116.0
	github.com/aws/aws-sdk-go-v2/service/sqs v1.53.0
	github.com/nats-io/nats-server/v2 v2.15.2
	github.com/nats-io/nats.go v1.55.0
	github.com/transparency-dev/formats v0.1.1
	github.com/truvity/atoom/blob v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/blob/s3 v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/blocks/seal v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/common v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/policy v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/socket v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/source/appconfig v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/store v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/store/dynamodb v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/transport v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/transport/nats v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/atoom/transport/sqs v0.12.1-0.20261130200910-4841fd2c3bb1
	github.com/truvity/audit/config v0.23.0
	github.com/truvity/audit/emitter v0.23.0
	golang.org/x/mod v0.42.0
	google.golang.org/protobuf v1.36.12
)

require (
	filippo.io/mldsa v0.0.0-20260215214346-43d0283efc3e // indirect
	github.com/antithesishq/antithesis-sdk-go v0.8.0-default-no-op // indirect
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.7.27 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.21.2 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.9 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.14 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.14 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.12 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.27 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.13 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.14 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.12 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.20.12 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.14.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.39.5 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.44.5 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.52.0 // indirect
	github.com/aws/smithy-go v1.28.11 // indirect
	github.com/cedar-policy/cedar-go v1.9.3 // indirect
	github.com/go-jose/go-jose/v4 v4.1.7 // indirect
	github.com/go-json-experiment/json v1.27.2 // indirect
	github.com/google/go-tpm v0.9.8 // indirect
	github.com/gowebpki/jcs v1.0.2 // indirect
	github.com/klauspost/compress v1.20.3 // indirect
	github.com/minio/highwayhash v1.0.4 // indirect
	github.com/nats-io/jwt/v2 v2.8.2 // indirect
	github.com/nats-io/nkeys v0.4.16 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/truvity/atoom/key v0.12.1-0.20261130200910-4841fd2c3bb1 // indirect
	github.com/truvity/atoom/source v0.12.1-0.20261130200910-4841fd2c3bb1 // indirect
	github.com/truvity/atoom/source/file v0.12.1-0.20261130200910-4841fd2c3bb1 // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/exp v0.0.0-20260603202125-055de637280b // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.16.0 // indirect
)
