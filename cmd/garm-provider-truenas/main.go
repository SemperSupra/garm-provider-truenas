package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/cloudbase/garm-provider-common/execution"
	commonExecution "github.com/cloudbase/garm-provider-common/execution/common"
)

var signals = []os.Signal{
	os.Interrupt,
	syscall.SIGTERM,
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	os.Exit(runCLI(ctx, os.Stdout, os.Stderr))
}

func runCLI(ctx context.Context, stdout, stderr io.Writer) (code int) {
	code = 1 // Do not report a panicking call as successful.
	ctx, diag := beginProviderLifecycle(ctx, stderr, os.Getenv)
	defer func() { diag.finish(code) }()
	providerPhase(ctx, "validate")
	ensureScaleSetLifecyclePoolPlaceholder()
	executionEnv, err := execution.GetEnvironment()
	if err != nil {
		if diag == nil {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}

	prov, err := newExternalProvider(executionEnv.ProviderConfigFile, executionEnv.ControllerID)
	if err != nil {
		if diag == nil {
			fmt.Fprintln(stderr, err)
		}
		return commonExecution.ResolveErrorToExitCode(err)
	}

	providerPhase(ctx, "provider_call")
	result, err := executionEnv.Run(ctx, prov)
	if err != nil {
		if diag == nil {
			fmt.Fprintf(stderr, "failed to run command: %v\n", err)
		}
		return commonExecution.ResolveErrorToExitCode(err)
	}
	if result != "" {
		fmt.Fprint(stdout, result)
	}
	return 0
}
