module github.com/truvity/audit/emitter

go 1.27.0

toolchain go1.27.5

require (
	atoom.id/common v0.47.0
	atoom.id/socket v0.47.0
	atoom.id/transport v0.47.0
	connectrpc.com/connect v1.21.1
	github.com/gowebpki/jcs v1.0.2
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	google.golang.org/protobuf v1.36.12
)

require (
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

tool connectrpc.com/connect/cmd/protoc-gen-connect-go
