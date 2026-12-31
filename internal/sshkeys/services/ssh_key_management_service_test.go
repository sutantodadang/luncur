package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/sshkeys/repositories"
	"golang.org/x/crypto/ssh"
)

type fakeSSHKeyRepository struct {
	createdParams []string
	createErr     error
	list          []repositories.SSHKey
	listErr       error
	deleteErr     error
	owner         repositories.User
	ownerErr      error
}

func (f *fakeSSHKeyRepository) Create(_ context.Context, userID int64, name, publicKey, fingerprint string) (repositories.SSHKey, error) {
	f.createdParams = []string{name, publicKey, fingerprint}
	if f.createErr != nil {
		return repositories.SSHKey{}, f.createErr
	}
	return repositories.SSHKey{ID: 5, UserID: userID, Name: name, PublicKey: publicKey, Fingerprint: fingerprint}, nil
}
func (f *fakeSSHKeyRepository) List(context.Context, int64) ([]repositories.SSHKey, error) {
	return f.list, f.listErr
}
func (f *fakeSSHKeyRepository) Delete(context.Context, int64, int64) error { return f.deleteErr }
func (f *fakeSSHKeyRepository) UserByFingerprint(context.Context, string) (repositories.User, error) {
	return f.owner, f.ownerErr
}

func testSSHPublicKey(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(ssh.MarshalAuthorizedKey(signer.PublicKey()))
}

func TestSSHKeyServiceAddValidatesAndNormalizes(t *testing.T) {
	repo := &fakeSSHKeyRepository{}
	svc := NewSSHKeyManagementService(repo)
	pub := testSSHPublicKey(t)
	k, err := svc.Add(context.Background(), 7, "laptop", "  "+pub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k.Fingerprint, "SHA256:") || len(repo.createdParams) != 3 || repo.createdParams[0] != "laptop" || strings.HasPrefix(repo.createdParams[1], " ") {
		t.Fatalf("key=%+v params=%+v", k, repo.createdParams)
	}
	if _, err := svc.Add(context.Background(), 7, "bad", "garbage"); err == nil || !strings.Contains(err.Error(), "invalid public key") {
		t.Fatalf("invalid key error = %v", err)
	}
	repo.createErr = repositories.ErrDuplicate
	if _, err := svc.Add(context.Background(), 7, "dup", pub); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate error = %v", err)
	}
}

func TestSSHKeyServiceListDeleteAndOwner(t *testing.T) {
	repo := &fakeSSHKeyRepository{list: []repositories.SSHKey{{ID: 1}}, deleteErr: repositories.ErrNotFound, ownerErr: repositories.ErrNotFound}
	svc := NewSSHKeyManagementService(repo)
	if list, err := svc.List(context.Background(), 1); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := svc.Delete(context.Background(), 1, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete error = %v", err)
	}
	if _, err := svc.UserForFingerprint(context.Background(), "SHA256:nope"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("owner error = %v", err)
	}
	repo.owner = repositories.User{ID: 9, Email: "a@b.co", Role: "admin"}
	repo.ownerErr = nil
	if u, err := svc.UserForFingerprint(context.Background(), "SHA256:fp"); err != nil || u.ID != 9 {
		t.Fatalf("owner = %+v, %v", u, err)
	}
}
