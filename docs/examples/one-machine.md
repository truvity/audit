# A test installation on one machine

This page takes you from an empty directory to one record in a log that passes the check. It runs the released 0.37.0 programs of audit in containers, with local servers in place of cloud services.

**This is only for looking at audit.** The keys that encrypt and sign lie in files. There is no recovery key, no Object Lock and no TLS, and the passwords are made up. Keep no real data in it. For a real installation read [Install](../guides/install.md).

## What you need

- Linux on amd64, with Docker. Run the commands in `bash`, in one shell, in the order of this page.
- Access to the image registries and to the Go module proxy.

| Part | Here | In a real installation |
|---|---|---|
| Queue | NATS server | NATS server |
| Object storage | [versitygw](https://github.com/versity/versitygw), an S3-compatible server | Amazon S3 with Object Lock |
| Table of wrapped keys | DynamoDB Local | Amazon DynamoDB |
| Keys | audit's software key driver: files | AWS KMS |

No port is opened on your machine. The containers talk on their own Docker network.

## 1. Make the directory and the servers

```sh
mkdir audit-try
cd audit-try
umask 022
mkdir payload config sender copy
AUDIT=ghcr.io/truvity/audit/images
VERSION=0.37.0
cat > local.env <<'EOF'
AWS_REGION=eu-west-1
AWS_ACCESS_KEY_ID=madeupaccess
AWS_SECRET_ACCESS_KEY=madeupsecretforthistest
AWS_ENDPOINT_URL_S3=http://s3:7070
AWS_ENDPOINT_URL_DYNAMODB=http://dynamodb:8000
AWS_EC2_METADATA_DISABLED=true
EOF

docker network create audit-try
docker run -d --name audit-try-nats --network audit-try --network-alias nats \
  nats:2.15.2-alpine -js >> containers.txt
docker run -d --name audit-try-s3 --network audit-try --network-alias s3 \
  -e ROOT_ACCESS_KEY=madeupaccess -e ROOT_SECRET_KEY=madeupsecretforthistest \
  ghcr.io/versity/versitygw:v1.12.0 --port :7070 --region eu-west-1 posix /tmp >> containers.txt
docker run -d --name audit-try-dynamodb --network audit-try --network-alias dynamodb \
  amazon/dynamodb-local:3.3.2 -jar DynamoDBLocal.jar -inMemory -sharedDb >> containers.txt
sleep 8
```

## 2. Make the bucket, the table and the queue

The AWS command line tool runs in a container. The settings in `local.env` send it to the local servers, never to AWS.

```sh
localaws() {
  docker run --rm --network audit-try --env-file local.env --user "$(id -u):$(id -g)" \
    -e HOME=/tmp -v "$PWD/copy:/copy" amazon/aws-cli:2.31.0 "$@"
}
natscli() {
  docker run --rm --network audit-try natsio/nats-box:0.19.0 nats -s nats://nats:4222 "$@"
}

localaws s3api create-bucket --bucket example-audit \
  --create-bucket-configuration LocationConstraint=eu-west-1
localaws dynamodb create-table --table-name example-audit-wraps \
  --attribute-definitions AttributeName=pk,AttributeType=B AttributeName=sk,AttributeType=B \
  --key-schema AttributeName=pk,KeyType=HASH AttributeName=sk,KeyType=RANGE \
  --billing-mode PAY_PER_REQUEST --query TableDescription.TableStatus --output text
natscli stream add AUDIT --subjects 'audit.example.>' --storage file --retention limits \
  --max-age 14d --discard new --defaults
natscli consumer add AUDIT writer --pull --ack explicit --wait 60s --deliver all --replay instant --defaults
```

Among the answers:

```text
ACTIVE
```

## 3. Write the configuration

The project is `example` and the scope is `dev`. The [configure guide](../guides/configure.md) explains the documents. `lock_mode` is `none`, because this bucket locks nothing.

```sh
cat > payload/audit-log.json <<'EOF'
{"default":{"project":"example","scope":"dev",
 "bucket":{"driver":"s3","name":"example-audit","lock_mode":"none"},
 "logs":[{"kind":"audit","id":"main","origin":"audit.example.com/dev/example/audit/main","retention_days":30}],
 "products":["example"]}}
EOF
cat > payload/audit-catalogue.json <<'EOF'
{"default":{"release":"1.0.0","policy":1,"actions":["example.thing.create"],
 "schemas":[{"name":"defs.schema.json","json":"{\"$defs\":{}}"},
            {"name":"example.thing.create.schema.json","json":"{\"type\":\"object\"}"}]}}
EOF
cat > payload/audit-erasure.json <<'EOF'
{"default":{"scope":"dev","tenants":[]}}
EOF

render() {
  docker run --rm --network none --user "$(id -u):$(id -g)" -v "$PWD:/w" -w /w \
    "$AUDIT/audit-config:$VERSION" render "$@"
}
render --kind AuditLog --in payload/audit-log.json --seq 1 --project example --scope dev \
  --out config/audit-log.json
render --kind AuditCatalogue --in payload/audit-catalogue.json --seq 1 --out config/audit-catalogue.json
render --kind AuditErasure --in payload/audit-erasure.json --seq 1 --scope dev \
  --out config/audit-erasure.json
chmod 644 config/*.json
```

For each document the answer is three lines:

```text
kind: AuditLog
seq: 1
sha384: 9f…
```

## 4. Start audit-seal

The seal host runs as the user 65532, and the writer as the user 65533. Both are in the group 65532. They meet at a socket in a directory that the seal host owns, and that the group can read and search but not write.

```sh
docker volume create audit-try-sock
docker volume create audit-try-keys
docker run --rm --user 0 -v audit-try-sock:/sock -v audit-try-keys:/keys alpine:3.22 \
  sh -c 'chown 65532:65532 /sock /keys && chmod 750 /sock && chmod 700 /keys'

docker run -d --name audit-try-seal --network audit-try --env-file local.env \
  --user 65532:65532 --ulimit memlock=-1 \
  -v audit-try-sock:/run/audit-seal -v audit-try-keys:/keys -v "$PWD/config:/etc/audit/config:ro" \
  "$AUDIT/audit-seal:$VERSION" serve \
  --socket /run/audit-seal/seal.sock --socket-gid 65532 \
  --caller 65533=writer:example \
  --installation dev-example --scope dev \
  --config-dir /etc/audit/config \
  --key-driver software --key-dir /keys \
  --store-driver dynamodb --dynamodb-table example-audit-wraps \
  --no-recovery-key >> containers.txt
sleep 5
docker logs audit-try-seal 2>&1 | grep -o '"msg":"audit-seal serves"'
```

```text
"msg":"audit-seal serves"
```

`--caller 65533=writer:example` means: the process with the user id 65533 may act as the writer of the project `example`. The seal host refuses every other user.

## 5. Check and start audit-writer

```sh
writer() {
  docker run --network audit-try --env-file local.env --user 65533:65532 \
    -v audit-try-sock:/run/audit-seal:ro -v "$PWD/config:/etc/audit/config:ro" "$@"
}
settings="--project example --scope dev
  --transport-nats nats://nats:4222 --nats-stream AUDIT --nats-consumer writer
  --blob-s3 example-audit --blob-s3-path-style
  --config-dir /etc/audit/config
  --seal-socket /run/audit-seal/seal.sock"

writer --rm "$AUDIT/audit-writer:$VERSION" check $settings
echo "exit $?"
writer -d --name audit-try-writer "$AUDIT/audit-writer:$VERSION" serve $settings >> containers.txt
sleep 5
docker logs audit-try-writer 2>&1 | grep 'the log key'
```

`check` ends with `exit 0`. The writer's last line holds `verifier_key=`, the public key of the log.

## 6. Send one record

This program uses the emitter library, as your own product would ([Connect a product](../guides/connect-a-product.md)). A Go container downloads the modules and builds it. A second run sends the record.

```sh
cat > sender/main.go <<'EOF'
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"atoom.id/common/call"
	"atoom.id/socket"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"atoom.id/transport/nats"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/truvity/audit/emitter"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	// Keep nothing that is sent while the connection is away: the caller sends it again.
	nc, err := natsgo.Connect("nats://nats:4222", natsgo.ReconnectBufSize(-1))
	check(err)
	defer nc.Close()
	js, err := jetstream.New(nc)
	check(err)
	svc, err := nats.New(nats.Options{
		JetStream: js, Stream: "AUDIT", Subject: "audit.example.events",
		Consumer: "billing-emit", Emitter: emitter.SenderName("billing", "dev"),
	})
	check(err)
	hc, stop := socket.InProcess(svc.Handler())
	defer stop()
	table, err := emitter.NewTable(
		[]emitter.Row{{
			Name: "example.thing.create", Component: "billing", Class: 6003,
			Activities: []emitter.Activity{{ID: 1}},
			Outcomes:   []emitter.Status{emitter.StatusSuccess, emitter.StatusFailure},
		}},
		map[string]string{
			"defs.schema.json":                 `{"$defs":{}}`,
			"example.thing.create.schema.json": `{"type":"object"}`,
		},
	)
	check(err)
	e, err := emitter.New(emitter.Config{
		Product: "example", Release: "1.0.0", Scope: "dev", Component: "billing", Table: table,
		Transport: transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...),
	})
	check(err)
	now := time.Now()
	ev := emitter.Event{
		Action: emitter.Action{Name: "example.thing.create", ClassUID: 6003, ActivityID: 1},
		Status: emitter.StatusSuccess, Caller: "billing", Operation: "CreateThing",
		MessageID: emitter.NewUUIDv7(now), OccurredAt: now,
	}
	check(e.EmitRequired(context.Background(), ev))
	fmt.Println("sent", ev.MessageID)
}
EOF

docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e CGO_ENABLED=0 \
  -v "$PWD/sender:/src" -w /src golang:1.27-bookworm sh -c "
    go mod init example.com/sender &&
    go get github.com/truvity/audit/emitter@v$VERSION atoom.id/transport/nats@v0.48.0 &&
    go mod tidy && go build -o sender ."
docker run --rm --network audit-try -v "$PWD/sender:/src:ro" golang:1.27-bookworm /src/sender
```

The last line of the answer, with your own id:

```text
sent 019a…
```

## 7. Check the log

Copy the log out of the bucket, the checkpoints first and then the tiles, and check the copy ([Verify a log](../runbooks/verify-a-log.md)). In a real check you take the key from somewhere that the writer does not control. Here the writer's own log is enough. The writer signs a checkpoint a little after it takes the record, so the first command waits for it.

```sh
until localaws s3api head-object --bucket example-audit --key audit/main/checkpoint >/dev/null 2>&1
do sleep 5; done
localaws s3 cp --recursive --exclude 'tile/*' s3://example-audit/audit/main/ /copy/
localaws s3 cp --recursive s3://example-audit/audit/main/tile/ /copy/tile/
docker logs audit-try-writer 2>&1 | grep 'the log key' |
  sed 's/.*verifier_key="\{0,1\}\([^" }]*\).*/\1/' > log.vkey

docker run --rm --network none --user "$(id -u):$(id -g)" \
  -v "$PWD/copy:/log:ro" -v "$PWD/log.vkey:/log.vkey:ro" \
  "$AUDIT/audit-writer:$VERSION" verify --key-file /log.vkey \
  --origin audit.example.com/dev/example/audit/main /log
```

The answer, with your own root hash:

```text
ok: audit.example.com/dev/example/audit/main, 2 entries, root …, 2 checkpoints
```

Two entries: your record, and the **seal entry** that closes the batch. [A good log, a changed log](a-log.md) shows what the check says when a bit changed.

## 8. Remove it all

Run this in the directory `audit-try`. It removes the containers, the volumes with the keys, the network and the directory. The downloaded images stay.

```sh
docker rm -f -v $(cat containers.txt)
docker volume rm audit-try-sock audit-try-keys
docker network rm audit-try
cd ..
rm -rf audit-try
```

## What was tested

Every command block of this page was run in this order, as printed here, with the 0.37.0 images on Linux on amd64. Nothing was run against AWS.
