package main

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// file is a video or recording on disk.
type file struct {
	Path    string  `json:"path"`
	Size    int64   `json:"size"`
	Mod     int64   `json:"mod"`
	Key     string  `json:"key"` // fingerprint, which leads to its transcript
	Seconds float64 `json:"seconds"`
	Video   bool    `json:"video,omitempty"`
	Codec   string  `json:"codec,omitempty"` // of the sound
	Skip    string  `json:"skip,omitempty"`  // why there is nothing to listen to: silent, short or broken
	away    bool    // its folder cannot be reached right now
}

func (f *file) id() string {
	h := fnv.New64a()
	h.Write([]byte(f.Path))
	return strconv.FormatUint(h.Sum64(), 36)
}

// transcript is what was heard in a recording.
type transcript struct {
	Model string  `json:"model"`
	Lines []line  `json:"lines"`
	UpTo  float64 `json:"upTo"` // everything before this second is done
	Done  bool    `json:"done"`
	Err   string  `json:"err,omitempty"`
}

// text holds the transcript in use and, while listening again, the next one.
type text struct {
	cur, next *transcript
	doc       *doc // for searching
}

func (t *text) shown() *transcript {
	if t.cur != nil {
		return t.cur
	}
	return t.next
}

type settings struct {
	Model    string   `json:"model"`
	Folders  []string `json:"folders"`
	Paused   bool     `json:"paused,omitempty"`
	Language string   `json:"language,omitempty"` // for the model that knows them all; empty means find out
	Look     string   `json:"look,omitempty"`     // light or dark; empty means like the rest of the PC
}

// library is everything the app knows, kept in memory and saved in its data folder.
type library struct {
	dir string

	mu      sync.RWMutex
	set     settings
	files   map[string]*file // by path
	texts   map[string]*text // by key
	idx     *index
	version int // goes up whenever a list on the page would look different
	loaded  bool
	saved   int // version last written

	scanning  bool
	looked    int // files looked at in this scan
	lookTotal int
	rescan    chan struct{}
}

var errNotMedia = errors.New("not a recording")

func newLibrary(dir string) *library {
	return &library{dir: dir, files: map[string]*file{}, texts: map[string]*text{}, idx: newIndex(), rescan: make(chan struct{}, 1)}
}

func (l *library) textPath(key string, next bool) string {
	name := key + ".json"
	if next {
		name = key + ".part.json"
	}
	return filepath.Join(l.dir, "text", name)
}

func (l *library) modelDir() string { return filepath.Join(l.dir, "models") }

type savedLibrary struct {
	settings
	Files []*file `json:"files"`
}

// load reads everything back at the start.
func (l *library) load() {
	os.MkdirAll(filepath.Join(l.dir, "text"), 0o700)
	var s savedLibrary
	b, err := os.ReadFile(filepath.Join(l.dir, "library.json"))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print("library: ", err)
		os.Rename(filepath.Join(l.dir, "library.json"), filepath.Join(l.dir, "library.damaged.json"))
	}
	l.mu.Lock()
	l.set = s.settings
	if modelByID(l.set.Model) == nil {
		l.set.Model = ""
	}
	used := map[string]bool{}
	for _, f := range s.Files {
		if f == nil || f.Path == "" {
			continue
		}
		l.files[f.Path] = f
		used[f.Key] = true
	}
	l.mu.Unlock()
	list, _ := os.ReadDir(filepath.Join(l.dir, "text"))
	for _, d := range list {
		key, ok := strings.CutSuffix(d.Name(), ".json")
		if !ok {
			continue
		}
		key, next := strings.CutSuffix(key, ".part")
		p := filepath.Join(l.dir, "text", d.Name())
		if !used[key] {
			// Its recording is gone. Keep it for a while, in case that comes back.
			if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > 180*24*time.Hour {
				os.Remove(p)
				continue
			}
		}
		var t transcript
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if err := json.Unmarshal(b, &t); err != nil {
			log.Print(d.Name(), ": ", err)
			os.Remove(p) // it will be listened to again
			continue
		}
		l.mu.Lock()
		e := l.texts[key]
		if e == nil {
			e = &text{}
			l.texts[key] = e
		}
		if next {
			e.next = &t
		} else {
			e.cur = &t
		}
		e.doc = l.idx.add(e.shown().Lines)
		l.mu.Unlock()
	}
	l.mu.Lock()
	l.loaded = true
	l.version++
	l.saved = l.version
	l.mu.Unlock()
}

// writeFile replaces a file in one step, so a power cut never leaves half of one.
func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// save writes the list of files and the settings.
func (l *library) save() error {
	l.mu.RLock()
	s := savedLibrary{settings: l.set, Files: make([]*file, 0, len(l.files))}
	for _, f := range l.files {
		c := *f
		s.Files = append(s.Files, &c)
	}
	v, loaded := l.version, l.loaded
	l.mu.RUnlock()
	if !loaded {
		return nil
	}
	slices.SortFunc(s.Files, func(a, b *file) int { return strings.Compare(a.Path, b.Path) })
	err := writeFile(filepath.Join(l.dir, "library.json"), s)
	if err != nil {
		log.Print("save: ", err)
		return err
	}
	l.mu.Lock()
	l.saved = max(l.saved, v)
	l.mu.Unlock()
	return nil
}

func (l *library) changed() { // with l.mu held
	l.version++
}

func (l *library) look() {
	select {
	case l.rescan <- struct{}{}:
	default:
	}
}

const settleTime = 45 * time.Second // younger files may still be being written

var settleWait = 3 * time.Second

func young(f found) bool {
	age := time.Since(time.Unix(0, f.mod))
	return age < settleTime && age > -settleTime
}

// scan brings the list of files up to date with the folders. It reports whether
// some files were too fresh to look at.
func (l *library) scan(ctx context.Context) (again bool) {
	l.mu.Lock()
	folders := slices.Clone(l.set.Folders)
	l.scanning, l.looked, l.lookTotal = true, 0, 0
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.scanning = false
		l.changed()
		l.mu.Unlock()
		l.save()
	}()

	seen := map[string]bool{}
	lost := map[string]bool{} // folders that cannot be reached
	var fresh []found
	for _, dir := range folders {
		n := 0
		err := findMedia(ctx, dir, func(f found) {
			n++
			seen[f.path] = true
			l.mu.RLock()
			old := l.files[f.path]
			same := old != nil && old.Size == f.size && old.Mod == f.mod && old.Skip != skipBusy
			l.mu.RUnlock()
			if !same {
				fresh = append(fresh, f)
			}
		})
		lost[dir] = err != nil
		if n == 0 && err == nil { // a drive that was pulled out can leave an empty folder behind
			list, _ := listDir(dir)
			lost[dir] = len(list) == 0
		}
	}
	if ctx.Err() != nil {
		return false
	}
	l.mu.Lock()
	for p, f := range l.files {
		in := slices.IndexFunc(l.set.Folders, func(d string) bool { return inside(p, d) })
		away := in >= 0 && lost[l.set.Folders[in]]
		if in < 0 || (!seen[p] && !away) {
			delete(l.files, p)
			l.changed()
		} else if f.away != away {
			f.away = away
			l.changed()
		}
	}
	l.lookTotal = len(fresh)
	l.mu.Unlock()

	// The newest first: those are the ones somebody is most likely after.
	slices.SortFunc(fresh, func(a, b found) int { return int(max(-1, min(1, b.mod-a.mod))) })
	// Files that are only seconds old come last, and only if they have stopped growing.
	grown := slices.IndexFunc(fresh, func(f found) bool { return !young(f) })
	if grown < 0 {
		grown = len(fresh)
	}
	seenAt := time.Now()
	fresh = append(slices.Clone(fresh[grown:]), fresh[:grown]...)
	var wg sync.WaitGroup
	var mu sync.Mutex
	work := make(chan found)
	for range 3 {
		wg.Go(func() {
			for f := range work {
				ok := true
				if young(f) {
					select {
					case <-ctx.Done():
					case <-time.After(settleWait - time.Since(seenAt)):
					}
					fi, err := os.Stat(f.path)
					ok = err == nil && fi.Size() == f.size && fi.ModTime().UnixNano() == f.mod
				}
				if ok {
					l.meet(ctx, f)
				} else {
					mu.Lock()
					again = true
					mu.Unlock()
				}
				l.mu.Lock()
				l.looked++
				l.mu.Unlock()
			}
		})
	}
	for _, f := range fresh {
		if ctx.Err() != nil {
			break
		}
		work <- f
	}
	close(work)
	wg.Wait()
	return again
}

const (
	skipSilent = "silent" // no sound in it
	skipShort  = "short"
	skipBroken = "broken"
	skipBusy   = "busy" // could not be opened just now
)

// meet looks at a new or changed file for the first time.
func (l *library) meet(ctx context.Context, f found) {
	nf := &file{Path: f.path, Size: f.size, Mod: f.mod}
	key, err := fingerprint(f.path, f.size)
	switch {
	case errors.Is(err, errNotMedia):
		l.mu.Lock()
		delete(l.files, f.path)
		l.mu.Unlock()
		return
	case err != nil:
		nf.Skip = skipBusy
	default:
		nf.Key = key
		m, err := probe(ctx, f.path)
		if ctx.Err() != nil {
			return
		}
		nf.Seconds, nf.Video, nf.Codec = m.seconds, m.picture, m.codec
		switch {
		case errors.Is(err, errUnreadable):
			nf.Skip = skipBroken
		case err != nil:
			log.Print("probe: ", err)
			nf.Skip = skipBusy
		case !m.sound:
			nf.Skip = skipSilent
		case m.seconds > 0 && m.seconds < 1.5:
			nf.Skip = skipShort
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.ContainsFunc(l.set.Folders, func(d string) bool { return inside(f.path, d) }) {
		return // the folder was taken off the list meanwhile
	}
	l.files[f.path] = nf
	l.changed()
}

// state says where a file stands. l.mu must be held.
func (l *library) state(f *file) string {
	if f.Skip != "" {
		return f.Skip
	}
	t := l.texts[f.Key]
	switch {
	case t == nil:
		return "waiting"
	case t.cur != nil && t.cur.Done && t.next == nil:
		return "done"
	case t.next != nil && t.next.Err != "":
		return "failed"
	}
	return "waiting"
}

// nextFile picks what to listen to: first what was asked for, then new recordings
// from the newest on, then those to be done again. l.mu must be held.
func (l *library) nextFile(first string) *file {
	var best *file
	better := func(a, b *file) bool {
		ra, rb := l.texts[a.Key] != nil && l.texts[a.Key].cur != nil, l.texts[b.Key] != nil && l.texts[b.Key].cur != nil
		if ra != rb {
			return rb
		}
		if a.Mod != b.Mod {
			return a.Mod > b.Mod
		}
		return a.Path < b.Path
	}
	for _, f := range l.files {
		if f.away || l.state(f) != "waiting" {
			continue
		}
		if f.Key == first {
			return f
		}
		if best == nil || better(f, best) {
			best = f
		}
	}
	return best
}

// fileByID finds a file from the page. l.mu must be held.
func (l *library) fileByID(id string) *file {
	for _, f := range l.files {
		if f.id() == id {
			return f
		}
	}
	return nil
}

// redo marks a recording to be listened to again. The old transcript stays until
// the new one is finished. l.mu must be held.
func (l *library) redo(key, model string) {
	t := l.texts[key]
	if t == nil {
		return
	}
	if t.next != nil && t.next.Err == "" && t.next.Model == model {
		return
	}
	t.next = &transcript{Model: model}
	if t.cur == nil {
		t.doc = nil
		delete(l.texts, key)
		os.Remove(l.textPath(key, true))
	} else {
		writeFile(l.textPath(key, true), t.next)
	}
	l.changed()
}
