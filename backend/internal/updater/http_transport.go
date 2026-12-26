package updater

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"muxiaokui-companion/internal/sysproxy"
)

type updateRoutingTransport struct {
	proxyFunc       func(*http.Request) (*url.URL, error)
	directTransport *http.Transport
	proxyTransport  *http.Transport
}

func (t *updateRoutingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := ValidateUpdateURL(req.URL.String()); err != nil {
		return nil, err
	}
	if t.proxyFunc != nil {
		proxyURL, err := t.proxyFunc(req)
		if err != nil {
			return nil, err
		}
		if proxyURL != nil {
			return t.proxyTransport.RoundTrip(req)
		}
	}
	return t.directTransport.RoundTrip(req)
}

func newUpdateRoutingTransport(proxyFunc func(*http.Request) (*url.URL, error)) *updateRoutingTransport {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &updateRoutingTransport{
		proxyFunc: proxyFunc,
		directTransport: &http.Transport{
			ResponseHeaderTimeout: 20 * time.Second,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return dialValidatedPublicAddr(ctx, dialer, network, address)
			},
		},
		proxyTransport: &http.Transport{
			Proxy:                 proxyFunc,
			ResponseHeaderTimeout: 20 * time.Second,
			DialContext:           dialer.DialContext,
		},
	}
}

func dialValidatedPublicAddr(ctx context.Context, dialer *net.Dialer, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, fmt.Errorf("resolve update host %s: %w", host, err)
	}
	var lastErr error
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip.IP)
		if !ok {
			continue
		}
		if err := validateRemoteIP(addr); err != nil {
			return nil, err
		}
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(addr.Unmap().String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no valid public IP address for update host")
}

func newSecureUpdateHTTPClient() *http.Client {
	return &http.Client{
		Transport: newUpdateRoutingTransport(sysproxy.NewProxyFunc(nil, nil)),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if _, err := ValidateUpdateURL(req.URL.String()); err != nil {
				return err
			}
			if len(via) > 0 && strings.EqualFold(via[0].URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return errors.New("refusing HTTPS to HTTP downgrade redirect")
			}
			return nil
		},
	}
}
