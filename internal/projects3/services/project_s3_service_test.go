package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/projects3/repositories"
)

type fakeProjectS3Repo struct {
	saved     *repositories.ProjectS3
	saveCalls int
	saveErr   error
	getID     int64
	getOut    repositories.ProjectS3
	getErr    error
	delID     int64
	delErr    error
}

func (f *fakeProjectS3Repo) Save(_ context.Context, c repositories.ProjectS3) error {
	f.saveCalls++
	f.saved = &c
	return f.saveErr
}

func (f *fakeProjectS3Repo) Get(_ context.Context, projectID int64) (repositories.ProjectS3, error) {
	f.getID = projectID
	return f.getOut, f.getErr
}

func (f *fakeProjectS3Repo) Delete(_ context.Context, projectID int64) error {
	f.delID = projectID
	return f.delErr
}

func TestSetProjectS3ValidatesBeforePersisting(t *testing.T) {
	repo := &fakeProjectS3Repo{}
	svc := NewService(repo)
	ctx := context.Background()

	cases := []struct {
		cfg  repositories.ProjectS3
		want string
	}{
		{repositories.ProjectS3{ProjectID: 1}, "endpoint and bucket are required"},
		{repositories.ProjectS3{ProjectID: 1, Endpoint: "https://s3.example.com"}, "endpoint and bucket are required"},
		{repositories.ProjectS3{ProjectID: 1, Endpoint: "https://s3.example.com", Bucket: "models"}, "access key and secret key are required"},
		{repositories.ProjectS3{ProjectID: 1, Endpoint: "https://s3.example.com", Bucket: "models", AccessKeyEnc: []byte("ak")}, "access key and secret key are required"},
	}
	for _, c := range cases {
		err := svc.SetProjectS3(ctx, c.cfg)
		if err == nil || err.Error() != c.want {
			t.Errorf("SetProjectS3(%+v) = %v, want %q", c.cfg, err, c.want)
		}
	}
	if repo.saveCalls != 0 {
		t.Fatalf("invalid config reached repo %d times", repo.saveCalls)
	}

	good := repositories.ProjectS3{
		ProjectID: 7, Endpoint: "https://s3.example.com", Region: "eu-1", Bucket: "models",
		AccessKeyEnc: []byte("ak"), SecretKeyEnc: []byte("sk"),
	}
	if err := svc.SetProjectS3(ctx, good); err != nil {
		t.Fatal(err)
	}
	if repo.saveCalls != 1 || repo.saved == nil || repo.saved.Bucket != "models" || repo.saved.ProjectID != 7 {
		t.Fatalf("save delegation = %+v", repo.saved)
	}
}

func TestProjectS3DelegatesAndPropagatesErrors(t *testing.T) {
	repo := &fakeProjectS3Repo{
		getOut: repositories.ProjectS3{ProjectID: 3, Bucket: "b"},
		getErr: repositories.ErrNotFound,
		delErr: errors.New("boom"),
	}
	svc := NewService(repo)
	ctx := context.Background()

	got, err := svc.GetProjectS3(ctx, 42)
	if !errors.Is(err, repositories.ErrNotFound) || repo.getID != 42 || got.Bucket != "b" {
		t.Fatalf("get = %+v, %v; id=%d", got, err, repo.getID)
	}
	if err := svc.DeleteProjectS3(ctx, 9); err == nil || err.Error() != "boom" || repo.delID != 9 {
		t.Fatalf("delete = %v; id=%d", err, repo.delID)
	}

	boom := errors.New("save boom")
	repo.saveErr = boom
	if err := svc.SetProjectS3(ctx, repositories.ProjectS3{
		ProjectID: 1, Endpoint: "e", Bucket: "b",
		AccessKeyEnc: []byte("ak"), SecretKeyEnc: []byte("sk"),
	}); !errors.Is(err, boom) {
		t.Fatalf("save err = %v, want boom", err)
	}
}
