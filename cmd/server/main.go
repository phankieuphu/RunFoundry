package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"runfoundry/config"
	"runfoundry/internal/adapters/service"
	"runfoundry/internal/application"
)

func main() {
	// The detached background service, started by "runfoundry start".
	if service.IsChild() {
		os.Exit(service.RunChild(application.Run))
	}

	cfg, err := config.Load("runfoundry", os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		os.Exit(2)
	}

	// Cancelled on SIGINT (Ctrl+C) or SIGTERM: a foreground server shuts
	// down gracefully; start only stops waiting (the service it launched
	// runs in its own session); logs --follow stops following.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cfg.Command {
	case config.CommandProvider, config.CommandCheckProviders, config.CommandUsers:
		err = application.Run(ctx, cfg, os.Stdin, os.Stdout)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	manager, err := service.NewManager(os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := manager.Run(ctx, cfg, application.Run)
	stop()
	os.Exit(code)
}
