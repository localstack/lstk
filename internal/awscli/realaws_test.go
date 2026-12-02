package awscli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFindRealAWSOption(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want RefusedOption
		ok   bool
	}{
		{"aws host", []string{"--endpoint-url", "https://sqs.us-east-1.amazonaws.com"}, RefusedOption{Option: "--endpoint-url", Host: "sqs.us-east-1.amazonaws.com"}, true},
		{"bare partition domain", []string{"--endpoint-url=https://amazonaws.com"}, RefusedOption{Option: "--endpoint-url", Host: "amazonaws.com"}, true},
		{"trailing dot", []string{"--endpoint-url", "https://s3.amazonaws.com."}, RefusedOption{Option: "--endpoint-url", Host: "s3.amazonaws.com"}, true},
		{"european sovereign cloud", []string{"--endpoint-url", "https://s3.eusc-de-east-1.amazonaws.eu"}, RefusedOption{Option: "--endpoint-url", Host: "s3.eusc-de-east-1.amazonaws.eu"}, true},
		{"isolated partition", []string{"--endpoint-url", "https://s3.us-iso-east-1.c2s.ic.gov"}, RefusedOption{Option: "--endpoint-url", Host: "s3.us-iso-east-1.c2s.ic.gov"}, true},
		{"single letter prefix", []string{"--e", "https://s3.amazonaws.com"}, RefusedOption{Option: "--endpoint-url", Host: "s3.amazonaws.com"}, true},
		{"profile", []string{"s3", "ls", "--profile", "prod"}, RefusedOption{Option: "--profile"}, true},
		{"profile without value", []string{"s3", "ls", "--profile"}, RefusedOption{Option: "--profile"}, true},
		{"other profile name case", []string{"--profile", "LocalStack"}, RefusedOption{Option: "--profile"}, true},
		{"aws host without scheme", []string{"--endpoint-url", "s3.amazonaws.com"}, RefusedOption{Option: "--endpoint-url", Host: "s3.amazonaws.com"}, true},
		{"aws host with port, no scheme", []string{"--e=sqs.us-east-1.amazonaws.com:443"}, RefusedOption{Option: "--endpoint-url", Host: "sqs.us-east-1.amazonaws.com"}, true},
		{"ip address without port", []string{"--endpoint-url", "http://52.94.0.1"}, RefusedOption{Option: "--endpoint-url", Host: "52.94.0.1", NoPort: true}, true},
		{"ip address without port or scheme", []string{"--endpoint-url", "52.94.0.1"}, RefusedOption{Option: "--endpoint-url", Host: "52.94.0.1", NoPort: true}, true},
		{"ipv6 address without port", []string{"--endpoint-url", "https://[2600:1f18::1]"}, RefusedOption{Option: "--endpoint-url", Host: "2600:1f18::1", NoPort: true}, true},
		{"first refusal wins", []string{"--p", "x", "--endpoint-url", "https://s3.amazonaws.com"}, RefusedOption{Option: "--profile"}, true},

		{"no options", []string{"s3", "ls"}, RefusedOption{}, false},
		{"localstack profile", []string{"s3", "ls", "--profile", "localstack"}, RefusedOption{}, false},
		{"localstack profile with equals", []string{"--p=localstack", "s3", "ls"}, RefusedOption{}, false},
		{"localstack profile then another", []string{"--profile", "localstack", "--profile", "prod"}, RefusedOption{Option: "--profile"}, true},
		{"bare double dash", []string{"--", "s3", "ls"}, RefusedOption{}, false},
		{"empty equals value", []string{"--endpoint-url="}, RefusedOption{}, false},
		{"localhost", []string{"--endpoint-url", "http://localhost.localstack.cloud:4566"}, RefusedOption{}, false},
		{"ip address with port", []string{"--endpoint-url", "http://52.94.0.1:4566"}, RefusedOption{}, false},
		{"ipv6 address with port", []string{"--endpoint-url", "http://[::1]:4566"}, RefusedOption{}, false},
		{"ip address with port, no scheme", []string{"--endpoint-url", "52.94.0.1:4566"}, RefusedOption{}, false},
		{"hostname with port, no scheme", []string{"--endpoint-url", "localhost:4566"}, RefusedOption{}, false},
		{"lookalike suffix", []string{"--endpoint-url", "https://evilamazonaws.com"}, RefusedOption{}, false},
		{"longer option than profile", []string{"--profiles", "x"}, RefusedOption{}, false},
		{"single dash", []string{"-p", "x"}, RefusedOption{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FindRealAWSOption(tc.args)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}
