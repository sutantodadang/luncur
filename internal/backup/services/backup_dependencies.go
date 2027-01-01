package services

import (
	"context"
	"io"
	"time"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
)

type PodExecutor interface {
	ExecPod(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) error
}

type SecretReader interface {
	ReadSecret(key string) (string, error)
}

type Dependencies struct {
	Repository    repositories.BackupRepository
	Data          repositories.DataRepository
	Pod           func() PodExecutor
	Secrets       SecretReader
	DataDir       string
	SecretKeyPath string
	Now           func() time.Time
}
