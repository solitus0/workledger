package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/solitus0/workledger/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case received := <-signals:
			if received == syscall.SIGTERM {
				cancel(cli.ErrTerminated)
			} else {
				cancel(context.Canceled)
			}
			signal.Stop(signals)
		case <-done:
		}
	}()
	return cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
}
