package acme

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// HTTP01Solver publishes the token, then waits for the public route to serve it.
type HTTP01Solver struct {
	Challenges        *Challenges
	Transport         http.RoundTripper // optional test transport
	Timeout, Interval time.Duration
}

func (s HTTP01Solver) Type() string { return "http-01" }

var errNonPublic = errors.New("HTTP-01 target is not a public address")

// Check each actual dial target after resolution, including redirected requests.
// No environment proxy or second DNS lookup can bypass this check.
func publicChallengeAddress(_, address string, _ syscall.RawConn) error {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil {
		return errNonPublic
	}
	ip := endpoint.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) || netip.MustParsePrefix("0.0.0.0/8").Contains(ip) ||
		netip.MustParsePrefix("240.0.0.0/4").Contains(ip) || netip.MustParsePrefix("64:ff9b::/96").Contains(ip) {
		return errNonPublic
	}
	return nil
}

func (s HTTP01Solver) Setup(ctx context.Context, domain, token, keyAuth string) (func(), error) {
	if domain == "" || strings.ContainsAny(domain, "/:@?#%\\") || token == "" || strings.ContainsAny(token, "/\\?#") {
		return nil, errors.New("invalid HTTP-01 target")
	}
	s.Challenges.Put(token, keyAuth)
	cleanup := func() { s.Challenges.Delete(token) }
	if err := s.wait(ctx, domain, token, keyAuth); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

func (s HTTP01Solver) wait(ctx context.Context, domain, token, keyAuth string) error {
	if s.Timeout == 0 {
		s.Timeout = 90 * time.Second
	}
	if s.Interval == 0 {
		s.Interval = 2 * time.Second
	}
	if s.Transport == nil {
		dialer := &net.Dialer{Control: publicChallengeAddress}
		s.Transport = &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10}
	}
	target := url.URL{Scheme: "http", Host: domain, Path: ChallengePath + token}
	client := &http.Client{Transport: s.Transport, Timeout: 5 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Allow a same-host HTTPS upgrade without following arbitrary redirects.
		if len(via) != 1 || req.URL.Scheme != "https" || req.URL.Hostname() != domain || req.URL.User != nil ||
			(req.URL.Port() != "" && req.URL.Port() != "443") || req.URL.Path != target.Path {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	for {
		err := checkHTTP01(ctx, client, target.String(), keyAuth)
		if err == nil || errors.Is(err, errNonPublic) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("HTTP-01 self-check for %s failed (%v): %w", domain, err, ctx.Err())
		case <-time.After(s.Interval):
		}
	}
}

func checkHTTP01(ctx context.Context, client *http.Client, target, keyAuth string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		// A URL error includes the challenge token. Keep it out of persistent errors.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errNonPublic) {
			return errNonPublic
		}
		return errors.New("challenge URL unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(keyAuth))+1))
	if err != nil || string(body) != keyAuth {
		return errors.New("unexpected challenge response")
	}
	return nil
}
