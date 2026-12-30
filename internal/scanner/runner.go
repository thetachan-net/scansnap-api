package scanner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"time"

	"scansnap-api/internal/httperr"
)

type CommandOutput struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

type CommandExecutor interface {
	Run(ctx context.Context, args []string, timeout time.Duration) (CommandOutput, error)
}

type ExecRunner struct {
	bin string
}

func NewExecRunner(bin string) *ExecRunner {
	return &ExecRunner{bin: bin}
}

func (r *ExecRunner) Run(ctx context.Context, args []string, timeout time.Duration) (CommandOutput, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	slog.Debug("executing scanimage", "bin", r.bin, "args", args)

	cmd := exec.CommandContext(runCtx, r.bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return CommandOutput{
			ExitCode: 0,
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
		}, nil
	}

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return CommandOutput{}, httperr.Timeout(fmt.Sprintf("scanimage timed out after %s", timeout))
	}
	if errors.Is(runCtx.Err(), context.Canceled) {
		return CommandOutput{}, httperr.Internal("scanimage canceled")
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return CommandOutput{
			ExitCode: exitErr.ExitCode(),
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
		}, nil
	}

	return CommandOutput{}, httperr.Internal(fmt.Sprintf("failed to execute %q: %v", r.bin, err))
}
