// Package node implements the `luncur node` domain: listing, cordon, uncordon,
// drain and the join-command helper.
package node

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	NodeAction(name, action string, force bool, timeoutSec int) error
	ListNodes() ([]client.Node, error)
}

// Service is the node seam the commands talk to.
type Service interface {
	NodeAction(name, action string, force bool, timeoutSec int) error
	ListNodes() ([]client.Node, error)
	JoinInfo(ctx context.Context, ip string) (resolvedIP, token string, err error)
	WaitDrain(name string, timeout time.Duration, onChange func(line string)) (bool, error)
}

type service struct {
	client    func() (Client, error)
	readToken func() (string, error)
	detectIP  func(context.Context) (string, error)
	goos      string
	now       func() time.Time
	sleep     func(time.Duration)
}

// NewService builds the node service from a client factory plus the
// server-local token and IP dependencies used by join-command.
func NewService(
	client func() (Client, error),
	readToken func() (string, error),
	detectIP func(context.Context) (string, error),
) Service {
	return &service{
		client:    client,
		readToken: readToken,
		detectIP:  detectIP,
		goos:      runtime.GOOS,
		now:       time.Now,
		sleep:     time.Sleep,
	}
}

// NodeAction runs cordon, uncordon or drain on a node.
func (s *service) NodeAction(name, action string, force bool, timeoutSec int) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.NodeAction(name, action, force, timeoutSec)
}

// ListNodes returns every cluster node.
func (s *service) ListNodes() ([]client.Node, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListNodes()
}

// JoinInfo reads the node token and, when ip is empty, detects the server IP.
func (s *service) JoinInfo(ctx context.Context, ip string) (string, string, error) {
	if s.goos != "linux" {
		return "", "", fmt.Errorf("luncur node join-command reads the K3s node token and must run on the server machine (linux)")
	}
	token, err := s.readToken()
	if err != nil {
		return "", "", fmt.Errorf("read node token: %w (is this the K3s server machine?)", err)
	}
	if ip == "" {
		ip, err = s.detectIP(ctx)
		if err != nil {
			return "", "", err
		}
	}
	return ip, token, nil
}

// WaitDrain polls drain progress until the drain finishes, fails or times out.
func (s *service) WaitDrain(name string, timeout time.Duration, onChange func(line string)) (bool, error) {
	deadline := s.now().Add(timeout + 2*time.Minute)
	for s.now().Before(deadline) {
		s.sleep(2 * time.Second)
		nodes, err := s.ListNodes()
		if err != nil {
			return false, err
		}
		for _, n := range nodes {
			if n.Name != name || n.Drain == nil {
				continue
			}
			line := fmt.Sprintf("  evicted %d/%d", n.Drain.Evicted, n.Drain.Total)
			for _, b := range n.Drain.Blocked {
				line += "\n  blocked: " + b
			}
			if onChange != nil {
				onChange(line)
			}
			switch n.Drain.State {
			case "done":
				return true, nil
			case "failed":
				return false, fmt.Errorf("drain failed: %s", n.Drain.Error)
			}
		}
	}
	return false, fmt.Errorf("timed out following the drain of %s", name)
}
