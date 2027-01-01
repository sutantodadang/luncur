package services

import (
	"errors"
	"testing"
	"testing/fstest"
)

func newTestService() *StaticAssetService {
	return NewService(Dependencies{Assets: fstest.MapFS{
		"static/app.css":             {Data: []byte("body{}")},
		"static/htmx.min.js":         {Data: []byte("console.log(1)")},
		"static/plex-sans-400.woff2": {Data: []byte("font")},
		"static/readme.txt":          {Data: []byte("nope")},
	}})
}

func TestAssetLookupContentTypeAndCachePolicy(t *testing.T) {
	svc := newTestService()

	cases := []struct {
		name string
		ct   string
		body string
	}{
		{"app.css", "text/css; charset=utf-8", "body{}"},
		{"htmx.min.js", "text/javascript; charset=utf-8", "console.log(1)"},
		{"plex-sans-400.woff2", "font/woff2", "font"},
	}
	for _, tc := range cases {
		a, err := svc.Asset(tc.name)
		if err != nil {
			t.Fatalf("Asset(%q): %v", tc.name, err)
		}
		if a.ContentType != tc.ct || string(a.Data) != tc.body || a.CacheControl != CacheControl || a.ETag == "" {
			t.Fatalf("Asset(%q) = %+v", tc.name, a)
		}
	}

	for _, bad := range []string{"", "../app.css", "sub/app.css", "readme.txt", "missing.css"} {
		if _, err := svc.Asset(bad); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Asset(%q) err = %v, want ErrNotFound", bad, err)
		}
	}

	if _, err := NewService(Dependencies{}).Asset("app.css"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nil FS err = %v", err)
	}
}

func TestAssetETagAndHash(t *testing.T) {
	svc := newTestService()
	a, err := svc.Asset("app.css")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := svc.Asset("app.css")
	if a.ETag != b.ETag {
		t.Fatalf("etag not stable: %q vs %q", a.ETag, b.ETag)
	}
	if h := svc.Hash(); len(h) != 12 || h != svc.Hash() {
		t.Fatalf("Hash() = %q", h)
	}
	other := NewService(Dependencies{
		Assets:    fstest.MapFS{"static/app.css": {Data: []byte("other")}},
		HashFiles: []string{"app.css"},
	})
	if other.Hash() == svc.Hash() {
		t.Fatal("hash should differ for different content")
	}
}
