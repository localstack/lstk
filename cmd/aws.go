package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/localstack/lstk/internal/awscli"
	"github.com/localstack/lstk/internal/awsconfig"
	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/container"
	"github.com/localstack/lstk/internal/endpoint"
	"github.com/localstack/lstk/internal/env"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
	"github.com/localstack/lstk/internal/terminal"
	"github.com/spf13/cobra"
)

// awsCompletionTimeout bounds a single Tab press. The frozen aws CLI v2
// completer answers in ~100ms and a pip-installed v1 one (a Python script) in
// several hundred; the cap is what keeps a wedged completer from hanging the
// user's shell instead of just yielding no candidates.
const awsCompletionTimeout = 2 * time.Second

func newAWSCmd(cfg *env.Env) *cobra.Command {
	// DisableFlagParsing means Cobra won't strip lstk's own flags; PreRunE does
	// that and stashes the remaining args here for RunE to forward to aws.
	var passthrough []string
	return &cobra.Command{
		Use:   "aws [args...]",
		Short: "Run AWS CLI commands against LocalStack",
		Long: `Proxy AWS CLI commands to LocalStack with endpoint, credentials, and region pre-configured.

Equivalent to running:
  aws --endpoint-url http://localhost:4566 <args>
with AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY, AWS_DEFAULT_REGION, and AWS_ENDPOINT_URL set automatically.

lstk-specific flags (must appear before the aws subcommand):
  --account <id>       Target LocalStack account id, 12 digits (default 000000000000)

Supported environment variables:
  LSTK_ENDPOINT_URL     Target an externally-managed emulator
  AWS_ENDPOINT_URL      Same as LSTK_ENDPOINT_URL (lower precedence if both are set)
  AWS_ACCESS_KEY_ID     Fallback for --account

lstk aws only targets LocalStack: it refuses a --profile other than localstack, and an --endpoint-url that points at an AWS domain or at an IP address without a port, before running the AWS CLI.

Run 'lstk setup aws' to configure the LocalStack AWS profile for use with CLI and SDKs.

Tab completion of AWS services, operations and parameters comes from the AWS CLI itself, and is enabled by 'lstk completion <shell>' along with the rest of lstk's completion.

Examples:
  lstk aws s3 ls
  lstk aws sqs list-queues
  lstk aws --account 111111111111 s3 mb s3://my-bucket`,
		DisableFlagParsing: true,
		// Shell completion for `lstk aws` is delegated to the aws CLI's own
		// completer (DEVX-846). Routing it through Cobra's ValidArgsFunction
		// rather than registering `complete -C aws_completer` means every shell
		// `lstk completion` supports gets it — the native registration only
		// ever worked in bash and zsh — and needs no additions to the
		// self-contained bash fallback in completion.go.
		//
		// Cobra does not run PreRunE on the __complete path, so this stays
		// offline: no config load, no Docker health check, no endpoint
		// resolution. That matches the aws completer, which completes commands
		// and parameters only and never contacts an endpoint.
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			ctx, cancel := context.WithTimeout(cmd.Context(), awsCompletionTimeout)
			defer cancel()

			awsArgs, _ := stripGlobalFlags(args)
			// The leading --account is lstk's, not the AWS CLI's: left in place
			// it would become part of the COMP_LINE handed to aws_completer and
			// suppress every candidate. An incomplete flag (`--account <TAB>`)
			// errors here and degrades to file completion, which is the right
			// answer for a value lstk cannot complete.
			awsArgs, _, _, _, err := stripLeadingProxyFlags(awsArgs, leadingFlags{account: true})
			if err != nil {
				return nil, cobra.ShellCompDirectiveDefault
			}
			candidates, err := awscli.Complete(ctx, awsArgs, toComplete)
			if err != nil || len(candidates) == 0 {
				// Nothing may be printed here — stray output corrupts the
				// completion protocol — so a missing or failing completer just
				// degrades to the shell's file completion, which is also the
				// useful answer where aws has no candidates of its own (e.g.
				// `lstk aws s3 cp <TAB>`).
				return nil, cobra.ShellCompDirectiveDefault
			}
			return candidates, cobra.ShellCompDirectiveNoFileComp
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// --endpoint-url is recognized only when it precedes "aws" (like
			// --json below): the aws CLI has its own native --endpoint-url flag,
			// so a post-command one must reach it untouched.
			if strippedArgs, v, ok := stripPreCommandEndpointURL(cmd.CalledAs()); ok {
				if err := cmd.Flags().Set(endpoint.FlagName, v); err != nil {
					return err
				}
				args = strippedArgs
			}

			var gf globalFlags
			passthrough, gf = stripGlobalFlags(args)
			if gf.nonInteractive {
				cfg.NonInteractive = true
			}
			if jsonPrecedesCommandName(cmd.CalledAs()) {
				cfg.JSON = true
			}
			if gf.configPath != "" {
				// initConfigDeferCreate reads the "config" flag, so feed the value back to it.
				if err := cmd.Flags().Set("config", gf.configPath); err != nil {
					return err
				}
			}
			return initConfigDeferCreate(nil)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := output.NewPlainSink(os.Stdout)

			if err := awscli.CheckInstalled(); err != nil {
				sink.Emit(output.ErrorEvent{
					Title:   "aws CLI not found in PATH",
					Actions: []output.ErrorAction{{Label: "Install AWS CLI:", Value: awscli.InstallURL}},
				})
				return output.NewSilentError(err)
			}

			if err := rejectPreSubcommandFlags(cmd.CalledAs(), "--account"); err != nil {
				return emitValidationError(sink, err)
			}

			// Consumed before the help short-circuit below so that
			// `lstk aws --account … help` reaches the AWS CLI's help without the
			// flag, rather than forwarding a flag the AWS CLI does not know.
			awsArgs, _, accountFlag, _, err := stripLeadingProxyFlags(passthrough, leadingFlags{account: true})
			if err != nil {
				return emitValidationError(sink, err)
			}
			account, accountSelected, err := resolveAccountSelection(accountFlag)
			if err != nil {
				return emitValidationError(sink, err)
			}

			// Checked before the help short-circuit too, so the rule has no exceptions.
			if refused, ok := awscli.FindRealAWSOption(awsArgs); ok {
				return emitRealAWSOptionError(sink, refused)
			}

			// --help/-h never contacts LocalStack, so it runs directly without
			// requiring Docker or a running emulator (DEVX-1002).
			if awscli.IsHelp(awsArgs) {
				return awscli.Exec(cmd.Context(), awscli.ExecOptions{}, os.Stdout, os.Stderr, awsArgs)
			}

			target, err := endpoint.Resolve(cmd.Context(), cmd)
			if err != nil {
				return emitValidationError(sink, err)
			}

			var endpointURL string
			if target != nil {
				if target.Type != config.EmulatorAWS {
					return emitValidationError(sink, fmt.Errorf("lstk aws requires the AWS emulator, but the endpoint at %s is a %s", target.URL, target.Type.DisplayName()))
				}
				endpointURL = target.URL
			} else {
				rt, err := runtime.NewDockerRuntime(cfg.DockerHost)
				if err != nil {
					return err
				}

				appCfg, err := config.Get()
				if err != nil {
					return fmt.Errorf("failed to get config: %w", err)
				}

				awsContainer := config.ContainerConfig{Type: config.EmulatorAWS, Port: config.DefaultPort}
				for _, c := range appCfg.Containers {
					if c.Type == config.EmulatorAWS {
						awsContainer = c
						break
					}
				}

				if err := rt.IsHealthy(cmd.Context()); err != nil {
					rt.EmitUnhealthyError(sink, err)
					return output.NewSilentError(fmt.Errorf("runtime not healthy: %w", err))
				}

				runningName, err := container.ResolveRunningContainerName(cmd.Context(), rt, awsContainer)
				if err != nil {
					return fmt.Errorf("checking emulator status: %w", err)
				}
				if runningName == "" {
					return container.HandleNoRunningContainer(sink, awsContainer)
				}

				host, _ := endpoint.ResolveHost(cmd.Context(), awsContainer.Port, cfg.LocalStackHost)
				endpointURL = "http://" + host
			}

			profileExists, _ := awsconfig.ProfileExists(cmd.Context())
			if !profileExists {
				sink.Emit(output.MessageEvent{Severity: output.SeverityNote, Text: "No AWS profile found, run 'lstk setup aws'"})
			}

			stdout, stderr := io.Writer(os.Stdout), io.Writer(os.Stderr)
			if !cfg.NonInteractive && terminal.IsTerminal(os.Stderr) {
				s := terminal.NewSpinner(os.Stderr, "Loading service...", 4*time.Second)
				s.Start()
				defer s.Stop()
				stdout = &terminal.StopOnWriteWriter{W: os.Stdout, Spinner: s}
				stderr = &terminal.StopOnWriteWriter{W: os.Stderr, Spinner: s}
			}

			// Only hand the aws CLI a PTY when both of lstk's output streams
			// are the terminal: with stdout piped (`lstk aws ... | grep`) the
			// child must keep seeing a pipe, or it would emit colors and CRLF
			// into the pipeline.
			usePTY := !cfg.NonInteractive && terminal.IsTerminal(os.Stdout) && terminal.IsTerminal(os.Stderr)

			return awscli.Exec(cmd.Context(), awscli.ExecOptions{
				EndpointURL:     endpointURL,
				Account:         account,
				UseProfile:      profileExists,
				AccountSelected: accountSelected,
				UsePTY:          usePTY,
			}, stdout, stderr, awsArgs)
		},
	}
}

func emitRealAWSOptionError(sink output.Sink, refused awscli.RefusedOption) error {
	var ev output.ErrorEvent
	if refused.Option == "--profile" {
		ev = output.ErrorEvent{
			Title: "only --profile localstack is supported: lstk aws only targets LocalStack, and another profile can sign with real AWS credentials",
			Actions: []output.ErrorAction{
				{Label: "Select a LocalStack account:", Value: "lstk aws --account <12-digit id> ..."},
				{Label: "Configure the LocalStack AWS profile:", Value: "lstk setup aws"},
			},
		}
	} else if refused.NoPort {
		ev = output.ErrorEvent{
			Title: fmt.Sprintf("--endpoint-url needs a port for an IP address (%s): lstk aws only targets LocalStack", refused.Host),
			Actions: []output.ErrorAction{
				{Label: "Add the emulator's port:", Value: "--endpoint-url http://<ip>:4566"},
				{Label: "Use the emulator lstk found:", Value: "remove --endpoint-url"},
			},
		}
	} else {
		ev = output.ErrorEvent{
			Title: fmt.Sprintf("--endpoint-url points at real AWS (%s): lstk aws only targets LocalStack", refused.Host),
			Actions: []output.ErrorAction{
				{Label: "Use the emulator lstk found:", Value: "remove --endpoint-url"},
				{Label: "Target another emulator:", Value: "lstk --endpoint-url <url> aws ..."},
			},
		}
	}
	sink.Emit(ev)
	return output.NewSilentError(fmt.Errorf("refused %s", refused.Option))
}
