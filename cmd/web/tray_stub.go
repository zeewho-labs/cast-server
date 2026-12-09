//go:build !windows && !(darwin && cgo)

package main

import (
	"context"
	"os/exec"
	"runtime"
)

func runTray(ctx context.Context, _ context.CancelFunc, _ trayConfig) {
	<-ctx.Done()
}

func openBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", rawURL).Start()
	case "linux":
		_ = exec.Command("xdg-open", rawURL).Start()
	}
}
