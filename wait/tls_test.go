package wait_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/stretchr/testify/require"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	serverName         = "127.0.0.1"
	caFilename         = "/tmp/ca.pem"
	clientCertFilename = "/tmp/cert.crt"
	clientKeyFilename  = "/tmp/cert.key"
)

var (
	//go:embed testdata/cert.crt
	certBytes []byte

	//go:embed testdata/cert.key
	keyBytes []byte
)

// testForTLSCert creates a new CertStrategy for testing.
func testForTLSCert() *wait.TLSStrategy {
	return wait.ForTLSCert(clientCertFilename, clientKeyFilename).
		WithRootCAs(caFilename).
		WithServerName(serverName).
		WithStartupTimeout(time.Millisecond * 50).
		WithPollInterval(time.Millisecond)
}

func TestForCert(t *testing.T) {
	errNotFound := errdefs.ErrNotFound.WithMessage("file not found")
	ctx := context.Background()

	t.Run("ca-not-found", func(t *testing.T) {
		target := newRunningTarget()
		target.EXPECT().CopyFileFromContainer(anyContext, caFilename).Return(nil, errNotFound)
		err := testForTLSCert().WaitUntilReady(ctx, target)
		require.EqualError(t, err, context.DeadlineExceeded.Error())
	})

	t.Run("cert-not-found", func(t *testing.T) {
		target := newRunningTarget()
		caFile := io.NopCloser(bytes.NewBuffer(caBytes))
		target.EXPECT().CopyFileFromContainer(anyContext, caFilename).Return(caFile, nil)
		target.EXPECT().CopyFileFromContainer(anyContext, clientCertFilename).Return(nil, errNotFound)
		err := testForTLSCert().WaitUntilReady(ctx, target)
		require.EqualError(t, err, context.DeadlineExceeded.Error())
	})

	t.Run("key-not-found", func(t *testing.T) {
		target := newRunningTarget()
		caFile := io.NopCloser(bytes.NewBuffer(caBytes))
		certFile := io.NopCloser(bytes.NewBuffer(certBytes))
		target.EXPECT().CopyFileFromContainer(anyContext, caFilename).Return(caFile, nil)
		target.EXPECT().CopyFileFromContainer(anyContext, clientCertFilename).Return(certFile, nil)
		target.EXPECT().CopyFileFromContainer(anyContext, clientKeyFilename).Return(nil, errNotFound)
		err := testForTLSCert().WaitUntilReady(ctx, target)
		require.EqualError(t, err, context.DeadlineExceeded.Error())
	})

	t.Run("valid", func(t *testing.T) {
		target := newRunningTarget()
		caFile := io.NopCloser(bytes.NewBuffer(caBytes))
		certFile := io.NopCloser(bytes.NewBuffer(certBytes))
		keyFile := io.NopCloser(bytes.NewBuffer(keyBytes))
		target.EXPECT().CopyFileFromContainer(anyContext, caFilename).Return(caFile, nil)
		target.EXPECT().CopyFileFromContainer(anyContext, clientCertFilename).Return(certFile, nil)
		target.EXPECT().CopyFileFromContainer(anyContext, clientKeyFilename).Return(keyFile, nil)

		certStrategy := testForTLSCert()
		err := certStrategy.WaitUntilReady(ctx, target)
		require.NoError(t, err)

		pool := x509.NewCertPool()
		require.True(t, pool.AppendCertsFromPEM(caBytes))
		cert, err := tls.X509KeyPair(certBytes, keyBytes)
		require.NoError(t, err)
		got := certStrategy.TLSConfig()
		require.Equal(t, serverName, got.ServerName)
		require.Equal(t, []tls.Certificate{cert}, got.Certificates)
		require.True(t, pool.Equal(got.RootCAs))
	})
}

func ExampleForTLSCert() {
	ctx := context.Background()

	// waitForTLSCert {
	// The file names passed to ForTLSCert are the paths where the files will
	// be copied to in the container as detailed by the Dockerfile.
	forCert := wait.ForTLSCert("/app/tls.pem", "/app/tls-key.pem").
		WithServerName("testcontainer.go.test")

	c, err := testcontainers.Run(ctx, "",
		testcontainers.WithDockerfile(testcontainers.FromDockerfile{
			Context: filepath.Join("testdata", "http"),
		}),
		testcontainers.WithWaitStrategy(forCert),
	)
	// }
	defer func() {
		if err := testcontainers.TerminateContainer(c); err != nil {
			log.Printf("failed to terminate container: %s", err)
		}
	}()
	if err != nil {
		log.Printf("failed to start container: %s", err)
		return
	}

	state, err := c.State(ctx)
	if err != nil {
		log.Printf("failed to get container state: %s", err)
		return
	}

	fmt.Println(state.Running)

	// waitTLSConfig {
	config := forCert.TLSConfig()
	// }
	fmt.Println(config.ServerName)
	fmt.Println(len(config.Certificates))

	// Output:
	// true
	// testcontainer.go.test
	// 1
}

// TestForCert_partialFiles checks that a file read while it is still being written
// is read again instead of failing the strategy or being kept.
func TestForCert_partialFiles(t *testing.T) {
	files := map[string][]byte{
		caFilename:         caBytes,
		clientCertFilename: certBytes,
		clientKeyFilename:  keyBytes,
	}

	partials := map[string]func([]byte) []byte{
		"empty":              func([]byte) []byte { return nil },
		"inside-first-line":  func(b []byte) []byte { return b[:5] },
		"inside-first-block": func(b []byte) []byte { return b[:len(b)/2] },
		"inside-last-line":   func(b []byte) []byte { return b[:len(bytes.TrimSpace(b))-3] },
		"after-end-marker-in-header": func(b []byte) []byte {
			first, rest, _ := bytes.Cut(b, []byte("\n"))
			header := []byte("\nComment: -----END NOTE-----\n\n")
			return slices.Concat(first, header, rest[:len(rest)/2])
		},
	}

	for name, partial := range partials {
		t.Run(name, func(t *testing.T) {
			target := newRunningTarget()
			for file, content := range files {
				reads := 0
				target.EXPECT().CopyFileFromContainer(anyContext, file).
					RunAndReturn(func(context.Context, string) (io.ReadCloser, error) {
						reads++
						if reads == 1 {
							return io.NopCloser(bytes.NewReader(partial(content))), nil
						}

						return io.NopCloser(bytes.NewReader(content)), nil
					}).Times(2)
			}

			strategy := wait.ForTLSCert(clientCertFilename, clientKeyFilename).
				WithRootCAs(caFilename).
				WithStartupTimeout(10 * time.Second).
				WithPollInterval(time.Millisecond)

			require.NoError(t, strategy.WaitUntilReady(context.Background(), target))
			require.Len(t, strategy.TLSConfig().Certificates, 1)
			require.NotNil(t, strategy.TLSConfig().RootCAs)
		})
	}
}

func TestForCert_markerInComment(t *testing.T) {
	content := slices.Concat(caBytes, []byte("\n# example: -----BEGIN CERTIFICATE-----\n"))

	target := newRunningTarget()
	target.EXPECT().CopyFileFromContainer(anyContext, caFilename).
		Return(io.NopCloser(bytes.NewReader(content)), nil).Once()

	strategy := wait.ForTLSRootCAs(caFilename).
		WithStartupTimeout(10 * time.Second).
		WithPollInterval(time.Millisecond)

	require.NoError(t, strategy.WaitUntilReady(context.Background(), target))
	require.NotNil(t, strategy.TLSConfig().RootCAs)
}

func TestForCert_invalidFileFailsAtOnce(t *testing.T) {
	invalid := map[string]string{
		"not-pem":       "not a certificate",
		"corrupt-block": "-----BEGIN CERTIFICATE-----\n!!!\n-----END CERTIFICATE-----\n",
	}

	for name, content := range invalid {
		t.Run(name, func(t *testing.T) {
			target := newRunningTarget()
			target.EXPECT().CopyFileFromContainer(anyContext, caFilename).
				Return(io.NopCloser(strings.NewReader(content)), nil).Once()

			strategy := wait.ForTLSRootCAs(caFilename).
				WithStartupTimeout(10 * time.Second).
				WithPollInterval(time.Millisecond)

			require.ErrorContains(t, strategy.WaitUntilReady(context.Background(), target), "invalid CA cert file")
		})
	}
}

func TestForCert_invalidCertWhileKeyIsPartial(t *testing.T) {
	invalid := map[string]string{
		"not-pem":   "not a certificate",
		"bad-bytes": "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
	}

	for name, content := range invalid {
		t.Run(name, func(t *testing.T) {
			target := newRunningTarget()
			target.EXPECT().CopyFileFromContainer(anyContext, clientCertFilename).
				Return(io.NopCloser(strings.NewReader(content)), nil).Once()
			target.EXPECT().CopyFileFromContainer(anyContext, clientKeyFilename).
				RunAndReturn(func(context.Context, string) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("")), nil
				}).Maybe()

			strategy := wait.ForTLSCert(clientCertFilename, clientKeyFilename).
				WithStartupTimeout(10 * time.Second).
				WithPollInterval(time.Millisecond)

			require.ErrorContains(t, strategy.WaitUntilReady(context.Background(), target), "invalid certificate cert")
		})
	}
}

// TestForCert_extraBlocks checks that a file which is usable today is not polled
// because of a broken block ahead of a complete one.
func TestForCert_extraBlocks(t *testing.T) {
	content := append([]byte("-----BEGIN NOTE-----\n!!!\n-----END NOTE-----\n"), caBytes...)

	target := newRunningTarget()
	target.EXPECT().CopyFileFromContainer(anyContext, caFilename).
		Return(io.NopCloser(bytes.NewReader(content)), nil).Once()

	strategy := wait.ForTLSRootCAs(caFilename).
		WithStartupTimeout(10 * time.Second).
		WithPollInterval(time.Millisecond)

	require.NoError(t, strategy.WaitUntilReady(context.Background(), target))
}
