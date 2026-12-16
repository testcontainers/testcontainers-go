package core

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// writePEM writes a single PEM block to path.
func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600))
}

// newMutualTLSDocker starts a fake Docker daemon that only accepts clients
// presenting a certificate signed by its CA, like dockerd with --tlsverify.
// It writes ca.pem, cert.pem and key.pem for a valid client into certDir and
// returns the daemon's tcp:// host.
func newMutualTLSDocker(t *testing.T, certDir string) string {
	t.Helper()

	newKey := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		return k
	}
	sign := func(tmpl, parent *x509.Certificate, pub, signer any) *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
		require.NoError(t, err)
		c, err := x509.ParseCertificate(der)
		require.NoError(t, err)
		return c
	}
	notAfter := time.Now().Add(time.Hour)

	caKey := newKey()
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: notAfter,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	ca := sign(caTmpl, caTmpl, &caKey.PublicKey, caKey)

	srvKey := newKey()
	srv := sign(&x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "daemon"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: notAfter,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage:    x509.KeyUsageDigitalSignature,
	}, ca, &srvKey.PublicKey, caKey)

	cliKey := newKey()
	cli := sign(&x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "client"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: notAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		KeyUsage:    x509.KeyUsageDigitalSignature,
	}, ca, &cliKey.PublicKey, caKey)

	cliKeyDER, err := x509.MarshalECPrivateKey(cliKey)
	require.NoError(t, err)
	writePEM(t, filepath.Join(certDir, "ca.pem"), "CERTIFICATE", ca.Raw)
	writePEM(t, filepath.Join(certDir, "cert.pem"), "CERTIFICATE", cli.Raw)
	writePEM(t, filepath.Join(certDir, "key.pem"), "EC PRIVATE KEY", cliKeyDER)

	pool := x509.NewCertPool()
	pool.AddCert(ca)

	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"OperatingSystem":"fake"}`))
	}))
	daemon.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{srv.Raw}, PrivateKey: srvKey}},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
	daemon.StartTLS()
	t.Cleanup(daemon.Close)

	return TCPSchema + daemon.Listener.Addr().String()
}

// A tc.host that requires mutual TLS must be accepted when the properties file
// supplies the client certificate through docker.tls.verify and docker.cert.path.
// NewClient already uses those properties; the discovery check must as well, or
// discovery silently falls through to the next candidate (e.g. a local socket).
func TestExtractDockerHost_TLSFromProperties(t *testing.T) {
	isolateRuntimeRegistry(t)
	require.NoError(t, SelectRuntime("docker"))
	setupDockerHostNotFound(t)
	setupDockerSocketNotFound(t)
	setupRootlessNotFound(t)
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_CONTEXT", "")

	certDir := t.TempDir()
	host := newMutualTLSDocker(t, certDir)

	setupTestcontainersProperties(t,
		"tc.host="+host+"\ndocker.tls.verify=1\ndocker.cert.path="+filepath.ToSlash(certDir)+"\n")
	// setupTestcontainersProperties replaces HOME; keep the Docker CLI config
	// (and so any current context) out of the way too.
	t.Setenv("DOCKER_CONFIG", t.TempDir())

	got, err := extractDockerHost(context.Background())
	require.NoError(t, err)
	require.Equal(t, host, got)
}
