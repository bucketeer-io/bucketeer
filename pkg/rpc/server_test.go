// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package rpc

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
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	pb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/bucketeer-io/bucketeer/v2/pkg/health"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/test"
)

// certPath and keyPath are the certificate of the test server and its private
// key. testMain generates them for every run of the test binary.
var (
	certPath string
	keyPath  string
)

// panicMessage makes the test handler panic so the server's recovery can be exercised.
const panicMessage = "panic"

type testService struct {
}

func (s *testService) Register(server *grpc.Server) {
	proto.RegisterTestServiceServer(server, s)
}

func (s *testService) Test(ctx context.Context, req *proto.TestRequest) (*proto.TestResponse, error) {
	if req.Message == panicMessage {
		panic("test handler panic")
	}
	return &proto.TestResponse{Message: "test"}, nil
}

type dummyService struct {
}

func (s *dummyService) Register(server *grpc.Server) {
}

type dummyRegisterer struct {
}

func (s *dummyRegisterer) MustRegister(...prometheus.Collector) {

}

func (s *dummyRegisterer) Unregister(prometheus.Collector) bool {
	return true
}

type dummyVerifier struct {
}

func (v *dummyVerifier) VerifyAccessToken(rawAccessToken string) (*token.AccessToken, error) {
	return &token.AccessToken{
		Email: "test@email",
	}, nil
}

func (v *dummyVerifier) VerifyRefreshToken(rawRefreshToken string) (*token.RefreshToken, error) {
	return &token.RefreshToken{
		Email: "test@email",
	}, nil
}

func (v *dummyVerifier) VerifyServiceToken(rawServiceToken string) (*token.ServiceToken, error) {
	return &token.ServiceToken{
		Subject: "test",
	}, nil
}

func (v *dummyVerifier) VerifyDemoCreationToken(rawDemoToken string) (*token.DemoCreationToken, error) {
	return &token.DemoCreationToken{
		Email: "test@email",
	}, nil
}

func (v *dummyVerifier) VerifyDelegatedToken(rawDelegatedToken string) (*token.DelegatedToken, error) {
	return &token.DelegatedToken{
		Claims: token.Claims{Email: "test@email"},
	}, nil
}

type dummyPerRPCCredentials struct {
	Metadata map[string]string
}

func (c dummyPerRPCCredentials) GetRequestMetadata(ctx context.Context, uri ...string) (map[string]string, error) {
	return c.Metadata, nil
}

func (c dummyPerRPCCredentials) RequireTransportSecurity() bool {
	return true
}

func newServer(ctx context.Context) *Server {
	logger := zap.NewExample()
	healthChecker := health.NewGrpcChecker()
	// Start the health checker's periodic check loop
	// This ensures the health status is updated from Unhealthy to Healthy
	go healthChecker.Run(ctx)
	server := NewServer(
		&testService{},
		certPath,
		keyPath,
		"test-server",
		WithService(healthChecker),
		WithVerifier(&dummyVerifier{}),
		WithMetrics(&dummyRegisterer{}),
		WithLogger(logger),
		WithPort(4443),
		WithHandler("/health", healthChecker),
	)
	return server
}

func newRPCClient(t *testing.T, rpcCreds credentials.PerRPCCredentials) proto.TestServiceClient {
	creds, err := credentials.NewClientTLSFromFile(certPath, "localhost")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.Dial("localhost:4443",
		grpc.WithBlock(),
		grpc.WithTransportCredentials(creds),
		grpc.WithTimeout(5*time.Second),
		grpc.WithPerRPCCredentials(rpcCreds),
	)
	if err != nil {
		t.Fatal(err)
	}
	return proto.NewTestServiceClient(conn)
}

func newHealthClient(t *testing.T) pb.HealthClient {
	creds, err := credentials.NewClientTLSFromFile(certPath, "localhost")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.Dial("localhost:4443",
		grpc.WithBlock(),
		grpc.WithTransportCredentials(creds),
		grpc.WithTimeout(5*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	return pb.NewHealthClient(conn)
}

func TestGRPCHealthHandler(t *testing.T) {
	client := newHealthClient(t)
	resp, err := client.Check(context.TODO(), &pb.HealthCheckRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// Health checker with no checks should be healthy (SERVING) after initialization
	if resp.Status != pb.HealthCheckResponse_SERVING {
		t.Fatalf("Expected SERVING, got %v", resp)
	}
}

func newHTTPClient() *http.Client {
	/*
	 ** Better to do it like net/http/httptest:
	 ** https://golang.org/pkg/crypto/tls/#example_Dial
	 ** certpool := x509.NewCertPool()
	 ** certpool.AddCert(s.certificate)
	 ** s.client.Transport = &http.Transport{
	 **   TLSClientConfig: &tls.Config{
	 **     RootCAs: certpool,
	 ** }}
	 */
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		Timeout: 5 * time.Second,
	}
}

func TestHTTPHealthHandler(t *testing.T) {
	client := newHTTPClient()
	resp, err := client.Get("https://localhost:4443/health")
	if err != nil {
		t.Fatal(err)
	}
	// Health checker with no checks should be healthy (200 OK)
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp)
	}
}

func TestRPCHandlerOK(t *testing.T) {
	client := newRPCClient(t, &dummyPerRPCCredentials{
		Metadata: map[string]string{
			"authorization": "bearer dummy-token",
		},
	})
	resp, err := client.Test(context.TODO(), &proto.TestRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != "test" {
		t.Fatal(resp)
	}
}

func TestRPCHandlerUnauthenticated(t *testing.T) {
	client := newRPCClient(t, &dummyPerRPCCredentials{})
	_, err := client.Test(context.TODO(), &proto.TestRequest{})
	if err == nil {
		t.Fatal("expected an error")
	}
	status, ok := status.FromError(err)
	if !ok {
		t.FailNow()
	}
	if status.Code() != codes.Unauthenticated {
		t.Fatal("code should be Unauthenticated")
	}
}

func TestRPCHandlerRecoversFromPanic(t *testing.T) {
	client := newRPCClient(t, &dummyPerRPCCredentials{
		Metadata: map[string]string{
			"authorization": "bearer dummy-token",
		},
	})
	_, err := client.Test(context.TODO(), &proto.TestRequest{Message: panicMessage})
	if err == nil {
		t.Fatal("expected an error")
	}
	st, ok := status.FromError(err)
	if !ok {
		t.FailNow()
	}
	if st.Code() != codes.Internal {
		t.Fatalf("code should be Internal, got %s", st.Code())
	}
	// The server must keep serving requests after a handler panicked.
	resp, err := client.Test(context.TODO(), &proto.TestRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message != "test" {
		t.Fatal(resp)
	}
}

func TestMain(m *testing.M) {
	// Because os.Exit doesn't return, we need to call defer in separated function.
	code := testMain(m)
	os.Exit(code)
}

func testMain(m *testing.M) int {
	// The server is shared by every test, so its certificate cannot live in
	// the t.TempDir() of one of them, and testing.M has no TempDir.
	dir, err := os.MkdirTemp("", "rpc-server-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to create the certificate directory:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	certPath, keyPath, err = writeSelfSignedCert(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to generate the server certificate:", err)
		return 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := newServer(ctx)
	defer server.Stop(time.Second)
	go server.Run()
	waitForServer()
	// Give the health checker time to run its first check cycle
	// The health checker starts as Unhealthy and needs at least one check to become Healthy
	time.Sleep(100 * time.Millisecond)
	return m.Run()
}

func waitForServer() {
	client := newHTTPClient()
	for {
		resp, err := client.Get("https://localhost:4443")
		if err == nil {
			resp.Body.Close()
			return
		}
	}
}

// writeSelfSignedCert generates a private key and a self-signed certificate
// for localhost that is valid for one hour, writes them as PEM files into
// dir, and returns their paths. Do not commit a server key to the repository
// instead, not even one that is only used by tests.
func writeSelfSignedCert(dir string) (certFile, keyFile string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	certFile = filepath.Join(dir, "server.crt")
	keyFile = filepath.Join(dir, "server.key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
		return "", "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		return "", "", err
	}
	return certFile, keyFile, nil
}
