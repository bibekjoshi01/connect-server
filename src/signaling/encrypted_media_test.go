package signaling

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func endpointCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal("test endpoint key generation")
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Connect test endpoint"}, DNSNames: []string{"connect-peer"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal("test endpoint certificate")
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// Exercise a real endpoint TLS handshake through both authenticated Go media
// sockets. The relay never participates in that handshake or receives its keys.
func TestMutualEndpointTLSWorksThroughOpaqueRelay(t *testing.T) {
	f, a, b, ta, tb, id := acceptedCall(t)
	ma, mb := openMedia(t, f, ta, id), openMedia(t, f, tb, id)
	wantCall(t, a, "connected", "outgoing", "9876543210")
	wantCall(t, b, "connected", "incoming", "0123456789")
	if read(t, ma).Type != "ready" || read(t, mb).Type != "ready" {
		t.Fatal("relay pair not ready")
	}
	caller, trustCaller := endpointCertificate(t)
	callee, trustCallee := endpointCertificate(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	client := tls.Client(websocket.NetConn(ctx, ma, websocket.MessageBinary), &tls.Config{Certificates: []tls.Certificate{caller}, RootCAs: trustCallee, ServerName: "connect-peer", MinVersion: tls.VersionTLS13})
	server := tls.Server(websocket.NetConn(ctx, mb, websocket.MessageBinary), &tls.Config{Certificates: []tls.Certificate{callee}, ClientCAs: trustCaller, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13})
	defer client.Close()
	defer server.Close()
	result := make(chan error, 1)
	go func() { result <- server.HandshakeContext(ctx) }()
	if err := client.HandshakeContext(ctx); err != nil {
		t.Fatal("client endpoint TLS handshake", err)
	}
	if err := <-result; err != nil {
		t.Fatal("server endpoint TLS handshake", err)
	}
	if client.ConnectionState().Version != tls.VersionTLS13 || len(server.ConnectionState().PeerCertificates) != 1 {
		t.Fatal("endpoint TLS not mutually authenticated")
	}
	want := bytes.Repeat([]byte{21}, 92)
	go func() {
		got := make([]byte, len(want))
		if _, err := io.ReadFull(server, got); err != nil {
			result <- err
			return
		}
		if !bytes.Equal(got, want) {
			result <- io.ErrUnexpectedEOF
			return
		}
		_, err := server.Write(got)
		result <- err
	}()
	if _, err := client.Write(want); err != nil {
		t.Fatal("write protected test audio", err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(got, want) {
		t.Fatal("protected round trip failed", err)
	}
	if err := <-result; err != nil {
		t.Fatal("protected reverse media failed", err)
	}
}
