package integration_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/localstack/lstk/internal/snap"
	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unlicensedAzureServer mimics an Azure emulator whose license does not include
// Azure: healthy, but every Azure endpoint answers 501 with the reason in the body.
// It serves a certificate for the azure.* subdomain because lstk always reaches
// the Azure emulator there over https.
func unlicensedAzureServer(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "lstk test"},
		DNSNames:     []string{"azure.localhost.localstack.cloud"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_localstack/health" {
			_, _ = w.Write([]byte(`{"services": {}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error": {"code": "NotImplemented", "message": "The Azure emulator is not part of your LocalStack license."}}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// unlicensedAzureEnv points lstk at srv and puts a fake az on PATH that records
// each call to the returned file and fails the way the real one does on a 501.
func unlicensedAzureEnv(t *testing.T, srv *httptest.Server) (environ []string, azCalls string) {
	t.Helper()
	azCalls = filepath.Join(t.TempDir(), "az-calls")
	fakeDir := writeFakeTool(t, "az", fakeToolConfig{
		RecordFile:    azCalls,
		RecordContent: "{args}",
		Stderr:        []string{"ERROR: Unable to get endpoints from the cloud. Server returned status code 501"},
		ExitCode:      1,
	})
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(t, err)
	e := env.With(env.DisableEvents, "1").
		With("PATH", fakeDir).
		With("LOCALSTACK_HOST", "localhost.localstack.cloud:"+port).
		WithHome(t.TempDir())
	return append(e, httpsCertFileEnv(t, srv)), azCalls
}

func TestSetupAzureReportsMissingLicense(t *testing.T) {
	requireLinuxForSSLCertFileTrust(t)
	t.Parallel()
	workDir := azureWorkDir(t)
	environ, azCalls := unlicensedAzureEnv(t, unlicensedAzureServer(t))

	stdout, stderr, err := runLstk(t, testContext(t), workDir, environ, "setup", "azure")

	requireExitCode(t, 1, err)
	snap.Match(t, sanitizeOutput(stdout))
	assert.Empty(t, stderr, "the error must be reported once")
	assert.NoFileExists(t, azCalls, "az must not run")
	assert.NoDirExists(t, filepath.Join(workDir, ".lstk", "azure"))
}

func TestAzStartInterceptionReportsMissingLicense(t *testing.T) {
	requireLinuxForSSLCertFileTrust(t)
	requireDocker(t)
	cleanupAzure()
	t.Cleanup(cleanupAzure)
	ctx := testContext(t)
	startTestAzureContainer(t, ctx)
	environ, azCalls := unlicensedAzureEnv(t, unlicensedAzureServer(t))

	stdout, stderr, err := runLstk(t, ctx, azureWorkDir(t), environ, "az", "start-interception")

	requireExitCode(t, 1, err)
	snap.Match(t, sanitizeOutput(stdout))
	assert.Empty(t, stderr, "the error must be reported once")
	assert.NoFileExists(t, azCalls, "az must not run, so ~/.azure stays untouched")
}
