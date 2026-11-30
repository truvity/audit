package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha512"
	"crypto/x509"
	"fmt"
	"slices"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/truvity/atoom/key/signature"
)

// kmsAPI is the part of the KMS client that sign uses: the public key of a key, and Sign over a digest. *kms.Client is one; a test gives
// an in-memory P-384 signer.
type kmsAPI interface {
	GetPublicKey(ctx context.Context, in *kms.GetPublicKeyInput, opts ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error)
	Sign(ctx context.Context, in *kms.SignInput, opts ...func(*kms.Options)) (*kms.SignOutput, error)
}

// newKMS makes the KMS client from the AWS SDK's default chain (the profile, the region and the credentials); a test replaces it, so
// that no test reaches AWS.
var newKMS = func(ctx context.Context) (kmsAPI, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	return kms.NewFromConfig(cfg), nil
}

// publicKey is the P-384 public key of a KMS key that signs with ECDSA_SHA_384; any other key is refused. name is the flag that named
// the key, for the error, which never quotes the key.
func publicKey(ctx context.Context, api kmsAPI, keyID, name string) (*ecdsa.PublicKey, error) {
	out, err := api.GetPublicKey(ctx, &kms.GetPublicKeyInput{KeyId: &keyID})
	if err != nil {
		return nil, fmt.Errorf("the public key of %s: %w", name, err)
	}
	notOne := fmt.Errorf("%s: not an ECC_NIST_P384 key for SIGN_VERIFY with ECDSA_SHA_384", name)
	if out.KeySpec != types.KeySpecEccNistP384 || out.KeyUsage != types.KeyUsageTypeSignVerify ||
		!slices.Contains(out.SigningAlgorithms, types.SigningAlgorithmSpecEcdsaSha384) {
		return nil, notOne
	}
	k, err := x509.ParsePKIXPublicKey(out.PublicKey)
	if err != nil {
		return nil, notOne
	}
	pub, ok := k.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P384() {
		return nil, notOne
	}
	return pub, nil
}

// signDigest signs the SHA-384 of input with the KMS key: Sign with the digest and ECDSA_SHA_384, the DER signature converted to the
// r||s of a JWS (RFC 7518, section 3.4).
func signDigest(ctx context.Context, api kmsAPI, keyID, name string, input []byte) ([]byte, error) {
	digest := sha512.Sum384(input)
	out, err := api.Sign(ctx, &kms.SignInput{
		KeyId: &keyID, Message: digest[:], MessageType: types.MessageTypeDigest, SigningAlgorithm: types.SigningAlgorithmSpecEcdsaSha384,
	})
	if err != nil {
		return nil, fmt.Errorf("sign with %s: %w", name, err)
	}
	raw, err := signature.DERToRaw(signature.ES384, out.Signature)
	if err != nil {
		return nil, fmt.Errorf("%w: sign with %s: %w", errRefused, name, err)
	}
	return raw, nil
}
