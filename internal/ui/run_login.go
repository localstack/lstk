package ui

import (
	"context"
	"errors"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/localstack/lstk/internal/api"
	"github.com/localstack/lstk/internal/auth"
	"github.com/localstack/lstk/internal/log"
	"github.com/localstack/lstk/internal/output"
)

func RunLogin(parentCtx context.Context, version string, platformClient api.PlatformAPI, authToken string, forceFileKeyring bool, webAppURL string, logger log.Logger) error {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	app := NewApp(version, "", "", cancel, withoutHeader())
	p := tea.NewProgram(app, tea.WithInput(os.Stdin), tea.WithOutput(os.Stdout))
	runErrCh := make(chan error, 1)

	go func() {
		tokenStorage, err := auth.NewTokenStorage(forceFileKeyring, logger)
		if err != nil {
			runErrCh <- err
			p.Send(runErrMsg{err: err})
			return
		}
		sink := output.NewTUISink(programSender{p: p})
		a := auth.New(sink, platformClient, tokenStorage, authToken, webAppURL, true, "")

		_, err = a.GetToken(ctx)
		runErrCh <- err
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			p.Send(runErrMsg{err: err})
			return
		}
		for _, e := range auth.AIAgentGuide() {
			sink.Emit(e)
		}
		p.Send(runDoneMsg{})
	}()

	model, err := p.Run()
	if err != nil {
		return err
	}

	if app, ok := model.(App); ok && app.Err() != nil {
		return app.Err()
	}

	runErr := <-runErrCh
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return runErr
	}

	return nil
}
