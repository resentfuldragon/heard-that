//go:build linux

package main

import (
	"io/fs"
	"os"
	"path/filepath"
)

func toEntry(fi fs.FileInfo) entry {
	m := fi.Mode()
	e := entry{name: fi.Name(), mod: fi.ModTime().UnixNano(), dir: m.IsDir()}
	switch {
	case m.IsRegular():
		e.size = fi.Size()
	case !m.IsDir():
		e.link = true
	}
	return e
}

func listDir(path string) ([]entry, error) {
	list, err := os.ReadDir(path)
	out := make([]entry, 0, len(list))
	for _, d := range list {
		if fi, e := d.Info(); e == nil {
			out = append(out, toEntry(fi))
		}
	}
	return out, err
}

// realPath follows links, so a folder has one name only.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// foldPath makes two spellings of the same path equal.
func foldPath(p string) string { return p }
