package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed ui
var uiFiles embed.FS

// app is the whole program state. The window talks to it over a loopback port
// that only accepts requests carrying the key made up at startup.
type app struct {
	key    string // needed on every request
	ticket string // in the start link, traded once for the key, since other users can see command lines
	used   atomic.Bool
	tmu    sync.Mutex // guards ticket and raise
	raise  func()     // brings the window to the front
	host   string
	open   atomic.Int32 // pages connected
	seen   atomic.Bool

	l      *library
	ln     *listener
	ctx    context.Context
	cancel context.CancelFunc
	scans  chan struct{} // closed when the scanning has ended

	mu     sync.Mutex
	fetch  *fetch
	failed string // why the last download did not work
	frames chan struct{}
	pics   map[string][]byte
}

type obj = map[string]any

func secret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func newApp(dir string) *app {
	a := &app{key: secret(), l: newLibrary(dir), scans: make(chan struct{}), frames: make(chan struct{}, 2), pics: map[string][]byte{}}
	a.ln = newListener(a.l)
	a.ctx, a.cancel = context.WithCancel(context.Background())
	return a
}

func (a *app) listen(addr string) (string, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	a.host = l.Addr().String()
	go (&http.Server{Handler: a.handler(), ReadHeaderTimeout: 10 * time.Second}).Serve(l)
	return a.link(), nil
}

// begin starts the work in the background.
func (a *app) begin() {
	b, _ := json.Marshal(obj{"host": a.host, "key": a.key})
	if err := os.WriteFile(filepath.Join(a.l.dir, "running.json"), b, 0o600); err != nil {
		log.Print(err)
	}
	go a.ln.run(a.ctx)
	go func() {
		defer close(a.scans)
		a.l.load()
		a.ln.nudge(false)
		a.l.look()
		for next := time.Duration(0); ; {
			var timer <-chan time.Time
			if next > 0 {
				timer = time.After(next)
			}
			select {
			case <-a.ctx.Done():
				return
			case <-a.l.rescan:
			case <-timer:
			}
			next = 10 * time.Minute
			if a.l.scan(a.ctx) {
				next = 20 * time.Second // something is still being recorded or copied
			}
			a.ln.nudge(false)
		}
	}()
}

// finish stops everything and saves. What was heard so far is kept.
func (a *app) finish() {
	a.mu.Lock()
	if a.fetch != nil {
		a.fetch.stop()
		<-a.fetch.ended
	}
	a.mu.Unlock()
	a.cancel()
	<-a.ln.ended
	<-a.scans
	a.l.save()
	os.Remove(filepath.Join(a.l.dir, "running.json"))
}

func (a *app) setRaise(f func()) {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	a.raise = f
}

// raiseOther asks the copy that is already running to come to the front.
func raiseOther(dir string) {
	var r struct{ Host, Key string }
	b, err := os.ReadFile(filepath.Join(dir, "running.json"))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return
	}
	q, err := http.NewRequest("POST", "http://"+r.Host+"/api/raise", strings.NewReader("{}"))
	if err != nil {
		return
	}
	q.Header.Set("X-Key", r.Key)
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	if resp, err := c.Do(q); err == nil {
		resp.Body.Close()
	}
}

// link makes a fresh start link; any earlier one stops working.
func (a *app) link() string {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	a.ticket = secret()
	a.used.Store(false)
	return "http://" + a.host + "/?t=" + a.ticket
}

// trade checks a ticket and uses it up.
func (a *app) trade(t string) bool {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	return same(t, a.ticket) && a.used.CompareAndSwap(false, true)
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// local turns away other web pages that try to reach the app through the browser.
func (a *app) local(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return r.Host == a.host && (o == "" || o == "http://"+a.host)
}

func (a *app) allowed(r *http.Request) bool {
	if !a.local(r) {
		return false
	}
	k := r.Header.Get("X-Key")
	if k == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		k = r.URL.Query().Get("k")
	}
	return same(k, a.key)
}

func (a *app) handler() http.Handler {
	ui, _ := fs.Sub(uiFiles, "ui")
	files := http.FileServerFS(ui)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})
	guarded := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !a.allowed(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			h(w, r)
		})
	}
	api := func(pattern string, h func(r *http.Request) any) {
		guarded(pattern, func(w http.ResponseWriter, r *http.Request) {
			v := h(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(v)
		})
	}

	mux.HandleFunc("POST /api/open", func(w http.ResponseWriter, r *http.Request) {
		if !a.local(r) || !a.trade(r.Header.Get("X-Ticket")) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(obj{"key": a.key})
	})
	api("POST /api/raise", func(r *http.Request) any {
		a.tmu.Lock()
		defer a.tmu.Unlock()
		if a.raise != nil {
			go a.raise()
		}
		return obj{}
	})
	api("GET /api/start", func(r *http.Request) any {
		list := []obj{}
		for _, m := range models {
			list = append(list, obj{"id": m.id, "size": m.size, "disk": m.disk})
		}
		_, err := os.Stat(ffmpegPath())
		return obj{"os": runtime.GOOS, "version": version, "models": list, "spots": listSpots(), "picker": hasPicker(),
			"broken": err != nil, "data": a.l.dir}
	})
	// The state of things, sent whenever it changes. The connection also tells
	// browser mode when the page has been closed.
	guarded("GET /api/live", a.live)
	api("GET /api/search", func(r *http.Request) any {
		return a.l.search(r.FormValue("q"), r.FormValue("typing") != "", r.FormValue("file"))
	})
	api("GET /api/files", func(r *http.Request) any {
		a.l.mu.RLock()
		defer a.l.mu.RUnlock()
		out := make([]fileView, 0, len(a.l.files))
		for _, f := range a.l.files {
			out = append(out, a.l.view(f))
		}
		slices.SortFunc(out, func(x, y fileView) int { return strings.Compare(x.Folder+x.Name, y.Folder+y.Name) })
		return obj{"files": out}
	})
	api("GET /api/text", func(r *http.Request) any {
		a.l.mu.RLock()
		defer a.l.mu.RUnlock()
		f := a.l.fileByID(r.FormValue("file"))
		if f == nil {
			return obj{"error": "That file isn't in your folders any more."}
		}
		from, _ := strconv.Atoi(r.FormValue("from"))
		lines, hits := a.l.read(f, r.FormValue("q"), max(0, from))
		return obj{"file": a.l.view(f), "lines": lines, "hits": hits}
	})
	api("GET /api/count", func(r *http.Request) any { // how much there is in a folder, before adding it
		dir, ok := cleanFolder(r.FormValue("dir"))
		if !ok {
			return obj{"n": 0}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		n, size := 0, int64(0)
		findMedia(ctx, dir, func(f found) {
			if e := extOf(f.path); e != "ts" && e != "mts" {
				n++
				size += f.size
			}
		})
		return obj{"n": n, "size": size, "more": ctx.Err() != nil}
	})
	api("POST /api/pick", func(r *http.Request) any {
		p, err := pickFolder()
		if err != nil {
			return obj{"error": "Couldn't open a folder picker"}
		}
		return obj{"path": p}
	})
	api("POST /api/folders", func(r *http.Request) any {
		var q struct {
			Add    []string
			Remove string
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			return obj{"error": "bad request"}
		}
		l := a.l
		l.mu.Lock()
		if !l.loaded {
			l.mu.Unlock()
			return obj{"error": "Still starting. Try again in a moment."}
		}
		list, problem := l.set.Folders, ""
		for _, p := range q.Add {
			dir, ok := cleanFolder(p)
			if !ok {
				problem = "Can't open " + p
				continue
			}
			var added bool
			if list, added = addFolder(list, dir); !added && len(q.Add) == 1 {
				problem = "That folder is already included."
			}
		}
		if q.Remove != "" {
			list = slices.DeleteFunc(slices.Clone(list), func(f string) bool { return f == q.Remove })
			for p := range l.files {
				if !slices.ContainsFunc(list, func(d string) bool { return inside(p, d) }) {
					delete(l.files, p)
				}
			}
		}
		l.set.Folders = list
		l.changed()
		l.mu.Unlock()
		l.save()
		l.look()
		a.ln.dropGone()
		if problem != "" {
			return obj{"error": problem}
		}
		return obj{}
	})
	api("POST /api/look", func(r *http.Request) any { a.l.look(); return obj{} })
	api("POST /api/pause", func(r *http.Request) any {
		var q struct{ On bool }
		json.NewDecoder(r.Body).Decode(&q)
		a.setting(func(s *settings) { s.Paused = q.On })
		a.ln.nudge(q.On)
		return obj{}
	})
	api("POST /api/first", func(r *http.Request) any { // listen to this one now
		f := a.fileOf(r)
		if f.Key == "" {
			return obj{"error": "That file isn't there any more."}
		}
		a.ln.mu.Lock()
		busy := a.ln.key == f.Key
		if !busy {
			a.ln.first = f.Key
		}
		a.ln.mu.Unlock()
		a.setting(func(s *settings) { s.Paused = false })
		a.ln.nudge(!busy)
		return obj{}
	})
	api("POST /api/again", func(r *http.Request) any { // with the model now in use
		var q struct {
			File string
			Old  bool // all that were heard with another model
		}
		json.NewDecoder(r.Body).Decode(&q)
		l := a.l
		n := 0
		l.mu.Lock()
		for _, f := range l.files {
			t := l.texts[f.Key]
			if t != nil && f.Skip == "" && (f.id() == q.File || q.Old && t.cur != nil && t.cur.Model != l.set.Model) {
				l.redo(f.Key, l.set.Model)
				n++
			}
			if f.id() == q.File && (f.Skip == skipBusy || f.Skip == skipBroken) {
				f.Size = 0 // so the scan looks at it afresh
				l.look()
			}
		}
		l.mu.Unlock()
		a.ln.nudge(false)
		return obj{"n": n}
	})
	api("POST /api/model", a.modelAction)
	api("POST /api/language", func(r *http.Request) any {
		var q struct{ Code string }
		json.NewDecoder(r.Body).Decode(&q)
		if len(q.Code) > 3 {
			return obj{"error": "bad request"}
		}
		a.setting(func(s *settings) { s.Language = q.Code })
		a.ln.nudge(true)
		return obj{}
	})
	api("POST /api/appearance", func(r *http.Request) any {
		var q struct{ Look string }
		json.NewDecoder(r.Body).Decode(&q)
		if q.Look == "" || q.Look == "light" || q.Look == "dark" {
			a.setting(func(s *settings) { s.Look = q.Look })
		}
		return obj{}
	})
	api("POST /api/export", func(r *http.Request) any {
		var q struct{ File, Kind string }
		json.NewDecoder(r.Body).Decode(&q)
		a.l.mu.RLock()
		f := a.l.fileByID(q.File)
		var lines []line
		if f != nil && a.l.texts[f.Key] != nil {
			lines = a.l.texts[f.Key].shown().Lines
		}
		a.l.mu.RUnlock()
		if len(lines) == 0 {
			return obj{"error": "There is nothing to save yet."}
		}
		p, err := export(f.Path, lines, q.Kind)
		if err != nil {
			log.Print("export: ", err)
			return obj{"error": "Couldn't save it: " + reason(err)}
		}
		return obj{"path": p, "name": filepath.Base(p), "beside": filepath.Dir(p) == filepath.Dir(f.Path)}
	})
	api("POST /api/show", func(r *http.Request) any {
		var q struct {
			File, Path string
			Play       bool
		}
		json.NewDecoder(r.Body).Decode(&q)
		p := q.Path
		if q.File != "" {
			a.l.mu.RLock()
			if f := a.l.fileByID(q.File); f != nil {
				p = f.Path
			}
			a.l.mu.RUnlock()
		} else if e := extOf(p); e != "srt" && e != "txt" { // only what was just saved
			return obj{"error": "bad request"}
		}
		if _, err := os.Stat(p); err != nil {
			return obj{"error": "It isn't there any more."}
		}
		err := error(nil)
		if q.Play && q.File != "" {
			err = openFile(p)
		} else {
			err = reveal(p)
		}
		if err != nil {
			return obj{"error": "Couldn't open it"}
		}
		return obj{}
	})
	guarded("GET /api/media", func(w http.ResponseWriter, r *http.Request) {
		f := a.fileOf(r)
		h, err := os.Open(f.Path)
		if err != nil {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		defer h.Close()
		if t := mimeOf(f.Path, f.Video); t != "" {
			w.Header().Set("Content-Type", t)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", time.Unix(0, f.Mod), h)
	})
	guarded("GET /api/sound", func(w http.ResponseWriter, r *http.Request) {
		f := a.fileOf(r)
		if f.Path == "" || f.Seconds <= 0 {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		serveSound(w, r, f.Path, f.Seconds)
	})
	guarded("GET /api/frame", a.frame)
	return mux
}

func (a *app) setting(change func(*settings)) {
	a.l.mu.Lock()
	change(&a.l.set)
	a.l.changed()
	a.l.mu.Unlock()
	a.l.save()
}

// fileOf finds the file a request is about; its fields are empty if there is none.
func (a *app) fileOf(r *http.Request) file {
	id := r.URL.Query().Get("file")
	if r.Method == http.MethodPost {
		var q struct{ File string }
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&q)
		id = q.File
	}
	a.l.mu.RLock()
	defer a.l.mu.RUnlock()
	if f := a.l.fileByID(id); f != nil {
		return *f
	}
	return file{}
}

func reason(err error) string {
	switch {
	case isDiskFull(err):
		return "the disk is full."
	case errors.Is(err, os.ErrPermission):
		return "there is no permission to write there."
	}
	return "the folder can't be written to."
}

func mimeOf(path string, video bool) string {
	switch extOf(path) {
	case "mp4", "m4v", "mov", "3gp":
		if !video {
			return "audio/mp4"
		}
		return "video/mp4" // also right for most .mov files, which players refuse by their own name
	case "m4a", "m4b":
		return "audio/mp4"
	case "webm", "weba":
		if !video {
			return "audio/webm"
		}
		return "video/webm"
	case "mkv", "mka":
		return "video/x-matroska"
	case "ogv":
		return "video/ogg"
	case "ogg", "oga", "opus":
		return "audio/ogg"
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	}
	return "application/octet-stream"
}

func (a *app) modelAction(r *http.Request) any {
	var q struct{ ID, Do string }
	json.NewDecoder(r.Body).Decode(&q)
	m := modelByID(q.ID)
	if m == nil {
		return obj{"error": "bad request"}
	}
	home := a.l.modelDir()
	a.mu.Lock()
	defer a.mu.Unlock()
	busy := func() bool { return a.fetch != nil && !ended(a.fetch.ended) }
	switch q.Do {
	case "use":
		if !m.ready(home) {
			if busy() {
				if a.fetch.m == m {
					return obj{}
				}
				a.fetch.stop()
				<-a.fetch.ended
			}
			a.failed = ""
			f := startFetch(m, home)
			a.fetch = f
			go func() {
				<-f.ended
				if f.err == nil {
					a.setting(func(s *settings) { s.Model = m.id })
					a.ln.nudge(true)
				} else if !errors.Is(f.err, context.Canceled) {
					log.Print("model: ", f.err)
					a.mu.Lock()
					a.failed = whyFetch(f.err)
					a.mu.Unlock()
				}
			}()
			return obj{}
		}
		a.setting(func(s *settings) { s.Model = m.id })
		a.ln.nudge(true)
	case "stop":
		if busy() && a.fetch.m == m {
			a.fetch.stop()
			<-a.fetch.ended
		}
	case "delete":
		a.l.mu.RLock()
		inUse := a.l.set.Model == m.id
		a.l.mu.RUnlock()
		if inUse || busy() && a.fetch.m == m {
			return obj{"error": "It is in use."}
		}
		os.RemoveAll(m.dir(home))
		os.Remove(filepath.Join(home, m.archive+".tar.bz2"))
		a.l.mu.Lock()
		a.l.changed()
		a.l.mu.Unlock()
	}
	return obj{}
}

func ended(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func whyFetch(err error) string {
	var dns *net.DNSError
	switch {
	case errors.Is(err, errNoSpace), isDiskFull(err):
		return "There isn't enough free space on this disk."
	case errors.Is(err, errGone):
		return "The model isn't at its address any more. Look for a newer version of Heard That."
	case errors.Is(err, errDamaged):
		return "It arrived damaged. Try again."
	case errors.As(err, &dns):
		return "github.com can't be reached. Check your internet connection."
	case errors.Is(err, os.ErrPermission):
		return "The model couldn't be saved on this PC."
	}
	return "The connection failed. What has arrived so far is kept, so you can carry on."
}

// status is what the page shows all the time.
func (a *app) status() obj {
	l, ln := a.l, a.ln
	s := obj{}
	a.mu.Lock()
	if f := a.fetch; f != nil && !ended(f.ended) {
		s["fetch"] = obj{"id": f.m.id, "have": f.have.Load(), "size": f.m.size, "unpack": f.unpack.Load(), "lost": f.lost.Load()}
	}
	if a.failed != "" {
		s["failed"] = a.failed
	}
	a.mu.Unlock()
	ln.mu.Lock()
	now, loading, speed, trouble := ln.now, ln.loading, ln.speed, ln.trouble
	ln.mu.Unlock()
	home := l.modelDir()
	have := []string{}
	for _, m := range models {
		if m.ready(home) {
			have = append(have, m.id)
		}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	s["loaded"], s["v"], s["model"], s["models"], s["folders"] = l.loaded, l.version, l.set.Model, have, l.set.Folders
	s["paused"], s["language"], s["look"], s["trouble"] = l.set.Paused, l.set.Language, l.set.Look, trouble
	if l.scanning {
		s["scan"] = obj{"n": l.looked, "of": l.lookTotal}
	}
	var all, done, waiting, failed, silent, old int
	var heard, left float64
	seen := map[string]bool{}
	away := map[string]bool{}
	for _, f := range l.files {
		if f.away {
			for _, d := range l.set.Folders {
				if inside(f.Path, d) {
					away[d] = true
				}
			}
		}
		if f.Skip != "" {
			if f.Skip != skipShort {
				silent++
			}
			continue
		}
		if seen[f.Key] {
			continue
		}
		seen[f.Key] = true
		all++
		t := l.texts[f.Key]
		upTo := 0.0
		if t != nil {
			if t.next != nil {
				upTo = t.next.UpTo
			}
			heard += t.shown().UpTo
			if t.cur != nil && t.cur.Model != l.set.Model && t.next == nil {
				old++
			}
		}
		switch l.state(f) {
		case "done":
			done++
		case "failed":
			failed++
		default:
			if f.away {
				continue
			}
			waiting++
			left += max(0, f.Seconds-upTo)
		}
		if f.Path == now {
			s["now"] = obj{"id": f.id(), "name": filepath.Base(f.Path), "done": min(1, upTo/max(f.Seconds, 1)), "loading": loading}
		}
	}
	s["all"], s["done"], s["waiting"], s["failedFiles"], s["silent"], s["old"] = all, done, waiting, failed, silent, old
	s["heard"], s["left"] = heard, left
	if speed > 0 {
		s["eta"] = left / speed
	}
	list := []string{}
	for d := range away {
		list = append(list, d)
	}
	slices.Sort(list)
	s["away"] = list
	return s
}

func (a *app) live(w http.ResponseWriter, r *http.Request) {
	a.open.Add(1)
	a.seen.Store(true)
	defer a.open.Add(-1)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	f, ok := w.(http.Flusher)
	if !ok {
		return
	}
	last := ""
	quiet := 0
	for {
		b, _ := json.Marshal(a.status())
		quiet++
		if s := string(b); s != last || quiet > 12 {
			if _, err := io.WriteString(w, "data: "+s+"\n\n"); err != nil {
				return
			}
			f.Flush()
			last, quiet = s, 0
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// frame sends a still from a video, two at a time at most.
func (a *app) frame(w http.ResponseWriter, r *http.Request) {
	f := a.fileOf(r)
	at, _ := strconv.ParseFloat(r.FormValue("at"), 64)
	wide := 320
	if r.FormValue("big") != "" {
		wide = 960
	}
	key := f.Key + strconv.FormatFloat(at, 'f', 0, 64) + "/" + strconv.Itoa(wide)
	a.mu.Lock()
	b := a.pics[key]
	a.mu.Unlock()
	if b == nil && f.Video {
		select {
		case a.frames <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		b, _ = frame(r.Context(), f.Path, at, wide)
		<-a.frames
		if b != nil {
			a.mu.Lock()
			if len(a.pics) > 400 {
				clear(a.pics)
			}
			a.pics[key] = b
			a.mu.Unlock()
		}
	}
	if b == nil {
		http.Error(w, "no picture", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(b)
}
