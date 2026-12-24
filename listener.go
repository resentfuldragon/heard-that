package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// listener works through the recordings one by one, using a worker process.
type listener struct {
	l    *library
	wake chan struct{}

	mu      sync.Mutex
	first   string             // key of the recording to do next
	stop    context.CancelFunc // ends what is running now
	now     string             // path of the file being listened to
	key     string
	loading bool    // the speech model is being opened
	speed   float64 // seconds of sound per second
	trouble string  // why nothing can be listened to
	ended   chan struct{}
}

func newListener(l *library) *listener {
	return &listener{l: l, wake: make(chan struct{}, 1), ended: make(chan struct{})}
}

// nudge makes the listener look again at what there is to do. With drop, it lets
// go of what it is doing first; nothing heard so far is lost.
func (ln *listener) nudge(drop bool) {
	ln.mu.Lock()
	if drop && ln.stop != nil {
		ln.stop()
	}
	ln.trouble = ""
	ln.mu.Unlock()
	select {
	case ln.wake <- struct{}{}:
	default:
	}
}

func (ln *listener) run(ctx context.Context) {
	defer close(ln.ended)
	var w *worker
	defer func() { w.kill() }()
	crashes := map[string]int{}
	for ctx.Err() == nil {
		ln.mu.Lock()
		first, bad := ln.first, ln.trouble != ""
		ln.mu.Unlock()
		l := ln.l
		l.mu.RLock()
		m := modelByID(l.set.Model)
		language := l.set.Language
		var f file
		if l.loaded && !l.set.Paused && m != nil && !bad {
			if p := l.nextFile(first); p != nil {
				f = *p
			}
		}
		l.mu.RUnlock()
		if f.Path == "" || !m.ready(l.modelDir()) {
			w.kill() // gives the memory back
			w = nil
			select {
			case <-ctx.Done():
				return
			case <-ln.wake:
			}
			continue
		}
		if f.Key == first {
			ln.mu.Lock()
			ln.first = ""
			ln.mu.Unlock()
		}
		if w == nil || w.model != m || w.language != language {
			w.kill()
			w = nil
		}
		jctx, stop := context.WithCancel(ctx)
		ln.mu.Lock()
		ln.stop, ln.now, ln.key, ln.loading = stop, f.Path, f.Key, w == nil
		ln.mu.Unlock()
		if w == nil {
			var err error
			if w, err = startWorker(jctx, m, l.modelDir(), language); err != nil {
				if jctx.Err() == nil {
					log.Print("worker: ", err)
					ln.mu.Lock()
					ln.trouble = err.Error()
					ln.mu.Unlock()
				}
				ln.idle(stop)
				continue
			}
			ln.mu.Lock()
			ln.loading = false
			ln.mu.Unlock()
		}
		err := ln.hear(jctx, w, &f, m.id)
		stopped := jctx.Err() != nil
		ln.idle(stop)
		if err == nil {
			delete(crashes, f.Key)
			continue
		}
		w.kill()
		w = nil
		if stopped {
			continue
		}
		log.Print(filepath.Base(f.Path), ": ", err)
		if crashes[f.Key]++; crashes[f.Key] >= 2 {
			ln.fail(&f, "The speech engine stopped while listening to this.")
		}
	}
}

func (ln *listener) idle(stop context.CancelFunc) {
	stop()
	ln.mu.Lock()
	ln.stop, ln.now, ln.key, ln.loading = nil, "", "", false
	ln.mu.Unlock()
}

// hear has the worker listen to a file and keeps what it finds. An error means the
// worker is no longer usable.
func (ln *listener) hear(ctx context.Context, w *worker, f *file, model string) error {
	l := ln.l
	l.mu.Lock()
	t := l.texts[f.Key]
	if t == nil {
		t = &text{}
		l.texts[f.Key] = t
	}
	if t.next == nil || t.next.Model != model {
		t.next = &transcript{Model: model}
	}
	n := t.next
	n.Err = ""
	if t.cur == nil {
		l.idx.drop(t.doc)
		t.doc = l.idx.add(n.Lines)
	}
	from := n.UpTo
	l.mu.Unlock()
	store := func() {
		l.mu.RLock()
		c, current := *n, l.texts[f.Key] == t
		l.mu.RUnlock()
		if !current {
			return
		}
		if err := writeFile(l.textPath(f.Key, true), &c); err != nil {
			log.Print("save: ", err)
		}
	}
	if err := w.send(job{Path: f.Path, From: from}); err != nil {
		return err
	}
	lastSave, lastNews, start := time.Now(), time.Now(), time.Now()
	for {
		var m news
		var ok bool
		select {
		case m, ok = <-w.news:
			if !ok {
				store()
				return errors.New("the worker ended: " + w.last())
			}
		case <-ctx.Done():
			store()
			return ctx.Err()
		case <-time.After(10 * time.Minute):
			store()
			return errors.New("nothing heard from the worker for ten minutes")
		}
		switch {
		case m.Err != "":
			ln.fail(f, m.Err)
			return nil
		case m.Done:
			l.mu.Lock()
			if l.texts[f.Key] != t { // it was put back to the start meanwhile
				l.mu.Unlock()
				return nil
			}
			n.Done = true
			n.UpTo = max(n.UpTo, f.Seconds)
			t.cur, t.next = n, nil
			l.idx.drop(t.doc)
			t.doc = l.idx.add(n.Lines)
			l.changed()
			c := *n
			l.mu.Unlock()
			if err := writeFile(l.textPath(f.Key, false), &c); err != nil {
				log.Print("save: ", err)
			} else {
				os.Remove(l.textPath(f.Key, true))
			}
			return nil
		}
		l.mu.Lock()
		had := len(n.Lines)
		for _, x := range m.Lines {
			if !stuck(n.Lines, x) {
				n.Lines = append(n.Lines, x)
			}
		}
		if t.cur == nil {
			l.idx.extend(t.doc, n.Lines, had)
		}
		heard := m.UpTo - n.UpTo
		n.UpTo = max(n.UpTo, m.UpTo)
		l.changed()
		l.mu.Unlock()
		// A smoothed speed, for the time left.
		if d := time.Since(lastNews).Seconds(); heard > 5 && d > 0 {
			ln.mu.Lock()
			if s := heard / d; ln.speed == 0 {
				if time.Since(start) > 3*time.Second {
					ln.speed = (m.UpTo - from) / time.Since(start).Seconds()
				}
			} else {
				a := min(0.3, heard/600+0.02)
				ln.speed = 1 / ((1-a)/ln.speed + a/s) // averages time, not speed
			}
			ln.mu.Unlock()
			lastNews = time.Now()
		}
		if time.Since(lastSave) > 15*time.Second {
			store()
			lastSave = time.Now()
		}
	}
}

func (ln *listener) fail(f *file, why string) {
	l := ln.l
	l.mu.Lock()
	t := l.texts[f.Key]
	if t == nil {
		l.mu.Unlock()
		return
	}
	if t.next == nil {
		t.next = &transcript{Model: l.set.Model}
	}
	t.next.Err = why
	c := *t.next
	l.changed()
	l.mu.Unlock()
	writeFile(l.textPath(f.Key, true), &c)
}

// worker is the second process, which has the speech model open.
type worker struct {
	model    *model
	language string
	cmd      *exec.Cmd
	in       io.WriteCloser
	enc      *json.Encoder
	news     chan news
	quit     chan struct{}
	once     sync.Once
	mu       sync.Mutex
	tail     string // the end of what it wrote to its error output
}

func startWorker(ctx context.Context, m *model, home, language string) (*worker, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	w := &worker{model: m, language: language, cmd: exec.Command(self, "-listen"), news: make(chan news, 4), quit: make(chan struct{})}
	quiet(w.cmd)
	if w.in, err = w.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := w.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	w.cmd.Stderr = w
	if err := w.cmd.Start(); err != nil {
		return nil, err
	}
	w.enc = json.NewEncoder(w.in)
	go func() {
		defer close(w.news)
		dec := json.NewDecoder(bufio.NewReader(out))
		for {
			var n news
			if dec.Decode(&n) != nil {
				break
			}
			select {
			case w.news <- n:
			case <-w.quit:
			}
		}
		w.cmd.Wait()
	}()
	w.send(job{Model: m.id, Dir: m.dir(home), Language: language})
	select {
	case n, ok := <-w.news:
		if ok && n.Ready {
			return w, nil
		}
		w.kill()
		if n.Err != "" {
			return nil, errors.New(n.Err)
		}
		return nil, errors.New("the speech engine did not start: " + w.last())
	case <-ctx.Done():
		w.kill()
		return nil, ctx.Err()
	case <-time.After(3 * time.Minute):
		w.kill()
		return nil, errors.New("the speech engine took too long to start")
	}
}

func (w *worker) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail += string(p)
	if len(w.tail) > 2000 {
		w.tail = w.tail[len(w.tail)-1500:]
	}
	return len(p), nil
}

func (w *worker) last() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(w.tail)
}

func (w *worker) send(j job) error { return w.enc.Encode(j) }

// kill ends the worker and waits until it is gone.
func (w *worker) kill() {
	if w == nil {
		return
	}
	w.once.Do(func() { close(w.quit) })
	w.cmd.Process.Kill()
	for range w.news {
	}
}

// dropGone lets go of the current file if its folder was taken off the list.
func (ln *listener) dropGone() {
	ln.mu.Lock()
	now := ln.now
	ln.mu.Unlock()
	if now == "" {
		return
	}
	ln.l.mu.RLock()
	_, there := ln.l.files[now]
	ln.l.mu.RUnlock()
	if !there {
		ln.nudge(true)
	}
}
