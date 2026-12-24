package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func stamp(s float64, comma bool) string {
	ms := int64(s*1000 + 0.5)
	if comma {
		return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
	}
	if ms >= 3600000 {
		return fmt.Sprintf("%d:%02d:%02d", ms/3600000, ms/60000%60, ms/1000%60)
	}
	return fmt.Sprintf("%d:%02d", ms/60000, ms/1000%60)
}

// subtitles writes a transcript in the format every player reads.
func subtitles(lines []line) string {
	var b strings.Builder
	for i, l := range lines {
		end := max(l.End, l.Start+0.8)
		if i+1 < len(lines) {
			end = max(min(end, lines[i+1].Start), l.Start+0.05)
		}
		fmt.Fprintf(&b, "%d\r\n%s --> %s\r\n%s\r\n\r\n", i+1, stamp(l.Start, true), stamp(end, true), wrap(l.Text, 44))
	}
	return b.String()
}

// wrap breaks a long subtitle into two lines of about the same length.
func wrap(s string, wide int) string {
	r := []rune(s)
	if len(r) <= wide {
		return s
	}
	best := -1
	for i, c := range r {
		if c == ' ' && (best < 0 || abs(2*i-len(r)) < abs(2*best-len(r))) {
			best = i
		}
	}
	if best < 0 {
		return s
	}
	return string(r[:best]) + "\r\n" + string(r[best+1:])
}

func abs(n int) int { return max(n, -n) }

// plainText writes a transcript to read: a paragraph with its time after every
// pause or half a minute or so.
func plainText(name string, lines []line) string {
	nl := "\n"
	if os.PathSeparator == '\\' {
		nl = "\r\n"
	}
	var b strings.Builder
	b.WriteString(name + nl)
	from := 0.0
	for i, l := range lines {
		if i == 0 || l.Start-lines[i-1].End > 2 || l.Start-from > 35 {
			from = l.Start
			b.WriteString(nl + "[" + stamp(l.Start, false) + "] ")
		} else {
			b.WriteByte(' ')
		}
		b.WriteString(l.Text)
	}
	b.WriteString(nl)
	return b.String()
}

// export saves a transcript next to its recording, or in the Documents folder if
// nothing can be written there. It never replaces a file.
func export(path string, lines []line, kind string) (string, error) {
	var body string
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	ext := ".txt"
	if kind == "srt" {
		ext, body = ".srt", subtitles(lines)
	} else {
		body = plainText(filepath.Base(path), lines)
	}
	var err error
	for _, dir := range []string{filepath.Dir(path), documentsDir()} {
		var p string
		if p, err = writeNew(dir, base, ext, body); err == nil {
			return p, nil
		}
	}
	return "", err
}

func writeNew(dir, base, ext, body string) (string, error) {
	if dir == "" {
		return "", os.ErrNotExist
	}
	for n := 1; n < 1000; n++ {
		p := filepath.Join(dir, base+ext)
		if n > 1 {
			p = filepath.Join(dir, fmt.Sprintf("%s.%d%s", base, n, ext)) // players still find film.2.srt
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			if b, err := os.ReadFile(p); err == nil && string(b) == body {
				return p, nil // saved before
			}
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(body)
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(p)
			return "", err
		}
		return p, nil
	}
	return "", errors.New("too many files with that name")
}
