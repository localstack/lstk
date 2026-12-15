package azureconfig

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/localstack/lstk/internal/output"
)

const unlicensedBody = `{"error": {"code": "NotImplemented", "message": "The Azure emulator is not part of your LocalStack license."}}`

// metadataServer is healthy but answers /metadata/endpoints with status and body.
func metadataServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_localstack/health":
			w.WriteHeader(http.StatusOK)
		case "/metadata/endpoints":
			assert.Equal(t, "2022-09-01", r.URL.Query().Get("api-version"))
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func captureErrors(events *[]output.ErrorEvent) output.Sink {
	return output.SinkFunc(func(e output.Event) {
		if ev, ok := e.(output.ErrorEvent); ok {
			*events = append(*events, ev)
		}
	})
}

func TestCheckMetadataEndpointOK(t *testing.T) {
	t.Parallel()
	srv := metadataServer(t, http.StatusOK, `{}`)
	var events []output.ErrorEvent

	require.NoError(t, checkMetadataEndpoint(context.Background(), captureErrors(&events), srv.URL+"/"))
	assert.Empty(t, events)
}

func TestCheckMetadataEndpointErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		status      int
		body        string
		wantTitle   string
		wantSummary string
		wantCode    output.ErrorCode
		wantAction  string
	}{
		{
			name:       "license does not include Azure",
			status:     http.StatusNotImplemented,
			body:       unlicensedBody,
			wantTitle:  "The Azure emulator is not part of your LocalStack license.",
			wantCode:   output.ErrLicenseNotCovered,
			wantAction: "https://app.localstack.cloud",
		},
		{
			name:        "same status and code but not about the license",
			status:      http.StatusNotImplemented,
			body:        `{"error": {"code": "NotImplemented", "message": "Operation not supported."}}`,
			wantTitle:   "The LocalStack Azure emulator can't serve the Azure CLI",
			wantSummary: "Operation not supported. (HTTP 501)",
			wantAction:  "lstk logs",
		},
		{
			name:        "body is not JSON",
			status:      http.StatusBadGateway,
			body:        `<html>Bad Gateway</html>`,
			wantTitle:   "The LocalStack Azure emulator can't serve the Azure CLI",
			wantSummary: "/metadata/endpoints returned HTTP 502",
			wantAction:  "lstk logs",
		},
		{
			name:        "JSON without a message",
			status:      http.StatusInternalServerError,
			body:        `{"error": "boom"}`,
			wantTitle:   "The LocalStack Azure emulator can't serve the Azure CLI",
			wantSummary: "/metadata/endpoints returned HTTP 500",
			wantAction:  "lstk logs",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := metadataServer(t, tc.status, tc.body)
			var events []output.ErrorEvent

			err := checkMetadataEndpoint(context.Background(), captureErrors(&events), srv.URL)

			require.Error(t, err)
			assert.True(t, output.IsSilent(err), "the error was already emitted, so it must not be printed again")
			require.Len(t, events, 1)
			assert.Equal(t, tc.wantTitle, events[0].Title)
			assert.Equal(t, tc.wantSummary, events[0].Summary)
			assert.Equal(t, tc.wantCode, events[0].Code)
			require.Len(t, events[0].Actions, 1)
			assert.Equal(t, tc.wantAction, events[0].Actions[0].Value)
		})
	}
}

func TestCheckMetadataEndpointUnreachable(t *testing.T) {
	t.Parallel()
	var events []output.ErrorEvent

	err := checkMetadataEndpoint(context.Background(), captureErrors(&events), "http://127.0.0.1:1")

	require.Error(t, err)
	assert.False(t, output.IsSilent(err))
	assert.Empty(t, events)
}

// The global ~/.azure must stay untouched when the emulator can't serve az.
func TestStartInterceptionStopsBeforeRunningAz(t *testing.T) {
	// Keeps a regression from reaching the developer's real az and ~/.azure.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AZURE_CONFIG_DIR", t.TempDir())
	srv := metadataServer(t, http.StatusNotImplemented, unlicensedBody)
	var events []output.Event

	err := StartInterception(context.Background(), output.SinkFunc(func(e output.Event) { events = append(events, e) }), srv.URL)

	require.Error(t, err)
	require.Len(t, events, 1, "nothing but the error should be reported")
	require.IsType(t, output.ErrorEvent{}, events[0])
	assert.Equal(t, "The Azure emulator is not part of your LocalStack license.", events[0].(output.ErrorEvent).Title)
}

func TestSetupLeavesNoConfigDirWhenMetadataFails(t *testing.T) {
	binDir := t.TempDir()
	for _, name := range []string{"az", "az.exe"} {
		require.NoError(t, os.WriteFile(filepath.Join(binDir, name), nil, 0o755))
	}
	t.Setenv("PATH", binDir)
	srv := metadataServer(t, http.StatusNotImplemented, unlicensedBody)
	configDir := filepath.Join(t.TempDir(), "azure")
	var events []output.ErrorEvent

	err := Setup(context.Background(), captureErrors(&events), srv.URL, configDir)

	require.Error(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, output.ErrLicenseNotCovered, events[0].Code)
	assert.NoDirExists(t, configDir)
}
