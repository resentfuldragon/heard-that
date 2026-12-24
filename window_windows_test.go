//go:build windows

package main

import (
	"os"

	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

func noWindowHere() string {
	if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		return "Wine can't run the web view"
	}
	if err := loadLoader(os.TempDir()); err != nil {
		return err.Error()
	}
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		return "WebView2 is not installed"
	}
	return ""
}
func closeWindowForTest() {
	const wmClose = 0x10
	moduser32.NewProc("PostMessageW").Call(mainWindow.Load(), wmClose, 0, 0)
}
