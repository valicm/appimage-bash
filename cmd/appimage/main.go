package main

import (
	"context"
	"fmt"
	"github.com/valicm/appimage-bash/internal/appimage"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := appimage.Run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "appimage:", err)
		os.Exit(1)
	}
}
