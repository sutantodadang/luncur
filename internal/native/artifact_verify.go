package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"time"

	"k8s.io/client-go/dynamic"
)

// MaxArtifactVerificationBytes bounds a single explicit offline verification.
// The caller independently retrieves the bytes with its authorized storage
// client. The Luncur runtime never connects to the artifact destination.
const MaxArtifactVerificationBytes int64 = 1 << 40 // 1 TiB

type ArtifactVerification struct {
	Release ReleaseRef `json:"release"`
	Kind    string     `json:"kind"`
	Bytes   int64      `json:"bytes"`
	SHA256  string     `json:"sha256"`
}

func findArtifact(spec ReleaseSpec, uri string) (ArtifactRef, error) {
	var match ArtifactRef
	for _, a := range spec.Artifacts {
		if a.URI == uri {
			if match.URI != "" {
				return ArtifactRef{}, fmt.Errorf("artifact URI is ambiguous in this Release")
			}
			match = a
		}
	}
	if match.URI == "" {
		return ArtifactRef{}, fmt.Errorf("reviewed artifact URI not found in Release")
	}
	return match, nil
}

type artifactContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r artifactContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// VerifyReleaseArtifact hashes the independently retrieved bytes against a
// uniquely selected checksum in a reviewed, live immutable Release. It
// streams in bounded memory, reads at most maxBytes+1, checks the Release
// identity again after reading, and performs no API write or external fetch.
// This verifies integrity, not authenticity, availability, or signature policy.
func VerifyReleaseArtifact(ctx context.Context, client dynamic.Interface, namespace string, expected ReleaseRef, uri string, in io.Reader, maxBytes int64) (ArtifactVerification, error) {
	if !expected.valid() || uri == "" || in == nil || maxBytes < 1 || maxBytes > MaxArtifactVerificationBytes {
		return ArtifactVerification{}, fmt.Errorf("reviewed Release UID, exact artifact URI, reader and positive bounded byte limit required")
	}
	read := func() (ArtifactRef, error) {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		ref, spec, err := ReadRelease(c, client, namespace, expected.Name)
		if err != nil {
			return ArtifactRef{}, err
		}
		if ref != expected {
			return ArtifactRef{}, fmt.Errorf("release UID changed; review the current identity")
		}
		return findArtifact(spec, uri)
	}
	artifact, err := read()
	if err != nil {
		return ArtifactVerification{}, err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(artifactContextReader{ctx: ctx, reader: in}, maxBytes+1))
	if err != nil {
		return ArtifactVerification{}, fmt.Errorf("read artifact: %w", err)
	}
	if n > maxBytes {
		return ArtifactVerification{}, fmt.Errorf("artifact exceeds reviewed byte limit")
	}
	if err := ctx.Err(); err != nil {
		return ArtifactVerification{}, err
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != artifact.SHA256 {
		return ArtifactVerification{}, fmt.Errorf("artifact checksum mismatch")
	}
	current, err := read()
	if err != nil {
		return ArtifactVerification{}, err
	}
	if current != artifact {
		return ArtifactVerification{}, fmt.Errorf("artifact reference changed during verification")
	}
	return ArtifactVerification{Release: expected, Kind: artifact.Kind, Bytes: n, SHA256: actual}, nil
}
