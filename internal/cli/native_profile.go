package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/server"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

func loadNativeScopes(path string) ([]server.NativeScope, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var direct []server.NativeScope
	if err := yaml.Unmarshal(raw, &direct); err == nil && len(direct) > 0 {
		return direct, nil
	}
	var wrapped struct {
		Scopes []server.NativeScope `json:"scopes"`
	}
	if err := yaml.Unmarshal(raw, &wrapped); err != nil {
		return nil, fmt.Errorf("decode scope config: %w", err)
	}
	return wrapped.Scopes, nil
}

// runNativeProfileServe serves the stateless dashboard profile without
// opening SQLite, loading the sealer, enabling SSH push, starting certificates,
// backups, migration or embedded controllers.
func runNativeProfileServe(ctx context.Context, listen, kubeconfig, scopeConfig, version, externalIP string) error {
	return runNativeProfileServeWithMetrics(ctx, listen, kubeconfig, scopeConfig, version, externalIP, "")
}

func runNativeProfileServeWithMetrics(ctx context.Context, listen, kubeconfig, scopeConfig, version, externalIP, metricsAddr string) error {
	scopes, err := loadNativeScopes(scopeConfig)
	if err != nil {
		return err
	}
	var kc *kube.Client
	if kubeconfig != "" {
		kc, err = kube.New(kubeconfig)
	} else if _, cfgErr := rest.InClusterConfig(); cfgErr == nil {
		kc, err = kube.New("")
	} else {
		err = fmt.Errorf("kubernetes configuration required for native profile")
	}
	if err != nil {
		return fmt.Errorf("native profile kubernetes client: %w", err)
	}
	reg := metrics.NewRegistry()
	if cfg := kc.RestConfig(); cfg != nil {
		metrics.InstrumentRestConfig(cfg, reg)
	}
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	handler, err := server.NewNativeHandler(server.NativeDeps{
		Kube: kc, Scopes: scopes, Registry: reg, Context: sigCtx, Version: version, ExternalIP: externalIP,
	})
	if err != nil {
		return err
	}
	if metricsAddr != "" {
		go func() {
			if err := metrics.Serve(sigCtx, metricsAddr, reg.Handler()); err != nil && sigCtx.Err() == nil {
				log.Printf("native panel metrics listener: %v", err)
			}
		}()
	}
	srv := &http.Server{
		Addr: listen, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 0, IdleTimeout: 120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("luncur serve native profile listening on %s (no SQLite)", listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		} else {
			errCh <- nil
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
