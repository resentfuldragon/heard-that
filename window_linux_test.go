//go:build linux

package main

import (
	"os"
	"os/exec"
	"strconv"

	"github.com/ebitengine/purego"
)

func noWindowHere() string {
	if loadGTK() != nil {
		return "no display or no GTK"
	}
	for _, lib := range webkits {
		if _, err := purego.Dlopen(lib, purego.RTLD_NOW); err == nil {
			return ""
		}
	}
	return "WebKitGTK is not installed"
}
func closeWindowForTest() {
	exec.Command("pkill", "-P", strconv.Itoa(os.Getpid()), "-f", "--", "-window").Run()
}
