package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// entry is one item in a folder.
type entry struct {
	name   string
	size   int64
	mod    int64 // nanoseconds
	dir    bool
	link   bool // junction or symlink: never followed
	cloud  bool // online only: reading it would download it
	system bool // hidden + system on Windows
	odd    bool // a name Windows itself trips over
}

// Folders that hold programs and their parts, never somebody's recordings.
var skipDirs = map[string]bool{"node_modules": true, "steamapps": true, "__pycache__": true}

var skipTop = map[string]bool{"appdata": true, "windows": true, "program files": true, "program files (x86)": true,
	"programdata": true, "$recycle.bin": true, "system volume information": true, "windowsapps": true}

func skipDir(path string, e entry) bool {
	n := strings.ToLower(e.name)
	if strings.HasPrefix(n, ".") || e.system || skipDirs[n] {
		return true
	}
	if runtime.GOOS == "windows" {
		return skipTop[n]
	}
	switch path {
	case "/proc", "/sys", "/dev", "/usr", "/boot", "/snap", "/lost+found":
		return true
	}
	return false
}

type found struct {
	path      string
	size, mod int64
}

// findMedia lists the videos and recordings in a folder and everything below it.
func findMedia(ctx context.Context, root string, each func(found)) error {
	list, err := listDir(root)
	if err != nil && len(list) == 0 {
		return err
	}
	for _, e := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := filepath.Join(root, e.name)
		switch {
		case e.link || e.cloud || e.odd:
		case e.dir:
			if !skipDir(p, e) {
				findMedia(ctx, p, each)
			}
		case e.size > 0 && isMedia(e.name) && !strings.HasPrefix(e.name, "._"): // those are leftovers from a Mac
			each(found{p, e.size, e.mod})
		}
	}
	return nil
}

// fingerprint tells recordings apart by what is in them, so a file that was moved,
// renamed or copied keeps its transcript.
func fingerprint(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	binary.Write(h, binary.LittleEndian, size)
	buf := make([]byte, 64<<10)
	for _, at := range []int64{0, size / 2, size - int64(len(buf))} {
		n, err := f.ReadAt(buf, max(0, at))
		if err != nil && err != io.EOF {
			return "", err
		}
		if at == 0 && !reallyMedia(path, buf[:n]) {
			return "", errNotMedia
		}
		h.Write(buf[:n])
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// reallyMedia weeds out program source files, which share the ending .ts and .mts
// with recordings from cameras and TV.
func reallyMedia(path string, head []byte) bool {
	switch extOf(path) {
	case "ts", "mts", "m2ts":
		return len(head) > 200 && (head[0] == 0x47 || head[4] == 0x47)
	}
	return true
}

// cleanFolder turns what somebody picked or typed into a full path.
func cleanFolder(p string) (string, bool) {
	p = strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"`))
	if p == "" {
		return "", false
	}
	if len(p) == 2 && p[1] == ':' {
		p += `\`
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			p = h + p[1:]
		}
	}
	full, err := filepath.Abs(p)
	if err != nil {
		return p, false
	}
	full = realPath(full)
	fi, err := os.Stat(full)
	return full, err == nil && fi.IsDir()
}

// inside reports whether path is dir or somewhere below it.
func inside(path, dir string) bool {
	a, b := foldPath(path), foldPath(dir)
	return a == b || strings.HasPrefix(a, strings.TrimRight(b, `\/`)+string(filepath.Separator))
}

// addFolder puts a folder on the list and drops those it already covers. It
// returns false if the folder was covered itself.
func addFolder(list []string, dir string) ([]string, bool) {
	for _, f := range list {
		if inside(dir, f) {
			return list, false
		}
	}
	list = slices.DeleteFunc(slices.Clone(list), func(f string) bool { return inside(f, dir) })
	return append(list, dir), true
}
