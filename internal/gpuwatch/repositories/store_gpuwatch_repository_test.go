package repositories

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
)

func TestStoreGPUWatchRepositoryUnavailablePaths(t *testing.T) {
	r := NewStoreGPUWatchRepository(nil, nil, nil)
	ctx := context.Background()

	if _, err := r.ListNodes(ctx); !errors.Is(err, ErrKubeUnavailable) {
		t.Fatalf("ListNodes err = %v, want ErrKubeUnavailable", err)
	}
	if err := r.ApplyGPUObjects(ctx, "luncur-system", nil); !errors.Is(err, ErrKubeUnavailable) {
		t.Fatalf("ApplyGPUObjects err = %v, want ErrKubeUnavailable", err)
	}
	if _, _, err := r.GPUBusyNodes(ctx, time.Minute); !errors.Is(err, ErrKubeUnavailable) {
		t.Fatalf("GPUBusyNodes err = %v, want ErrKubeUnavailable", err)
	}
	if err := r.DestroyGPUInstance(ctx, store.GPUInstance{Provider: "vastai"}); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("DestroyGPUInstance err = %v, want ErrProviderUnavailable", err)
	}
	objs, err := r.RenderGPUObjects("luncur-system")
	if err != nil || len(objs) != 2 {
		t.Fatalf("RenderGPUObjects = %d objs, err %v; want 2, nil", len(objs), err)
	}
}
