package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"veyra/internal/config"
	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
	"veyra/internal/protocol/veyrapb"
)

// generateSelfSignedCert writes a self-signed certificate and private
// key (PEM-encoded, valid for 127.0.0.1 and ::1) to t.TempDir() and
// returns their paths — just enough of a real X.509 cert for
// tls.LoadX509KeyPair and a TLS handshake to succeed end-to-end in a
// test, not a production-grade cert (no real CA, 1-hour validity).
func generateSelfSignedCert(t *testing.T) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatalf("generating serial: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "veyra-test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("creating certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshaling key: %v", err)
	}

	dir := t.TempDir()
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("writing cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("writing key: %v", err)
	}
	return certPath, keyPath
}

func newTLSTestApp(t *testing.T) (*App, string, int) {
	t.Helper()
	certPath, keyPath := generateSelfSignedCert(t)
	port := freePort(t)
	grpcPort := freePort(t)

	cfg := config.Default()
	cfg.HTTPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	cfg.GRPCAddr = fmt.Sprintf("127.0.0.1:%d", grpcPort)
	cfg.DataDir = t.TempDir()
	cfg.ShutdownTimeout = 5 * time.Second
	cfg.TLSCertFile = certPath
	cfg.TLSKeyFile = keyPath
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate() error: %v", err)
	}

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	app, err := New(cfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return app, fmt.Sprintf("127.0.0.1:%d", port), grpcPort
}

func TestApp_New_RejectsMissingTLSCertFiles(t *testing.T) {
	cfg := config.Default()
	cfg.TLSCertFile = "/nonexistent/cert.pem"
	cfg.TLSKeyFile = "/nonexistent/key.pem"

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	if _, err := New(cfg, logger, reg, tracer); err == nil {
		t.Fatal("New() succeeded with nonexistent TLS cert/key files, want error")
	}
}

func TestApp_HTTP_ServesOverTLSWhenConfigured(t *testing.T) {
	app, httpAddr, _ := newTLSTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-runErr
	})

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 5 * time.Second}

	var resp *http.Response
	var err error
	for i := 0; i < 50; i++ {
		resp, err = client.Get("https://" + httpAddr + "/healthz")
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("GET over TLS failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}

	// Confirm this is a genuine TLS requirement, not merely "TLS also
	// works": a plaintext client talking to the same port must not get
	// the real /healthz response. Go's TLS server actually detects a
	// plaintext HTTP request arriving on a TLS listener and returns a
	// diagnostic "400 client sent an HTTP request to an HTTPS server"
	// over the raw connection (crypto/tls's documented behavior, for a
	// better error than a cryptic handshake failure) rather than
	// simply refusing the connection — so the assertion here is "not
	// the real 200 health response," not "the request necessarily
	// errors."
	plainClient := &http.Client{Timeout: 2 * time.Second}
	plainResp, plainErr := plainClient.Get("http://" + httpAddr + "/healthz")
	if plainErr == nil {
		defer plainResp.Body.Close()
		if plainResp.StatusCode == http.StatusOK {
			t.Error("a plaintext request to a TLS-only port received the real 200 health response")
		}
	}
}

func TestApp_GRPC_ServesOverTLSWhenConfigured(t *testing.T) {
	app, _, grpcPort := newTLSTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-runErr
	})

	grpcAddr := fmt.Sprintf("127.0.0.1:%d", grpcPort)
	tlsCreds := credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})

	var conn *grpc.ClientConn
	var err error
	for i := 0; i < 50; i++ {
		conn, err = grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(tlsCreds))
		if err == nil {
			client := veyrapb.NewVeyraDataClient(conn)
			callCtx, cancelCall := context.WithTimeout(context.Background(), time.Second)
			_, callErr := client.Authenticate(callCtx, &veyrapb.AuthenticateRequest{Database: "app", Username: "nobody", Password: "x"})
			cancelCall()
			// Any response (even an auth failure) proves the TLS
			// handshake and the RPC itself went through; only a
			// transport-level error means TLS isn't actually serving.
			if callErr == nil || !isTransportError(callErr) {
				conn.Close()
				return
			}
			conn.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("could not complete a TLS gRPC call after retrying: %v", err)
}

func TestApp_GRPC_RejectsPlaintextWhenTLSConfigured(t *testing.T) {
	app, _, grpcPort := newTLSTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-runErr
	})

	grpcAddr := fmt.Sprintf("127.0.0.1:%d", grpcPort)
	time.Sleep(300 * time.Millisecond) // let the listener come up

	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient() error: %v", err)
	}
	defer conn.Close()
	client := veyrapb.NewVeyraDataClient(conn)
	callCtx, cancelCall := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelCall()
	_, err = client.Authenticate(callCtx, &veyrapb.AuthenticateRequest{Database: "app", Username: "nobody", Password: "x"})
	if err == nil {
		t.Fatal("a plaintext gRPC call to a TLS-only server unexpectedly succeeded")
	}
}

// isTransportError reports whether err looks like a TLS/transport
// failure (handshake, connection refused, ...) as opposed to a normal
// gRPC application-level status error (Unauthenticated, NotFound, ...),
// which is the whole point of attempting the Authenticate call above.
func isTransportError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "transport:") || strings.Contains(msg, "connection refused") || strings.Contains(msg, "tls:")
}
