package writerd

import (
	"slices"
	"testing"

	"github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	"github.com/truvity/atoom/blob/s3"
	"github.com/truvity/atoom/blocks/seal"
	"github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
)

// What the host gives the writer fits the ports as atoom ships it (v0.12.0): the generated clients over a socket or atoom's
// in-process transport, and the in-process block and driver themselves.
var (
	_ Keys = sealv1alpha1connect.SealServiceClient(nil)
	_ Keys = (*seal.Block)(nil)
	_ Blob = blobv1alpha1connect.BlobServiceClient(nil)
	_ Blob = (*s3.Service)(nil)
)

// noS3 is an S3 client the driver never calls in this test.
type noS3 struct{ s3.API }

// The host declares the writer's two pointers to its blob driver: blob/s3 takes them as they are, and every other object
// stays write-once.
func TestThePointersAreTheOnesAnS3DriverTakes(t *testing.T) {
	svc, err := s3.New(s3.Options{S3: noS3{}, Bucket: "example", Pointers: Pointers})
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.Pointers(); !slices.Equal(got, []string{"checkpoint", "writer-state"}) {
		t.Fatalf("the driver's pointers are %v", got)
	}
	if statePath != "state/"+Pointers[1] {
		t.Fatalf("the state is %s, which is not a declared pointer", statePath)
	}
}

// A payload that begins with "{" is a bare record and goes on to the checks; one that begins with 0x01 is the envelope of a message
// that carries usage, which this writer refuses with the reason usage (record 0022); any other, an empty one included, is refused as
// canonical.
func TestOnlyABarePayloadGoesOnAndOnlyAnEnvelopeIsUsage(t *testing.T) {
	for payload, want := range map[string]string{`{"a":1}`: "", "{": "", "\x01{}": reasonUsage, "\x01": reasonUsage, " {}": reasonCanonical,
		"": reasonCanonical, "\x02{}": reasonCanonical, "[]": reasonCanonical} {
		got := ""
		if rej := payloadRefusal([]byte(payload)); rej != nil {
			got = rej.Reason
		}
		if got != want {
			t.Errorf("payloadRefusal(%q) = %q, want %q", payload, got, want)
		}
	}
}
