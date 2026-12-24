package main

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
)

// model is one of the speech models to choose from. They are too big to ship with
// the app, so each is fetched once, from the speech engine's own releases on GitHub.
type model struct {
	id      string
	archive string // also the folder name inside it
	size    int64
	sum     string
	disk    int64 // size once unpacked

	whisper                  bool
	encoder, decoder, joiner string
	tokens                   string
}

var modelHome = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/"

var models = []*model{
	{id: "english", archive: "sherpa-onnx-nemo-parakeet_tdt_transducer_110m-en-36000-int8", size: 108035095,
		sum: "f628312e9fdf8686374cb01a69425c41732529d540860311f16f37cbc32cfe9b", disk: 136490421,
		encoder: "encoder.int8.onnx", decoder: "decoder.int8.onnx", joiner: "joiner.int8.onnx", tokens: "tokens.txt"},
	{id: "european", archive: "sherpa-onnx-nemo-parakeet-tdt-0.6b-v3-int8", size: 488251891,
		sum: "a2bc508667e1016024d4a335627c1f3d866a0b9e70a2279fed299b18e756e3d1", disk: 671607391,
		encoder: "encoder.int8.onnx", decoder: "decoder.int8.onnx", joiner: "joiner.int8.onnx", tokens: "tokens.txt"},
	{id: "any", archive: "sherpa-onnx-whisper-turbo", size: 563790207,
		sum: "b11acbbcd660b44a8e0df33724feb5aaa709cf65668f2823d59f656312544f22", disk: 1036613791,
		whisper: true, encoder: "turbo-encoder.int8.onnx", decoder: "turbo-decoder.int8.onnx", tokens: "turbo-tokens.txt"},
}

func modelByID(id string) *model {
	for _, m := range models {
		if m.id == id {
			return m
		}
	}
	return nil
}

func (m *model) files() []string {
	out := []string{m.encoder, m.decoder, m.tokens}
	if m.joiner != "" {
		out = append(out, m.joiner)
	}
	return out
}

func (m *model) dir(home string) string { return filepath.Join(home, m.id) }

// ready reports whether the model is there. Its folder only gets this name once
// everything in it has been checked.
func (m *model) ready(home string) bool {
	for _, f := range m.files() {
		if fi, err := os.Stat(filepath.Join(m.dir(home), f)); err != nil || fi.Size() == 0 {
			return false
		}
	}
	return true
}

// fetch is a running download.
type fetch struct {
	m      *model
	have   atomic.Int64
	stop   context.CancelFunc
	ended  chan struct{}
	unpack atomic.Bool // all there, still being unpacked
	lost   atomic.Bool // no connection just now, trying again
	err    error       // set before ended is closed
}

func startFetch(m *model, home string) *fetch {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fetch{m: m, stop: cancel, ended: make(chan struct{})}
	go func() {
		defer close(f.ended)
		defer cancel()
		f.err = f.run(ctx, home)
	}()
	return f
}

var errNoSpace = errors.New("not enough free space")

func (f *fetch) run(ctx context.Context, home string) error {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	part := filepath.Join(home, f.m.archive+".tar.bz2")
	var have int64
	if fi, err := os.Stat(part); err == nil {
		have = fi.Size()
	}
	if have > f.m.size {
		os.Remove(part)
		have = 0
	}
	if free, ok := freeSpace(home); ok && free < uint64(f.m.size-have+f.m.disk+200<<20) {
		return errNoSpace
	}
	tmp := f.m.dir(home) + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	out, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	f.have.Store(have)

	// Unpack while the rest is still coming in, which hides most of the wait.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	tail := &follower{f: out, end: f.m.size, have: &f.have, ctx: ctx, more: make(chan struct{}, 1)}
	sum := sha256.New()
	unpacked := make(chan error, 1)
	go func() {
		err := unpackModel(io.TeeReader(tail, sum), f.m, tmp)
		if err == nil {
			_, err = io.Copy(sum, tail) // whatever follows the last file
		}
		if err != nil && ctx.Err() == nil {
			cancel(err)
		}
		unpacked <- err
	}()
	err = f.download(ctx, out, tail.more)
	if err != nil {
		cancel(err)
	}
	f.unpack.Store(err == nil)
	uerr := <-unpacked
	if err != nil && context.Cause(ctx) != err && uerr != nil {
		err = uerr // the unpacking failed first and stopped the download
	}
	if err == nil {
		err = uerr
	}
	if err == nil && hex.EncodeToString(sum.Sum(nil)) != f.m.sum {
		err = errDamaged
	}
	out.Close()
	if err != nil {
		os.RemoveAll(tmp)
		if errors.Is(err, errDamaged) {
			os.Remove(part) // start afresh next time
		}
		return err
	}
	os.RemoveAll(f.m.dir(home))
	if err := os.Rename(tmp, f.m.dir(home)); err != nil {
		return err
	}
	os.Remove(part)
	return nil
}

var errDamaged = errors.New("the download arrived damaged")

// download fetches what is missing, carrying on after interruptions.
func (f *fetch) download(ctx context.Context, out *os.File, more chan<- struct{}) error {
	fails, begun := 0, f.have.Load()
	for f.have.Load() < f.m.size {
		before := f.have.Load()
		err := f.request(ctx, out, more)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			continue
		}
		if errors.Is(err, errGone) || isDiskFull(err) {
			return err
		}
		if f.have.Load() > before {
			fails = 0
		}
		// Somebody who has just pressed the button hears soon that it can't work. A
		// download that was running waits some ten minutes for the internet to return.
		most := 4
		if f.have.Load() > begun {
			most = 40
		}
		if fails++; fails > most {
			return err
		}
		f.lost.Store(true)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(min(fails*fails, 16)) * retryWait):
		}
	}
	return nil
}

var (
	errGone   = errors.New("the model is not at its address any more")
	retryWait = time.Second
)

func (f *fetch) request(ctx context.Context, out *os.File, more chan<- struct{}) error {
	// Give up on a connection that has gone quiet; the next try carries on.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	quiet := time.AfterFunc(40*time.Second, cancel)
	defer quiet.Stop()
	r, err := http.NewRequestWithContext(ctx, "GET", modelHome+f.m.archive+".tar.bz2", nil)
	if err != nil {
		return err
	}
	at := f.have.Load()
	if at > 0 {
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-", at))
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK && at > 0: // it will not carry on: skip what we have
		if _, err := io.CopyN(io.Discard, resp.Body, at); err != nil {
			return err
		}
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusPartialContent:
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		return errGone
	default:
		return errors.New("the server answered " + resp.Status)
	}
	buf := make([]byte, 256<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			quiet.Reset(40 * time.Second)
			n = int(min(int64(n), f.m.size-at))
			if _, err := out.WriteAt(buf[:n], at); err != nil {
				return err
			}
			at += int64(n)
			f.have.Store(at)
			f.lost.Store(false)
			select {
			case more <- struct{}{}:
			default:
			}
		}
		if err == io.EOF || at >= f.m.size {
			if at < f.m.size {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// follower reads a file that is still growing.
type follower struct {
	f    *os.File
	at   int64
	end  int64
	have *atomic.Int64
	ctx  context.Context
	more chan struct{}
}

func (t *follower) Read(p []byte) (int, error) {
	for {
		if t.at >= t.end {
			return 0, io.EOF
		}
		if h := t.have.Load(); h > t.at {
			n, err := t.f.ReadAt(p[:min(int64(len(p)), h-t.at)], t.at)
			t.at += int64(n)
			if n > 0 {
				err = nil
			}
			return n, err
		}
		select {
		case <-t.ctx.Done():
			return 0, context.Cause(t.ctx)
		case <-t.more:
		}
	}
}

// unpackModel takes the files the model needs out of its archive.
func unpackModel(r io.Reader, m *model, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	want := m.files()
	tr := tar.NewReader(bzip2.NewReader(r))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return damaged(err)
		}
		name := filepath.Base(h.Name)
		i := slices.Index(want, name)
		if i < 0 || h.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			return damaged(err)
		}
		want = slices.Delete(want, i, i+1)
	}
	if len(want) > 0 {
		return errDamaged
	}
	return nil
}

func damaged(err error) error {
	var s bzip2.StructuralError
	if errors.As(err, &s) || errors.Is(err, tar.ErrHeader) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errDamaged
	}
	return err
}
