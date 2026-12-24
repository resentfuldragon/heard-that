//go:build linux

package main

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

type spot struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func userDirs() []spot {
	home := homeDir()
	dirs := []spot{{"Downloads", home + "/Downloads"}, {"Pictures", home + "/Pictures"}, {"Videos", home + "/Videos"},
		{"Documents", home + "/Documents"}, {"Desktop", home + "/Desktop"}, {"Music", home + "/Music"}}
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = home + "/.config"
	}
	keys := map[string]int{"XDG_DOWNLOAD_DIR": 0, "XDG_PICTURES_DIR": 1, "XDG_VIDEOS_DIR": 2, "XDG_DOCUMENTS_DIR": 3, "XDG_DESKTOP_DIR": 4, "XDG_MUSIC_DIR": 5}
	b, _ := os.ReadFile(conf + "/user-dirs.dirs")
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if i, known := keys[k]; ok && known {
			dirs[i].Path = strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
		}
	}
	return dirs
}

func listSpots() []spot {
	out := []spot{}
	for _, d := range userDirs() {
		if fi, err := os.Stat(d.Path); err == nil && fi.IsDir() && filepath.Clean(d.Path) != homeDir() {
			out = append(out, d)
		}
	}
	return out
}

func documentsDir() string {
	for _, d := range userDirs() {
		if d.Name == "Documents" {
			return d.Path
		}
	}
	return homeDir()
}

func dataDir() string {
	d := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(d) {
		d = homeDir() + "/.local/share"
	}
	return d + "/heard-that"
}

// lockData makes sure only one copy of the app works in the data folder.
func lockData(dir string) bool {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	held = f // for as long as the app runs
	return !errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

var held *os.File

func start(name string, args ...string) error {
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func reveal(path string) error {
	u := (&url.URL{Scheme: "file", Path: path}).String()
	c := exec.Command("dbus-send", "--session", "--print-reply", "--dest=org.freedesktop.FileManager1", "--type=method_call",
		"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems",
		"array:string:"+strings.ReplaceAll(u, ",", "%2C"), "string:")
	if c.Run() == nil {
		return nil
	}
	return start("xdg-open", filepath.Dir(path))
}

func openFile(path string) error { return start("xdg-open", path) }

func hasPicker() bool {
	for _, n := range []string{"zenity", "kdialog"} {
		if _, err := exec.LookPath(n); err == nil {
			return true
		}
	}
	return loadGTK() == nil
}

func pickFolder() (string, error) {
	self, _ := os.Executable()
	tries := [][]string{
		{"kdialog", "--title", "Choose a folder to listen to", "--getexistingdirectory", homeDir()},
		{"zenity", "--file-selection", "--directory", "--title=Choose a folder to listen to"},
		{self, "-pick"},
	}
	if !strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "KDE") {
		tries[0], tries[1] = tries[1], tries[0]
	}
	for _, t := range tries {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		out, err := exec.Command(t[0], t[1:]...).Output()
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return "", nil // cancelled
		}
		if err == nil {
			return strings.TrimRight(string(out), "\n"), nil
		}
	}
	return "", errors.New("no folder picker")
}
