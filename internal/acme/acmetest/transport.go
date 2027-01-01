package acmetest

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
)

// ChallengeTransport routes self-checks to the fixture while preserving the requested host and path.
func ChallengeTransport(srv *httptest.Server) http.RoundTripper {
	return &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}}
}
