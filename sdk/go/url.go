// Package veyra is Veyra's Go SDK: an idiomatic client for the
// data-plane gRPC protocol defined in internal/protocol/veyra.proto,
// per docs/API_AND_SDK_SPEC.md §7. It depends only on
// internal/protocol (generated types + the document/filter
// conversion helpers) and the standard library plus grpc-go — never
// on internal/engine directly, so this package is usable exactly the
// way any other client of veyra-server would be.
package veyra

import (
	"fmt"
	"net/url"
	"strings"
)

// ConnectionInfo is a parsed veyra:// connection URL, per
// docs/API_AND_SDK_SPEC.md §2:
//
//	veyra://[username:password@]host[:port]/database[?param=value]
type ConnectionInfo struct {
	Host     string
	Database string
	Username string // from the URL, if present; overridden by WithCredentials
	Password string
	TLS      bool
}

// DefaultPort is used when the connection URL omits one.
const DefaultPort = "7000"

// ParseConnectionURL parses rawURL into a ConnectionInfo.
func ParseConnectionURL(rawURL string) (ConnectionInfo, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ConnectionInfo{}, fmt.Errorf("veyra: invalid connection URL: %w", err)
	}
	if u.Scheme != "veyra" {
		return ConnectionInfo{}, fmt.Errorf("veyra: unsupported scheme %q (want \"veyra\")", u.Scheme)
	}
	host := u.Host
	if host == "" {
		return ConnectionInfo{}, fmt.Errorf("veyra: connection URL has no host")
	}
	if !strings.Contains(host, ":") {
		host += ":" + DefaultPort
	}

	database := strings.TrimPrefix(u.Path, "/")
	if database == "" {
		return ConnectionInfo{}, fmt.Errorf("veyra: connection URL must specify a database path, e.g. veyra://host:7000/mydb")
	}

	info := ConnectionInfo{Host: host, Database: database}
	if u.User != nil {
		info.Username = u.User.Username()
		info.Password, _ = u.User.Password()
	}

	// TLS defaults to true for any non-loopback host, per
	// docs/API_AND_SDK_SPEC.md §2; explicit tls=false/true overrides.
	tlsParam := u.Query().Get("tls")
	switch tlsParam {
	case "false":
		info.TLS = false
	case "true":
		info.TLS = true
	default:
		info.TLS = !isLoopbackHost(host)
	}

	return info, nil
}

func isLoopbackHost(hostport string) bool {
	h := hostport
	if idx := strings.LastIndex(hostport, ":"); idx >= 0 {
		h = hostport[:idx]
	}
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
