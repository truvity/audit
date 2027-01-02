module github.com/truvity/audit/seal

go 1.27.0

toolchain go1.27.5

require (
	atoom.id/blob v0.48.0
	atoom.id/blob/s3 v0.48.0
	atoom.id/blocks/seal v0.48.0
	atoom.id/common v0.48.0
	atoom.id/key v0.48.0
	atoom.id/key/awskms v0.48.0
	atoom.id/key/software v0.48.0
	atoom.id/socket v0.48.0
	atoom.id/source/appconfig v0.48.0
	atoom.id/store v0.48.0
	atoom.id/store/dynamodb v0.48.0
	atoom.id/transport v0.48.0
	atoom.id/transport/sqs v0.48.0
	connectrpc.com/connect v1.21.1
	filippo.io/torchwood v0.10.0
	github.com/aws/aws-sdk-go-v2 v1.48.2
	github.com/aws/aws-sdk-go-v2/config v1.33.20
	github.com/aws/aws-sdk-go-v2/service/appconfigdata v1.32.11
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.74.3
	github.com/aws/aws-sdk-go-v2/service/kms v1.63.0
	github.com/aws/aws-sdk-go-v2/service/s3 v1.116.0
	github.com/aws/aws-sdk-go-v2/service/sqs v1.53.0
	github.com/aws/aws-sdk-go-v2/service/sts v1.52.0
	github.com/truvity/audit/config v0.37.0
	github.com/truvity/audit/emitter v0.37.0
	golang.org/x/mod v0.43.0
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
	golang.org/x/time v0.16.0
	google.golang.org/protobuf v1.36.12
)

require (
	atoom.id/driver v0.48.0 // indirect
	atoom.id/source v0.48.0 // indirect
	atoom.id/store/memory v0.48.0 // indirect
	atoom.id/strictjson v0.48.0 // indirect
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
	github.com/aws/smithy-go v1.28.11 // indirect
	github.com/go-jose/go-jose/v4 v4.1.7 // indirect
	github.com/gowebpki/jcs v1.0.2 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	golang.org/x/crypto v0.56.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
