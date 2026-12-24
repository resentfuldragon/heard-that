package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// serveSound plays the sound of any file as a plain WAV, converted while it is
// being read. It answers requests for any part of it, so the player can jump.
func serveSound(w http.ResponseWriter, r *http.Request, path string, seconds float64) {
	const hz, header = 24000, 44
	data := int64(seconds*hz) * 2
	total := data + header
	from, to := int64(0), total-1
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Accept-Ranges", "bytes")
	code := http.StatusOK
	if h, ok := strings.CutPrefix(r.Header.Get("Range"), "bytes="); ok && !strings.Contains(h, ",") {
		a, b, _ := strings.Cut(h, "-")
		if n, err := strconv.ParseInt(b, 10, 64); err == nil {
			if a == "" { // the last n bytes
				from = max(0, total-n)
			} else {
				to = min(to, n)
			}
		}
		if n, err := strconv.ParseInt(a, 10, 64); err == nil {
			from = n
		}
		if from > to {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, total))
		code = http.StatusPartialContent
	}
	w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	left := to - from + 1
	if from < header {
		h := wavHeader(hz, data)[from:min(header, to+1)]
		w.Write(h)
		left -= int64(len(h))
		from = header
	}
	if left <= 0 {
		return
	}
	at := from - header
	s, err := openSound(r.Context(), path, float64(at/2)/hz, hz)
	if err != nil {
		return
	}
	defer s.close()
	if at%2 == 1 {
		s.r.Discard(1)
	}
	n, _ := io.CopyN(w, s.r, left)
	// The length in the file's header may be a little off: fill up with silence.
	for zero := make([]byte, 32<<10); n < left && r.Context().Err() == nil; {
		m, err := w.Write(zero[:min(int64(len(zero)), left-n)])
		if err != nil {
			return
		}
		n += int64(m)
	}
}

func wavHeader(hz int, data int64) []byte {
	b := []byte("RIFF....WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00........\x02\x00\x10\x00data....")
	size := uint32(min(data, 1<<32-100))
	binary.LittleEndian.PutUint32(b[4:], size+36)
	binary.LittleEndian.PutUint32(b[24:], uint32(hz))
	binary.LittleEndian.PutUint32(b[28:], uint32(hz*2))
	binary.LittleEndian.PutUint32(b[40:], size)
	return b
}
