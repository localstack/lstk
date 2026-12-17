package cmd

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/localstack/lstk/internal/awsconfig"
	"github.com/localstack/lstk/internal/azureconfig"
	"github.com/localstack/lstk/internal/config"
	"github.com/localstack/lstk/internal/endpoint"
	"github.com/localstack/lstk/internal/env"
	"github.com/localstack/lstk/internal/output"
	"github.com/localstack/lstk/internal/runtime"
	"github.com/localstack/lstk/internal/ui"
	"github.com/spf13/cobra"
)

func newSetupCmd(cfg *env.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Set up emulator CLI integration",
		Long:  "Set up emulator CLI integration for AWS or Azure.",
	}
	requireSubcommand(cmd)
	cmd.AddCommand(newSetupAWSCmd(cfg))
	cmd.AddCommand(newSetupAzureCmd(cfg))
	return cmd
}

func newSetupAWSCmd(cfg *env.Env) *cobra.Command {
	c := &cobra.Command{
		Use:     "aws",
		Short:   "Set up the LocalStack AWS profile",
		Long:    "Set up the LocalStack AWS profile in ~/.aws/config and ~/.aws/credentials for use with AWS CLI and SDKs.",
		PreRunE: initConfigDeferCreate(nil),
		RunE: func(cmd *cobra.Command, args []string) error {
			appConfig, err := config.Get()
			if err != nil {
				return fmt.Errorf("failed to get config: %w", err)
			}

			force, err := cmd.Flags().GetBool("force")
			if err != nil {
				return err
			}

			if isInteractiveMode(cfg) {
				return ui.RunSetupAWS(cmd.Context(), appConfig.Containers, cfg.LocalStackHost, force)
			}

			resolvedHost, dnsOK, err := awsconfig.ResolveProfileHost(cmd.Context(), appConfig.Containers, cfg.LocalStackHost)
			if err != nil {
				return err
			}
			sink := output.NewPlainSink(os.Stdout)
			if !dnsOK {
				sink.Emit(output.MessageEvent{Severity: output.SeverityNote, Text: endpoint.DNSRebindNote})
			}
			return awsconfig.SetupNonInteractive(cmd.Context(), sink, resolvedHost, force)
		},
	}
	c.Flags().Bool("force", false, "Skip the confirmation prompt and overwrite an existing localstack profile")
	return c
}

func newSetupAzureCmd(cfg *env.Env) *cobra.Command {
	return &cobra.Command{
		Use:     "azure",
		Aliases: []string{"az"},
		Short:   "Set up Azure CLI integration with LocalStack",
		Long:    "Prepare an isolated Azure CLI config directory that routes 'lstk az' commands to the LocalStack Azure emulator. Your global ~/.azure configuration is left untouched. Requires the `az` CLI and a running LocalStack Azure emulator.",
		PreRunE: initConfigDeferCreate(nil),
		RunE: func(cmd *cobra.Command, args []string) error {
			appConfig, err := config.Get()
			if err != nil {
				return fmt.Errorf("failed to get config: %w", err)
			}

			configDir, err := config.ConfigDir()
			if err != nil {
				return fmt.Errorf("failed to resolve config directory: %w", err)
			}

			findPort := func(ctx context.Context) string { return azureSetupPort(ctx, cfg, appConfig.Containers) }
			if isInteractiveMode(cfg) {
				return ui.RunSetupAzure(cmd.Context(), findPort, cfg.LocalStackHost, configDir)
			}
			return azureconfig.RunSetup(cmd.Context(), output.NewPlainSink(os.Stdout), findPort, cfg.LocalStackHost, configDir)
		},
	}
}

// azureSetupPort returns the port of a running container that serves Azure, else that of
// the configured Azure emulator, or "" when there is neither.
func azureSetupPort(ctx context.Context, cfg *env.Env, containers []config.ContainerConfig) string {
	azureContainer := config.ContainerConfig{Type: config.EmulatorAzure, Port: config.DefaultPort}
	configuredPort := ""
	for _, c := range containers {
		if c.Type == config.EmulatorAzure {
			azureContainer, configuredPort = c, c.Port
			break
		}
	}

	rt, err := runtime.NewDockerRuntime(cfg.DockerHost)
	if err != nil {
		return configuredPort
	}
	// Setup does not need Docker, so an unresponsive daemon must not block it.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	name, port, err := resolveRunningAzure(ctx, rt, azureContainer)
	if err != nil || name == "" {
		return configuredPort
	}
	return port
}
