// Package sshkey implements the `luncur ssh-key` domain: register, list and
// remove SSH public keys for git push.
package sshkey

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	AddSSHKey(name, publicKey string) (string, error)
	ListSSHKeys() ([]client.SSHKeyInfo, error)
	DeleteSSHKey(id int64) error
}

// Service is the ssh-key seam the commands talk to.
type Service interface {
	Add(path, name string) (string, string, error)
	List() ([]client.SSHKeyInfo, error)
	Remove(id int64) error
}

type service struct {
	client      func() (Client, error)
	resolvePath func() (string, error)
	readFile    func(string) ([]byte, error)
	hostname    func() (string, error)
}

// NewService builds the ssh-key service from a client factory and local key
// resolution hooks.
func NewService(
	client func() (Client, error),
	resolvePath func() (string, error),
	readFile func(string) ([]byte, error),
	hostname func() (string, error),
) Service {
	return &service{client: client, resolvePath: resolvePath, readFile: readFile, hostname: hostname}
}

// DefaultPubKeyPath returns the first standard public key found in ~/.ssh.
func DefaultPubKeyPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	for _, name := range []string{"id_ed25519.pub", "id_rsa.pub", "id_ecdsa.pub"} {
		p := filepath.Join(home, ".ssh", name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("no public key found in ~/.ssh (looked for id_ed25519.pub, id_rsa.pub, id_ecdsa.pub); pass a path explicitly")
}

// Add registers a public key, resolving the default path and name when empty.
func (s *service) Add(path, name string) (string, string, error) {
	c, err := s.client()
	if err != nil {
		return "", "", err
	}
	if path == "" {
		if path, err = s.resolvePath(); err != nil {
			return "", "", err
		}
	}
	b, err := s.readFile(path)
	if err != nil {
		return "", "", err
	}
	if name == "" {
		if h, err := s.hostname(); err == nil {
			name = h
		} else {
			name = "key"
		}
	}
	fp, err := c.AddSSHKey(name, string(b))
	if err != nil {
		return "", "", err
	}
	return name, fp, nil
}

// List returns registered public keys.
func (s *service) List() ([]client.SSHKeyInfo, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.ListSSHKeys()
}

// Remove deletes a registered public key by id.
func (s *service) Remove(id int64) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.DeleteSSHKey(id)
}
