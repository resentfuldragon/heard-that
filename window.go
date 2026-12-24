package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const windowPatience = 25 * time.Second

// The window runs as a second process of the same program. If the system's web view
// crashes or hangs, the engine carries on and the page opens in a browser instead.

func runWindow(a *app, url string) {
	if showWindow(a, url) {
		return
	}
	runBrowser(a, a.link())
}

// showWindow reports whether the window worked and was closed normally.
func showWindow(a *app, url string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	c := exec.Command(self, "-window")
	c.Env = windowEnv()
	in, err := c.StdinPipe()
	if err != nil {
		return false
	}
	out, err := c.StdoutPipe()
	if err != nil || c.Start() != nil {
		return false
	}
	io.WriteString(in, url+"\n") // not an argument: those are visible to other users
	letForward(c.Process.Pid)
	a.setRaise(func() {
		letForward(c.Process.Pid)
		io.WriteString(in, "raise\n")
	})
	defer a.setRaise(nil)
	ended := make(chan error, 1)
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			var id uintptr
			if n, _ := fmt.Sscanf(sc.Text(), "window %d", &id); n == 1 {
				mainWindow.Store(id)
			}
		}
		ended <- c.Wait()
	}()
	select {
	case err = <-ended:
		return err == nil
	case <-time.After(windowPatience):
	}
	if !a.used.Load() { // the page never loaded
		c.Process.Kill()
		<-ended
		mainWindow.Store(0)
		return false
	}
	return <-ended == nil
}

// helper is that second process, or the folder picker on Linux.
func helper(window bool) int {
	if !window {
		return showPicker()
	}
	in := bufio.NewReader(os.Stdin)
	url, err := in.ReadString('\n')
	if err != nil {
		return 2
	}
	raise := make(chan struct{})
	go func() {
		for {
			if _, err := in.ReadString('\n'); err != nil {
				os.Exit(0) // the engine is gone
			}
			raise <- struct{}{}
		}
	}()
	return windowMain(strings.TrimSpace(url), raise)
}

// runBrowser shows the page in a browser and returns once it has been closed.
func runBrowser(a *app, url string) {
	if err := openBrowser(url); err != nil {
		fmt.Fprintln(os.Stderr, "Open this address in a browser:", url)
	}
	start := time.Now()
	for idle := 0; idle < 8; {
		time.Sleep(time.Second)
		if !a.seen.Load() && time.Since(start) > 10*time.Minute {
			return // no browser ever opened the page
		}
		if a.seen.Load() && a.open.Load() == 0 {
			idle++ // a reload reconnects within a moment
		} else {
			idle = 0
		}
	}
}
