//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

func runWindow(url string) {
	fmt.Println("FastGrab setup wizard at", url)
	openBrowser(url)
	select {}
}

func openBrowser(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	_ = exec.Command(name, url).Start()
}

func hideWindow(cmd *exec.Cmd) {}
