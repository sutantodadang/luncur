package repositories

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type S3ArtifactRepository struct {
	BaseURL  string
	Client   *http.Client
	MaxBytes int64
}

func (r *S3ArtifactRepository) Fetch(ctx context.Context, release, artifact string, dst io.Writer) error {
	if !strings.HasPrefix(r.BaseURL, "https://") || release == "" || artifact == "" {
		return fmt.Errorf("trusted artifact provider configuration required")
	}
	if strings.ContainsAny(release+artifact, "/\\?#") {
		return fmt.Errorf("invalid artifact reference")
	}
	u := strings.TrimSuffix(r.BaseURL, "/") + "/" + release + "/" + artifact
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("artifact provider status %d", resp.StatusCode)
	}
	limit := r.MaxBytes
	if limit <= 0 {
		limit = 64 << 20
	}
	if resp.ContentLength > limit {
		return fmt.Errorf("artifact exceeds size limit")
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit))
	if err != nil {
		return err
	}
	if n == limit {
		var probe [1]byte
		read, readErr := resp.Body.Read(probe[:])
		if read > 0 {
			return fmt.Errorf("artifact exceeds size limit")
		}
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
	}
	return nil
}

func VerifyArtifact(data []byte, wantSHA string) error {
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), wantSHA) {
		return fmt.Errorf("artifact checksum mismatch")
	}
	return nil
}
