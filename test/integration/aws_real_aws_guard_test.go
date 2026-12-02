package integration_test

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/localstack/lstk/test/integration/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The AWS CLI resolves any unambiguous prefix of an option name, and its global
// options win over a command's own when abbreviated, so `--endp`/`--e=` mean
// --endpoint-url and `--p`/`--pro` mean --profile wherever they appear (DEVX-1345).
func TestAWSCommandRefusesRealAWSEndpointAndProfile(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	t.Cleanup(srv.Close)

	fakeDir := writeFakeTool(t, "aws", fakeToolConfig{Stdout: []string{"INVOKED ARGS:{args}"}})

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"endpoint after operation", []string{"sqs", "list-queues", "--endpoint-url", "https://sqs.us-east-1.amazonaws.com"}, "--endpoint-url points at real AWS"},
		{"endpoint before service", []string{"--endpoint-url", "https://sqs.us-east-1.amazonaws.com", "sqs", "list-queues"}, "--endpoint-url points at real AWS"},
		{"endpoint prefix", []string{"--endp", "https://sqs.us-east-1.amazonaws.com", "sqs", "list-queues"}, "--endpoint-url points at real AWS"},
		{"endpoint prefix with equals", []string{"sqs", "list-queues", "--e=https://sqs.us-east-1.amazonaws.com"}, "--endpoint-url points at real AWS"},
		{"endpoint china partition", []string{"s3", "ls", "--endpoint-url", "https://s3.cn-north-1.amazonaws.com.cn"}, "--endpoint-url points at real AWS"},
		{"endpoint dualstack domain", []string{"sqs", "list-queues", "--endpoint-url", "https://sqs.us-east-1.api.aws"}, "--endpoint-url points at real AWS"},
		{"endpoint upper case host", []string{"sqs", "list-queues", "--endpoint-url", "https://SQS.US-EAST-1.AMAZONAWS.COM"}, "--endpoint-url points at real AWS"},
		{"endpoint ip address without port", []string{"sqs", "list-queues", "--endpoint-url", "https://52.94.0.1"}, "--endpoint-url needs a port for an IP address"},
		{"profile", []string{"sqs", "list-queues", "--profile", "prod"}, "only --profile localstack is supported"},
		{"profile prefix", []string{"--pro", "prod", "sqs", "list-queues"}, "only --profile localstack is supported"},
		{"profile shortest prefix with equals", []string{"s3api", "list-objects-v2", "--bucket", "b", "--p=prod"}, "only --profile localstack is supported"},
		{"profile on the help path", []string{"--profile", "prod", "s3", "ls", "help"}, "only --profile localstack is supported"},
		{"profile name is case-sensitive", []string{"sqs", "list-queues", "--profile", "LocalStack"}, "only --profile localstack is supported"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
			e = append(e, unreachableDockerHost)

			args := append([]string{"--endpoint-url", srv.URL, "aws"}, tc.args...)
			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, args...)
			require.Error(t, err)
			requireExitCode(t, 1, err)
			out := stdout + stderr
			assert.Contains(t, out, tc.want)
			assert.Contains(t, out, "lstk aws only targets LocalStack")
			assert.NotContains(t, out, "INVOKED", "the AWS CLI must not be started")
		})
	}
}

func TestAWSCommandAllowsNonAWSEndpoints(t *testing.T) {
	t.Parallel()
	srv := awsHealthServer(t)
	t.Cleanup(srv.Close)

	// Shift drops the --endpoint-url <emulator> pair lstk itself prepends.
	fakeDir := writeFakeTool(t, "aws", fakeToolConfig{Shift: 2, Stdout: []string{"INVOKED ARGS:{args}"}})

	tests := []struct {
		name string
		args []string
	}{
		{"local emulator", []string{"--endpoint-url", "http://localhost:4566", "s3", "ls"}},
		{"emulator under its own hostname", []string{"s3", "ls", "--endpoint-url", "https://localstack.internal.example.com:4566"}},
		{"ip address with port", []string{"s3", "ls", "--endpoint-url", "http://203.0.113.5:4566"}},
		{"lookalike host", []string{"s3", "ls", "--endpoint-url", "https://amazonaws.com.example.com"}},
		{"suffix without a dot boundary", []string{"s3", "ls", "--endpoint-url", "https://notamazonaws.com"}},
		{"command option sharing a letter with profile", []string{"s3api", "list-objects-v2", "--bucket", "b", "--prefix", "logs/"}},
		{"localstack profile", []string{"s3", "ls", "--profile", "localstack"}},
		{"localstack profile, abbreviated with equals", []string{"--pro=localstack", "s3", "ls"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := env.With(env.DisableEvents, "1").With("PATH", fakeDir).WithHome(t.TempDir())
			e = append(e, unreachableDockerHost)

			args := append([]string{"--endpoint-url", srv.URL, "aws"}, tc.args...)
			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e, args...)
			require.NoError(t, err, "stderr: %s", stderr)
			assert.Contains(t, stdout, "INVOKED ARGS:"+strings.Join(tc.args, " "))
		})
	}
}

// lstk leaves a scheme-less --endpoint-url to the AWS CLI, which rejects it before
// sending anything. A recording proxy stands in for AWS to prove no request leaves.
func TestAWSCommandSchemelessEndpointIsRejectedByTheCLI(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("aws"); err != nil {
		t.Skip("aws CLI not installed")
	}

	var mu sync.Mutex
	var seen []string
	record := func(who string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/_localstack/") {
				mu.Lock()
				seen = append(seen, who+" "+r.Method+" "+r.Host)
				mu.Unlock()
			}
			next.ServeHTTP(w, r)
		})
	}
	emulator := httptest.NewServer(record("emulator", awsHealthHandler()))
	t.Cleanup(emulator.Close)
	proxy := httptest.NewServer(record("proxy", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})))
	t.Cleanup(proxy.Close)

	for _, value := range []string{"s3.amazonaws.com", "sqs.us-east-1.amazonaws.com:443", "52.94.0.1"} {
		t.Run(value, func(t *testing.T) {
			e := env.With(env.DisableEvents, "1").WithHome(t.TempDir()).
				With("HTTPS_PROXY", proxy.URL).With("HTTP_PROXY", proxy.URL).With("NO_PROXY", "127.0.0.1")
			e = append(e, unreachableDockerHost)

			stdout, stderr, err := runLstk(t, testContext(t), t.TempDir(), e,
				"--endpoint-url", emulator.URL, "aws", "sqs", "list-queues", "--endpoint-url", value)
			require.Error(t, err)
			out := stdout + stderr
			assert.Contains(t, out, value, "the AWS CLI's own error names the value")
			assert.NotContains(t, out, "lstk aws only targets LocalStack", "the AWS CLI rejects it, not lstk")
		})
	}
	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, seen, "no request may reach the emulator or the proxy")
}
