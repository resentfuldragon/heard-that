// Heard That listens to the videos and recordings on a PC once, writes down what is
// said in them, and finds any phrase again, to be played from that second. It only
// goes online to fetch the speech model, once.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const version = "1.1.0"

func main() {
	serve := flag.String("serve", "", "only run the engine on this address and print its URL")
	data := flag.String("data", "", "keep transcripts and settings in this folder")
	window := flag.Bool("window", false, "internal: show the page given on standard input")
	pick := flag.Bool("pick", false, "internal: show a folder picker and print the choice")
	work := flag.Bool("listen", false, "internal: turn speech into text")
	flag.Parse()
	switch {
	case *work:
		os.Exit(workerMain())
	case *window || *pick:
		os.Exit(helper(*window))
	}
	dir := *data
	if dir == "" {
		dir = dataDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "could not start:", err)
		os.Exit(1)
	}
	if !lockData(dir) {
		raiseOther(dir) // it is open already: bring that window to the front
		return
	}
	if *serve == "" {
		// One short log per run, for when something goes wrong.
		if f, err := os.Create(filepath.Join(dir, "log.txt")); err == nil {
			log.SetOutput(f)
		}
	}
	a := newApp(dir)
	addr := "127.0.0.1:0"
	if *serve != "" {
		addr = *serve
	}
	url, err := a.listen(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not start:", err)
		os.Exit(1)
	}
	a.begin()
	if *serve != "" {
		fmt.Println(url)
		select {}
	}
	runWindow(a, url)
	a.finish()
}
