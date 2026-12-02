package awscli

import (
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
	// Host is the AWS host an --endpoint-url pointed at; empty for --profile.
	Host string
}

// FindRealAWSOption returns the first argument that would make the AWS CLI talk
// to real AWS: an --endpoint-url whose host is an AWS domain, or a --profile
// other than the localstack one `lstk setup aws` writes.
//
// The CLI accepts any prefix of a global option name (`--endp`, `--p=prod`), and
// its global options win over a command's own when abbreviated, so every `--`
// prefix of those two names counts, in both `--opt value` and `--opt=value`
// forms, anywhere in args. Hosts that aren't AWS domains, IP addresses, and
// values without a parseable host are left to the CLI.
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
			if host := awsHost(value); host != "" {
				return RefusedOption{Option: "--endpoint-url", Host: host}, true
			}
		}
	}
	return RefusedOption{}, false
}

// awsHost returns the endpoint's host when it is an AWS domain or a subdomain of
// one, and "" otherwise.
func awsHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, suffix := range awsDNSSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return host
		}
	}
	return ""
}
