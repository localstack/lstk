package awscli

import (
	"net"
	"net/url"
	"strings"

	"github.com/localstack/lstk/internal/awsconfig"
)

// awsDNSSuffixes are the DNS suffixes of AWS's partitions (botocore's partition
// data), including the dual-stack api.aws domain. A fixed list rather than the
// user's botocore install: lstk must not depend on which aws CLI is present.
var awsDNSSuffixes = []string{
	"amazonaws.com",
	"amazonaws.com.cn",
	"api.aws",
	"amazonaws.eu",
	"c2s.ic.gov",
	"sc2s.sgov.gov",
	"cloud.adc-e.uk",
	"csp.hci.ic.gov",
}

// RefusedOption is an AWS CLI option lstk refuses to forward because it can send
// the call to real AWS (DEVX-1345).
type RefusedOption struct {
	// Option is the canonical name, "--endpoint-url" or "--profile".
	Option string
	// Host is the host an --endpoint-url pointed at; empty for --profile.
	Host string
	// NoPort marks an --endpoint-url refused for being an IP address without a
	// port, rather than an AWS domain.
	NoPort bool
}

// FindRealAWSOption returns the first argument that would make the AWS CLI talk
// to real AWS: an --endpoint-url whose host is an AWS domain or an IP address
// without a port, or a --profile other than the localstack one `lstk setup aws`
// writes.
//
// The CLI accepts any prefix of a global option name (`--endp`, `--p=prod`), and
// its global options win over a command's own when abbreviated, so every `--`
// prefix of those two names counts, in both `--opt value` and `--opt=value`
// forms, anywhere in args. Other hosts, and values without a host, are left to
// the CLI.
func FindRealAWSOption(args []string) (RefusedOption, bool) {
	for i, arg := range args {
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if !strings.HasPrefix(arg, "--") || name == "" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			value = args[i+1]
		}
		switch {
		case strings.HasPrefix("profile", name):
			if value != awsconfig.ProfileName {
				return RefusedOption{Option: "--profile"}, true
			}
		case strings.HasPrefix("endpoint-url", name):
			if refused, ok := refuseEndpoint(value); ok {
				return refused, true
			}
		}
	}
	return RefusedOption{}, false
}

// refuseEndpoint reports an endpoint whose host is an AWS domain or a subdomain
// of one, or an IP address without an explicit port. A value without a scheme
// is read as a host, so `s3.amazonaws.com` counts too.
func refuseEndpoint(endpoint string) (RefusedOption, bool) {
	if endpoint == "" {
		return RefusedOption{}, false
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return RefusedOption{}, false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if net.ParseIP(host) != nil {
		if u.Port() == "" {
			return RefusedOption{Option: "--endpoint-url", Host: host, NoPort: true}, true
		}
		return RefusedOption{}, false
	}
	for _, suffix := range awsDNSSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return RefusedOption{Option: "--endpoint-url", Host: host}, true
		}
	}
	return RefusedOption{}, false
}
