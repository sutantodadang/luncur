// Package services contains embedded UI asset lookup, hashing and cache policy.
package services

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"strings"
	"sync"
)

var ErrNotFound = errors.New("static asset not found")

const CacheControl = "public, max-age=86400"

var staticContentType = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".woff2": "font/woff2",
}

var defaultHashFiles = []string{"app.css", "htmx.min.js", "settings-secrets.js", "responsive.css", "dashboard.js"}

type Dependencies struct {
	Assets    fs.FS
	HashFiles []string
}

type Asset struct {
	Name         string
	ContentType  string
	CacheControl string
	ETag         string
	Data         []byte
}

type Service interface {
	Asset(name string) (Asset, error)
	Hash() string
}

type StaticAssetService struct {
	deps     Dependencies
	hashOnce sync.Once
	hashVal  string
}

func NewService(deps Dependencies) *StaticAssetService {
	if deps.HashFiles == nil {
		deps.HashFiles = defaultHashFiles
	}
	return &StaticAssetService{deps: deps}
}

// Asset validates name as a single path segment with a known extension and
// reads it from the injected static FS.
func (s *StaticAssetService) Asset(name string) (Asset, error) {
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") || s.deps.Assets == nil {
		return Asset{}, ErrNotFound
	}
	ct, ok := staticContentType[strings.ToLower(path.Ext(name))]
	if !ok {
		return Asset{}, ErrNotFound
	}
	data, err := fs.ReadFile(s.deps.Assets, "static/"+name)
	if err != nil {
		return Asset{}, ErrNotFound
	}
	sum := sha256.Sum256(data)
	return Asset{
		Name:         name,
		ContentType:  ct,
		CacheControl: CacheControl,
		ETag:         `"` + hex.EncodeToString(sum[:])[:16] + `"`,
		Data:         data,
	}, nil
}

// Hash returns a stable 12-char cache-buster for the configured assets.
func (s *StaticAssetService) Hash() string {
	s.hashOnce.Do(func() {
		hash := sha256.New()
		for _, name := range s.deps.HashFiles {
			data, _ := fs.ReadFile(s.deps.Assets, "static/"+name)
			hash.Write(data)
		}
		s.hashVal = hex.EncodeToString(hash.Sum(nil))[:12]
	})
	return s.hashVal
}
