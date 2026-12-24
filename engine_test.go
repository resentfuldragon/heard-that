package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// The numbers come from a C program compiled against the engine's own header.
func TestEngineLayout(t *testing.T) {
	var r cRecognizer
	var m cModel
	var v cVad
	var s cSegment
	var o cResult
	for _, x := range []struct {
		name      string
		got, want uintptr
	}{
		{"recognizer", unsafe.Sizeof(r), 640}, {"model", unsafe.Sizeof(m), 520}, {"vad", unsafe.Sizeof(v), 88},
		{"segment", unsafe.Sizeof(s), 24}, {"result", unsafe.Sizeof(o), 128},
		{"whisper", unsafe.Offsetof(m.whisper), 40}, {"tokens", unsafe.Offsetof(m.tokens), 96}, {"sense voice", unsafe.Offsetof(m.senseVoice), 152},
		{"canary", unsafe.Offsetof(m.canary), 248}, {"funasr", unsafe.Offsetof(m.funasr), 312}, {"qwen", unsafe.Offsetof(m.qwen), 408},
		{"cohere", unsafe.Offsetof(m.cohere), 472}, {"kaldi", unsafe.Offsetof(m.kaldi), 512},
		{"method", unsafe.Offsetof(r.method), 544}, {"blank penalty", unsafe.Offsetof(r.blankPenalty), 592}, {"ctc", unsafe.Offsetof(r.ctc), 624},
		{"segment times", unsafe.Offsetof(o.segTimes), 88}, {"segment count", unsafe.Offsetof(o.segCount), 120}, {"ten vad", unsafe.Offsetof(v.ten), 56},
	} {
		if x.got != x.want {
			t.Errorf("%s: %d, want %d", x.name, x.got, x.want)
		}
	}
}

// ---- words and lines ----

func say(at float64, words ...string) []word {
	var out []word
	for i, w := range words {
		out = append(out, word{w, at + float64(i)*0.3})
	}
	return out
}

func TestWordsFromPieces(t *testing.T) {
	got := wordsOf([]piece{{" Al", 0, 0}, {"right", 0.2, 0}, {",", 0.3, 0}, {" it", 0.5, 0}, {" costs", 0.7, 0}, {"$", 1, 0}, {"2", 1.1, 0}, {".40", 1.2, 0}, {".", 1.4, 0}}, 10)
	var s []string
	for _, w := range got {
		s = append(s, w.text)
	}
	if strings.Join(s, "|") != "Alright,|it|costs|$2.40." || got[1].at != 10.5 {
		t.Errorf("%q %v", s, got)
	}
}

func TestLines(t *testing.T) {
	ws := say(0, strings.Fields("Good morning everyone. Dr. Lee is not here today, so I will do the talk about bees and flowers, and after that we can all go outside to look at the new garden behind the old library.")...)
	ws = append(ws, say(60, "Right,", "back", "again.")...)
	lines := linesOf(ws, 61)
	if len(lines) < 4 || lines[0].Text != "Good morning everyone." || lines[len(lines)-1].Text != "Right, back again." {
		t.Fatalf("%+v", lines)
	}
	n := 0
	for i, l := range lines {
		n += len(strings.Fields(l.Text))
		if len(l.Words) != len(strings.Fields(l.Text)) {
			t.Errorf("%q has %d times", l.Text, len(l.Words))
		}
		if len(l.Text) > 104 {
			t.Errorf("too long: %q", l.Text)
		}
		if l.End < l.Start || i > 0 && l.Start < lines[i-1].End-0.01 {
			t.Errorf("times of %q: %v to %v", l.Text, l.Start, l.End)
		}
	}
	if n != len(ws) {
		t.Errorf("%d words became %d", len(ws), n)
	}
	if e := lines[len(lines)-2].End; e > 20 {
		t.Errorf("the line before the pause lasts until %v", e)
	}
	if !strings.HasPrefix(lines[1].Text, "Dr. Lee") {
		t.Errorf("cut after a title: %q", lines[1].Text)
	}
}

// ---- cutting sound ----

func TestCutSpeech(t *testing.T) {
	// Two short bits close together, a long silence, then 70 seconds without a pause.
	speech := []stretch{{2 * rate, 4 * rate}, {5 * rate, 9 * rate}, {200 * rate, 219 * rate}, {219 * rate, 238 * rate}, {238 * rate, 257 * rate}, {257 * rate, 270 * rate}}
	const total = 300 * rate
	pos := int64(0)
	read := func(p []float32) (int, error) {
		n := min(int64(len(p)), total-pos)
		for i := range p[:n] {
			p[i] = float32((pos + int64(i)) % 997)
		}
		pos += n
		if pos == total {
			return int(n), io.EOF
		}
		return int(n), nil
	}
	next := 0
	detect := func(p []float32) (out []stretch) {
		for next < len(speech) && (p == nil || speech[next].to+rate/2 <= pos) {
			out = append(out, speech[next])
			next++
		}
		return out
	}
	ch := make(chan chunk, 1000)
	if n := cutSpeech(read, detect, 1000, ch); n != total {
		t.Fatalf("read %d", n)
	}
	close(ch)
	covered := func(s float64) bool { return false }
	last := 1000.0
	for c := range ch {
		if c.upTo < last {
			t.Errorf("progress went back from %v to %v", last, c.upTo)
		}
		last = c.upTo
		if c.pcm == nil {
			continue
		}
		if len(c.pcm) > 30*rate {
			t.Errorf("%d seconds in one go", len(c.pcm)/rate)
		}
		at := int64(math.Round((c.from - 1000) * rate))
		for _, i := range []int{0, len(c.pcm) / 2, len(c.pcm) - 1} {
			if c.pcm[i] != float32((at+int64(i))%997) {
				t.Fatalf("the sound at %v is from somewhere else", c.from)
			}
		}
		was, from, to := covered, c.from-1000, c.from-1000+float64(len(c.pcm))/rate
		covered = func(s float64) bool { return was(s) || s >= from && s <= to }
	}
	if last != 1300 {
		t.Errorf("ended at %v", last)
	}
	for _, s := range speech {
		for x := float64(s.from) / rate; x < float64(s.to)/rate; x += 0.25 {
			if !covered(x) {
				t.Fatalf("second %v was left out", x)
			}
		}
	}
	if covered(50) || covered(290) {
		t.Error("silence was sent on")
	}
}

// ---- search ----

func libraryOf(texts map[string][]string) *library {
	l := newLibrary("")
	l.loaded = true
	mod := int64(1)
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range texts {
			if !yield(k) {
				return
			}
		}
	}) {
		var ls []line
		for i, s := range texts[name] {
			x := line{Start: float64(i * 5), End: float64(i*5 + 4), Text: s}
			for j := range strings.Fields(s) {
				x.Words = append(x.Words, uint16(j*30))
			}
			ls = append(ls, x)
		}
		p := filepath.Join(string(filepath.Separator)+"rec", name)
		mod++
		l.files[p] = &file{Path: p, Key: name, Mod: mod, Seconds: float64(len(ls) * 5)}
		tr := &transcript{Lines: ls, Done: true}
		l.texts[name] = &text{cur: tr, doc: l.idx.add(ls)}
	}
	return l
}

func marked(p place) string {
	var out []string
	for _, x := range p.Parts {
		if x.Mark {
			out = append(out, x.Text)
		}
	}
	return strings.Join(out, "|")
}

var talks = map[string][]string{
	"meeting.mp4": {"Somebody else wanted to know about the invoice for the bathroom job.", "I will send the invoice on Thursday after I have talked to the supplier in Rotterdam.",
		"The tiles were eighteen percent more expensive.", "It has not run since nineteen eighty-seven."},
	"voice.m4a":  {"Can you send me the photos?", "And the big invoices too, please.", "The keeper's key is in the cupboard."},
	"ankara.ogg": {"Toplantı Ankara'da, perşembe günü.", "Işıkları kapatmayı unutma İbrahim."},
	"suq.mp3":    {"السلام عليكم ورحمة الله", "كان جدي يبيع التَّوابل في السوق"},
	"tokyo.wav":  {"明日は東京に行きます。", "Le problème, c'est l'été à la crèche."},
	"radio.mp3":  {"The the the of the and a to the.", "He said it was the end of the line, and then the invoice came and I had to send it."},
}

func TestSearch(t *testing.T) {
	l := libraryOf(talks)
	for _, x := range []struct{ q, file, marks string }{
		{"send the invoice", "meeting.mp4", "send the invoice"},
		{"SEND THE INVOICE!", "meeting.mp4", "send the invoice"},
		{"rotterdam", "meeting.mp4", "Rotterdam"},
		{"talked to supplier", "meeting.mp4", "talked to|supplier"},
		{"18 percent", "meeting.mp4", "eighteen percent"},
		{"1987", "meeting.mp4", "nineteen eighty-seven"},
		{"Rotterdam tiles", "meeting.mp4", "Rotterdam|tiles"}, // over the end of a line
		{"keeper key", "voice.m4a", "keeper's key"},
		{"ankara", "ankara.ogg", "Ankara'da"},
		{"persembe gunu", "ankara.ogg", "perşembe günü"},
		{"isiklari", "ankara.ogg", "Işıkları"},
		{"ibrahim", "ankara.ogg", "İbrahim"},
		{"التوابل", "suq.mp3", "التَّوابل"},
		{"سوق", "suq.mp3", "السوق"},
		{"東京", "tokyo.wav", "東京"},
		{"probleme ete", "tokyo.wav", "problème|été"},
		{"creche", "tokyo.wav", "crèche"},
	} {
		a := l.search(x.q, false, "")
		if a.Count == 0 {
			t.Errorf("%q: nothing found", x.q)
			continue
		}
		if r := a.Results[0]; r.File.Name != x.file || marked(r.Places[0]) != x.marks || a.Close {
			t.Errorf("%q: %s %q, close %v", x.q, r.File.Name, marked(r.Places[0]), a.Close)
		}
	}
}

func TestSearchForgivesSlips(t *testing.T) {
	l := libraryOf(talks)
	for q, want := range map[string]string{"roterdam": "Rotterdam", "suplier": "supplier", "cup board": "cupboard", "invioce thursday": "invoice on Thursday", "bathrom job": "bathroom job"} {
		a := l.search(q, false, "")
		if a.Count == 0 || !a.Close {
			t.Errorf("%q: %d found, close %v", q, a.Count, a.Close)
			continue
		}
		if got := strings.ReplaceAll(marked(a.Results[0].Places[0]), "|", " on "); got != want {
			t.Errorf("%q: %q", q, got)
		}
	}
	// Remembered mostly wrong.
	for q, want := range map[string]string{"he will pay for the invoices before thursday morning": "meeting.mp4", "where did the housekeeper leave that key from the cupboard": "voice.m4a"} {
		if a := l.search(q, false, ""); a.Count == 0 || a.Results[0].File.Name != want {
			t.Errorf("%q: %+v", q, a)
		}
	}
	if a := l.search("zebra", false, ""); a.Count != 0 {
		t.Errorf("found a zebra: %+v", a)
	}
}

func TestSearchDetails(t *testing.T) {
	l := libraryOf(talks)
	a := l.search("send the invoice", false, "")
	if a.Results[0].Places[0].At != 5.6 {
		t.Errorf("starts at %v, want the second of the word", a.Results[0].Places[0].At)
	}
	if p := a.Results[0].Places[0]; p.Before == "" || p.After == "" {
		t.Error("the lines around it are missing")
	}
	// Quotes mean exactly that.
	if a := l.search(`"the invoices"`, false, ""); a.Count != 0 {
		t.Errorf("%+v", a)
	}
	if a := l.search(`"big invoices"`, false, ""); a.Count != 1 {
		t.Errorf("%+v", a)
	}
	// While typing, the last word may be unfinished.
	if a := l.search("rott", true, ""); a.Count != 1 {
		t.Errorf("typing: %+v", a)
	}
	if a := l.search("rott", false, ""); a.Count != 1 {
		t.Errorf("part of a word: %+v", a)
	}
	// Both forms of the word, in every file, but the word as it was typed first.
	if a := l.search("invoices", false, ""); a.Count != 4 || a.Results[0].File.Name != "voice.m4a" {
		t.Errorf("%d, first in %s", a.Count, a.Results[0].File.Name)
	}
	if a := l.search("the", false, ""); !strings.EqualFold(marked(a.Results[0].Places[0]), "the") {
		t.Errorf("%q", marked(a.Results[0].Places[0]))
	}
	if a := l.search("invoice", false, ""); a.Files != 3 || a.Count != 4 {
		t.Errorf("%d in %d files", a.Count, a.Files)
	}
	// Text comes back complete.
	for _, r := range a.Results {
		for _, p := range r.Places {
			s := ""
			for _, x := range p.Parts {
				s += x.Text
			}
			if !strings.Contains(strings.Join(talks[r.File.Name], " "), s) {
				t.Errorf("altered: %q", s)
			}
		}
	}
	for _, q := range []string{"", "  ", "!!", `"`, "''", strings.Repeat("the ", 60), "\xff\xfe", "a", "ا"} {
		l.search(q, true, "")
		l.search(q, false, "")
	}
	if a := l.search("the", false, ""); a.Count < 8 {
		t.Errorf("%d", a.Count)
	}
}

// ---- downloads ----

// shop serves the little archive in testdata as if it were the English model.
func shop(t *testing.T, h func(n int32, w http.ResponseWriter, r *http.Request, b []byte)) *model {
	b, err := os.ReadFile("testdata/tiny.tar.bz2")
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(n.Add(1), w, r, b) }))
	home, wait := modelHome, retryWait
	modelHome, retryWait = s.URL+"/", 5*time.Millisecond
	t.Cleanup(func() { s.Close(); modelHome, retryWait = home, wait })
	m := *models[0]
	m.size, m.disk, m.sum = int64(len(b)), 1<<20, tinySum
	return &m
}

const tinySum = "021aed721d0818689cf8d13606051e4cf4939e2ce3861625145d427448a472e1"

func whole(w http.ResponseWriter, r *http.Request, b []byte) {
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(b)))
}

func fetchNow(t *testing.T, m *model, home string) error {
	t.Helper()
	f := startFetch(m, home)
	select {
	case <-f.ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the download never ended")
	}
	if left, _ := filepath.Glob(filepath.Join(home, "*.new")); len(left) > 0 {
		t.Error("left behind:", left)
	}
	return f.err
}

func TestDownload(t *testing.T) {
	home := t.TempDir()
	m := shop(t, func(_ int32, w http.ResponseWriter, r *http.Request, b []byte) { whole(w, r, b) })
	if m.ready(home) {
		t.Fatal("ready too soon")
	}
	if err := fetchNow(t, m, home); err != nil || !m.ready(home) {
		t.Fatal(err, m.ready(home))
	}
	if list, _ := os.ReadDir(home); len(list) != 1 {
		t.Error("left over:", list)
	}
}

func TestDownloadCarriesOn(t *testing.T) {
	home := t.TempDir()
	var asked []string
	m := shop(t, func(n int32, w http.ResponseWriter, r *http.Request, b []byte) {
		asked = append(asked, r.Header.Get("Range"))
		if n <= 3 { // the line goes dead partway
			at := (int(n) - 1) * 50000
			w.Header().Set("Content-Length", fmt.Sprint(len(b)-at))
			if n > 1 {
				w.WriteHeader(http.StatusPartialContent)
			}
			w.Write(b[at : at+50000])
			return
		}
		whole(w, r, b)
	})
	if err := fetchNow(t, m, home); err != nil || !m.ready(home) {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != ",bytes=50000-,bytes=100000-,bytes=150000-" {
		t.Error(asked)
	}
}

// The internet is gone for longer than a few tries, but it was there.
func TestDownloadWaitsForInternet(t *testing.T) {
	home := t.TempDir()
	m := shop(t, func(n int32, w http.ResponseWriter, r *http.Request, b []byte) {
		if n > 1 && n < 12 {
			panic(http.ErrAbortHandler)
		}
		if n == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			w.Write(b[:50000])
			return
		}
		whole(w, r, b)
	})
	if err := fetchNow(t, m, home); err != nil || !m.ready(home) {
		t.Fatal(err)
	}
	// There never was any: somebody is waiting for an answer, so not for long.
	var tries atomic.Int32
	m = shop(t, func(int32, http.ResponseWriter, *http.Request, []byte) { tries.Add(1); panic(http.ErrAbortHandler) })
	if err := fetchNow(t, m, t.TempDir()); err == nil || tries.Load() > 10 {
		t.Errorf("kept trying without any internet: %d tries, %v", tries.Load(), err)
	}
}

func TestDownloadStoppedAndResumed(t *testing.T) {
	home := t.TempDir()
	half := make(chan bool)
	m := shop(t, func(n int32, w http.ResponseWriter, r *http.Request, b []byte) {
		if n == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			w.Write(b[:200000])
			w.(http.Flusher).Flush()
			half <- true
			<-r.Context().Done()
			return
		}
		if r.Header.Get("Range") == "" {
			t.Error("started from the beginning")
		}
		b2 := b // this server does not know ranges
		w.Write(b2)
	})
	f := startFetch(m, home)
	<-half
	for f.have.Load() < 200000 {
		time.Sleep(time.Millisecond)
	}
	f.stop()
	<-f.ended
	if f.err == nil || m.ready(home) {
		t.Fatal("not stopped")
	}
	if err := fetchNow(t, m, home); err != nil || !m.ready(home) {
		t.Fatal(err)
	}
}

func TestDownloadTrouble(t *testing.T) {
	flip := func(at int) func(int32, http.ResponseWriter, *http.Request, []byte) {
		return func(_ int32, w http.ResponseWriter, r *http.Request, b []byte) {
			b = slices.Clone(b)
			b[at] ^= 0x40
			whole(w, r, b)
		}
	}
	for name, x := range map[string]struct {
		h    func(int32, http.ResponseWriter, *http.Request, []byte)
		want error
	}{
		"damaged early": {flip(1000), errDamaged}, "damaged late": {flip(300000), errDamaged},
		"gone": {func(_ int32, w http.ResponseWriter, r *http.Request, _ []byte) { http.NotFound(w, r) }, errGone},
		"web page": {func(_ int32, w http.ResponseWriter, r *http.Request, b []byte) {
			w.Write([]byte("<html>sign in to the hotel wifi"))
		}, nil},
	} {
		home := t.TempDir()
		m := shop(t, x.h)
		err := fetchNow(t, m, home)
		if err == nil || m.ready(home) || x.want != nil && err != x.want {
			t.Errorf("%s: %v", name, err)
		}
		if whyFetch(err) == "" {
			t.Error("no explanation")
		}
		// The next try has to work.
		m = shop(t, func(_ int32, w http.ResponseWriter, r *http.Request, b []byte) { whole(w, r, b) })
		if err := fetchNow(t, m, home); err != nil {
			if err = fetchNow(t, m, home); err != nil {
				t.Errorf("%s, afterwards: %v", name, err)
			}
		}
	}
}

// ---- export ----

func TestExport(t *testing.T) {
	d := t.TempDir()
	lines := []line{{Start: 0.5, End: 3, Text: "Good morning."}, {Start: 2.9, End: 7.25, Text: "This is a long line that has to be broken into two halves for a screen."}, {Start: 3700, End: 3702, Text: "The end."}}
	rec := filepath.Join(d, "My talk.v2.mp4")
	p, err := export(rec, lines, "srt")
	if err != nil || filepath.Base(p) != "My talk.v2.srt" {
		t.Fatal(p, err)
	}
	b, _ := os.ReadFile(p)
	want := "1\r\n00:00:00,500 --> 00:00:02,900\r\nGood morning.\r\n\r\n2\r\n00:00:02,900 --> 00:00:07,250\r\nThis is a long line that has to be\r\nbroken into two halves for a screen.\r\n\r\n3\r\n01:01:40,000 --> 01:01:42,000\r\nThe end.\r\n\r\n"
	if string(b) != want {
		t.Errorf("%q", b)
	}
	if again, _ := export(rec, lines, "srt"); again != p {
		t.Error("the same text was saved twice:", again)
	}
	os.WriteFile(p, []byte("made by hand"), 0o644)
	p2, err := export(rec, lines, "srt")
	if err != nil || p2 == p {
		t.Fatal(p2, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "made by hand" {
		t.Error("somebody's own subtitles were replaced")
	}
	if p, err := export(rec, lines, "txt"); err != nil || filepath.Base(p) != "My talk.v2.txt" {
		t.Error(p, err)
	}
}

// ---- the library ----

func TestLibrarySurvives(t *testing.T) {
	d := t.TempDir()
	l := newLibrary(d)
	l.load()
	l.set = settings{Model: "english", Folders: []string{"/a"}}
	l.files["/a/b.mp3"] = &file{Path: "/a/b.mp3", Key: "k1", Seconds: 10}
	writeFile(l.textPath("k1", false), transcript{Model: "english", Done: true, Lines: []line{{Text: "hello there"}}})
	writeFile(l.textPath("k2", true), transcript{Model: "english", UpTo: 5, Lines: []line{{Text: "half of it"}}})
	os.WriteFile(l.textPath("k3", false), []byte(`{"model":`), 0o600)
	l.changed()
	if err := l.save(); err != nil {
		t.Fatal(err)
	}
	l = newLibrary(d)
	l.load()
	if l.set.Model != "english" || l.files["/a/b.mp3"] == nil || l.texts["k1"].cur == nil || l.texts["k2"].next.UpTo != 5 || l.texts["k3"] != nil {
		t.Errorf("%+v %+v", l.set, l.texts)
	}
	if a := l.search("hello", false, ""); a.Count != 1 {
		t.Error("not searchable after a restart")
	}
	os.WriteFile(filepath.Join(d, "library.json"), []byte("\x00\x00\x00"), 0o600)
	l = newLibrary(d)
	l.load()
	if !l.loaded || l.texts["k1"] == nil {
		t.Error("a damaged list took everything with it")
	}
}

func TestFolders(t *testing.T) {
	s := string(filepath.Separator)
	list, _ := addFolder(nil, s+"v"+s+"a")
	list, ok := addFolder(list, s+"v"+s+"ab")
	if len(list) != 2 || !ok {
		t.Error(list)
	}
	if _, ok := addFolder(list, s+"v"+s+"a"+s+"x"); ok {
		t.Error("added twice")
	}
	if list, _ = addFolder(list, s+"v"); len(list) != 1 {
		t.Error(list)
	}
	if !inside(s+"x", s) {
		t.Error("the top folder holds everything")
	}
}

// ---- the server ----

func startApp(t *testing.T, dir string) (*app, *client) {
	t.Helper()
	a := newApp(dir)
	url, err := a.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a.begin()
	t.Cleanup(a.finish)
	c := &client{t, a, "http://" + a.host, a.key}
	_ = url
	c.until("loaded", func(s status) bool { return s.Loaded })
	return a, c
}

type client struct {
	t         *testing.T
	a         *app
	base, key string
}

type status struct {
	Loaded, Paused             bool
	Waiting, Done, Failed, Old int
	Trouble                    string
	Scan                       any
}

func (c *client) call(method, path string, body, out any) int {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	r, _ := http.NewRequest(method, c.base+path, rd)
	r.Header.Set("X-Key", c.key)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s: %v in %.200q", path, err, b)
		}
	}
	return resp.StatusCode
}

func (c *client) status() (s status) {
	b, _ := json.Marshal(c.a.status())
	json.Unmarshal(b, &s)
	var x struct{ FailedFiles int }
	json.Unmarshal(b, &x)
	s.Failed = x.FailedFiles
	return s
}

func (c *client) until(what string, ok func(status) bool) {
	c.t.Helper()
	for start := time.Now(); !ok(c.status()); time.Sleep(20 * time.Millisecond) {
		if time.Since(start) > 90*time.Second {
			c.t.Fatalf("waited too long: %s: %+v", what, c.a.status())
		}
	}
}

func TestOnlyThePageGetsIn(t *testing.T) {
	a, c := startApp(t, t.TempDir())
	try := func(set func(*http.Request), method, path string) int {
		r, _ := http.NewRequest(method, c.base+path, strings.NewReader("{}"))
		set(r)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for name, x := range map[string]struct {
		set  func(*http.Request)
		m, p string
		want int
	}{
		"no key":          {func(*http.Request) {}, "GET", "/api/files", 403},
		"wrong key":       {func(r *http.Request) { r.Header.Set("X-Key", "x") }, "GET", "/api/files", 403},
		"other site":      {func(r *http.Request) { r.Header.Set("X-Key", a.key); r.Header.Set("Origin", "http://evil.example") }, "GET", "/api/files", 403},
		"other name":      {func(r *http.Request) { r.Header.Set("X-Key", a.key); r.Host = "evil.example" }, "GET", "/api/files", 403},
		"key in link":     {func(*http.Request) {}, "GET", "/api/files?k=" + a.key, 200},
		"posting by link": {func(*http.Request) {}, "POST", "/api/look?k=" + a.key, 403},
		"fine":            {func(r *http.Request) { r.Header.Set("X-Key", a.key) }, "GET", "/api/files", 200},
		"any file":        {func(r *http.Request) { r.Header.Set("X-Key", a.key) }, "GET", "/api/media?file=/etc/passwd", 404},
		"up the tree":     {func(*http.Request) {}, "GET", "/../main.go", 404},
	} {
		if got := try(x.set, x.m, x.p); got != x.want {
			t.Errorf("%s: %d, want %d", name, got, x.want)
		}
	}
	tick := strings.Split(a.link(), "?t=")[1]
	open := func(r *http.Request) { r.Header.Set("X-Ticket", tick) }
	if try(open, "POST", "/api/open") != 200 || try(open, "POST", "/api/open") != 403 {
		t.Error("the start link has to work once and only once")
	}
}

// ---- with the real engine ----

// Parts that nobody pointed to are skipped. Parts that somebody pointed to have to
// be there, or a wrong path would look like a pass.
func needEngine(t *testing.T) {
	if _, err := os.Stat(ffmpegPath()); err != nil {
		if d := os.Getenv("HEARD_THAT_ENGINE"); d != "" {
			t.Fatal("no engine in ", d)
		}
		t.Skip("no engine here; see deps.sh")
	}
}

// needModel gives a data folder that has the English model in it.
func needModel(t *testing.T) string {
	needEngine(t)
	home := os.Getenv("HEARD_THAT_MODELS")
	if home == "" {
		t.Skip("no speech model here; set HEARD_THAT_MODELS")
	}
	if !models[0].ready(home) {
		t.Fatal("no English model in ", home)
	}
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "models", "english"), 0o755)
	for _, f := range models[0].files() {
		if err := os.Link(filepath.Join(models[0].dir(home), f), filepath.Join(d, "models", "english", f)); err != nil {
			b, err := os.ReadFile(filepath.Join(models[0].dir(home), f))
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(d, "models", "english", f), b, 0o644)
		}
	}
	return d
}

var longAgo = time.Now().Add(-time.Hour)

func put(t *testing.T, path string, b []byte) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(path, longAgo, longAgo)
	return path
}

func recording(t *testing.T) []byte {
	b, err := os.ReadFile("testdata/kitchen.ogg")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func tone(seconds int) []byte {
	b := wavHeader(8000, int64(seconds*16000))
	for i := 0; i < seconds*8000; i++ {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(6000*math.Sin(float64(i)*0.35))))
	}
	return b
}

func TestFromFileToAnswer(t *testing.T) {
	d := needModel(t)
	rec := t.TempDir()
	rec = realPath(rec)
	first := put(t, filepath.Join(rec, "Ünïcode – تسجيل", "kitchen 'one' & 100%.ogg"), recording(t))
	put(t, filepath.Join(rec, "copy.ogg"), recording(t))
	put(t, filepath.Join(rec, "hum.wav"), tone(4))
	put(t, filepath.Join(rec, "broken.mp4"), []byte(strings.Repeat("not a film ", 500)))
	put(t, filepath.Join(rec, "code.ts"), []byte(strings.Repeat("export const x = 1;\n", 50)))
	put(t, filepath.Join(rec, ".hidden", "secret.ogg"), recording(t))
	put(t, filepath.Join(rec, "-i.ogg"), append(recording(t), 0))
	a, c := startApp(t, d)
	a.setting(func(s *settings) { s.Model = "english" })
	c.call("POST", "/api/folders", obj{"add": []string{rec}}, nil)
	c.until("all heard", func(s status) bool { return s.Scan == nil && s.Waiting == 0 && s.Done >= 3 })
	var list struct{ Files []fileView }
	c.call("GET", "/api/files", nil, &list)
	states := map[string]string{}
	for _, f := range list.Files {
		states[f.Name] = f.State
	}
	if fmt.Sprint(states) != "map[-i.ogg:done broken.mp4:broken copy.ogg:done hum.wav:done kitchen 'one' & 100%.ogg:done]" {
		t.Errorf("%v", states)
	}
	var ans answer
	c.call("GET", "/api/search?q=send+the+invoice", nil, &ans)
	if ans.Count != 2 || ans.Close || marked(ans.Results[0].Places[0]) != "send the invoice" {
		t.Fatalf("%+v", ans)
	}
	if at := ans.Results[0].Places[0].At; at < 3 || at > 5 {
		t.Errorf("said at %v", at)
	}
	var one struct {
		File  fileView
		Lines []struct {
			S, E float64
			T    string
		}
	}
	id := ""
	for _, f := range list.Files {
		if f.Name == filepath.Base(first) {
			id = f.ID
		}
	}
	c.call("GET", "/api/text?file="+id, nil, &one)
	if len(one.Lines) < 5 || one.File.Seconds < 26 || one.File.Seconds > 29 {
		t.Errorf("%+v", one)
	}

	// Moved files keep their transcript, removed ones go.
	moved := filepath.Join(rec, "renamed.ogg")
	os.Rename(first, moved)
	os.Remove(filepath.Join(rec, "copy.ogg"))
	c.call("POST", "/api/look", obj{}, nil)
	c.until("renamed", func(s status) bool {
		c.call("GET", "/api/files", nil, &list)
		return s.Scan == nil && slices.ContainsFunc(list.Files, func(f fileView) bool { return f.Name == "renamed.ogg" && f.State == "done" }) && len(list.Files) == 4
	})

	// Listening again keeps the old text until the new one is there.
	for _, f := range list.Files {
		if f.Name == "renamed.ogg" {
			id = f.ID
		}
	}
	c.call("POST", "/api/again", obj{"file": id}, nil)
	c.call("GET", "/api/search?q=rotterdam", nil, &ans)
	if ans.Count != 2 {
		t.Errorf("%d while listening again", ans.Count)
	}
	c.until("heard again", func(s status) bool { return s.Waiting == 0 })
	c.call("GET", "/api/search?q=rotterdam", nil, &ans)
	if ans.Count != 2 {
		t.Errorf("%d after listening again", ans.Count)
	}

	// The folder disappears, as when a drive is pulled out, and comes back.
	os.Rename(rec, rec+".gone")
	c.call("POST", "/api/look", obj{}, nil)
	c.until("away", func(s status) bool {
		c.call("GET", "/api/files", nil, &list)
		return s.Scan == nil && len(list.Files) == 4 && list.Files[0].Away
	})
	c.call("GET", "/api/search?q=rotterdam", nil, &ans)
	if ans.Count != 2 || !ans.Results[0].File.Away {
		t.Errorf("%+v", ans)
	}
	os.Rename(rec+".gone", rec)
	c.call("POST", "/api/folders", obj{"remove": rec}, nil)
	c.until("removed", func(s status) bool {
		c.call("GET", "/api/files", nil, &list)
		return len(list.Files) == 0
	})
}

func TestPauseAndCarryOn(t *testing.T) {
	d := needModel(t)
	rec := realPath(t.TempDir())
	// Ten times the same half minute, as one long recording.
	pcm := decode(t, "testdata/kitchen.ogg")
	long := wavHeader(rate, int64(len(pcm)*2*10))
	for range 10 {
		for _, v := range pcm {
			long = binary.LittleEndian.AppendUint16(long, uint16(int16(v*32767)))
		}
	}
	put(t, filepath.Join(rec, "long.wav"), long)
	a, c := startApp(t, d)
	a.setting(func(s *settings) { s.Model = "english" })
	c.call("POST", "/api/folders", obj{"add": []string{rec}}, nil)
	upTo := func() float64 {
		a.l.mu.RLock()
		defer a.l.mu.RUnlock()
		for _, x := range a.l.texts {
			if x.next != nil {
				return x.next.UpTo
			}
			return x.cur.UpTo
		}
		return 0
	}
	c.until("some of it heard", func(status) bool { return upTo() > 40 })
	c.call("POST", "/api/pause", obj{"on": true}, nil)
	c.until("let go", func(status) bool { a.ln.mu.Lock(); defer a.ln.mu.Unlock(); return a.ln.now == "" })
	at := upTo()
	if at > 260 {
		t.Skip("too fast to pause")
	}
	time.Sleep(300 * time.Millisecond)
	if upTo() != at {
		t.Error("it went on")
	}
	var ans answer
	c.call("GET", "/api/search?q=rotterdam", nil, &ans)
	if ans.Count == 0 {
		t.Error("what was heard so far can't be searched")
	}
	c.call("POST", "/api/pause", obj{"on": false}, nil)
	c.until("done", func(s status) bool { return s.Done == 1 })
	c.call("GET", "/api/search?q=supplier+in+rotterdam", nil, &ans)
	if ans.Count != 10 {
		t.Errorf("%d of 10 found", ans.Count)
	}
	for i, m := range ans.Results[0].Marks {
		if want := (float64(i)*27.4 + 5) / 274; math.Abs(m-want) > 0.02 {
			t.Errorf("mark %d at %v, want about %v", i, m, want)
		}
	}
}

func decode(t *testing.T, path string) []float32 {
	s, err := openSound(context.Background(), path, 0, rate)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var out []float32
	buf := make([]float32, 4096)
	for {
		n, err := s.read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			return out
		}
	}
}

// A file that is still being recorded has to wait; one that was just copied not.
func TestFreshFiles(t *testing.T) {
	needEngine(t)
	settleWait = 300 * time.Millisecond
	defer func() { settleWait = 3 * time.Second }()
	rec := realPath(t.TempDir())
	os.WriteFile(filepath.Join(rec, "copied.ogg"), recording(t), 0o644)
	os.WriteFile(filepath.Join(rec, "running.ogg"), recording(t), 0o644)
	stop := make(chan bool)
	go func() {
		f, _ := os.OpenFile(filepath.Join(rec, "running.ogg"), os.O_APPEND|os.O_WRONLY, 0)
		defer f.Close()
		for {
			select {
			case <-stop:
				stop <- true
				return
			case <-time.After(20 * time.Millisecond):
				f.Write([]byte{1})
			}
		}
	}()
	l := newLibrary(t.TempDir())
	l.load()
	l.set.Folders = []string{rec}
	if again := l.scan(t.Context()); !again || len(l.files) != 1 {
		t.Errorf("again %v, %d files", again, len(l.files))
	}
	stop <- true
	<-stop
	if again := l.scan(t.Context()); again || len(l.files) != 2 {
		t.Errorf("again %v, %d files", again, len(l.files))
	}
}

// A worker that dies costs one file, not the rest.
func TestWorkerDies(t *testing.T) {
	d := needModel(t)
	rec := realPath(t.TempDir())
	put(t, filepath.Join(rec, "a.ogg"), recording(t))
	put(t, filepath.Join(rec, "deadly.ogg"), append(recording(t), 1, 2, 3))
	t.Setenv("HEARD_THAT_DIE_ON", "deadly")
	a, c := startApp(t, d)
	a.setting(func(s *settings) { s.Model = "english" })
	c.call("POST", "/api/folders", obj{"add": []string{rec}}, nil)
	c.until("one done, one failed", func(s status) bool { return s.Done == 1 && s.Failed == 1 && s.Waiting == 0 })
}

func TestSoundInParts(t *testing.T) {
	needEngine(t)
	rec := realPath(t.TempDir())
	p := put(t, filepath.Join(rec, "x.ogg"), recording(t))
	m, err := probe(t.Context(), p)
	if err != nil || !m.sound || m.picture {
		t.Fatal(m, err)
	}
	get := func(rng string) (*httptest.ResponseRecorder, []byte) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		serveSound(w, r, p, m.seconds)
		return w, w.Body.Bytes()
	}
	w, all := get("")
	if w.Code != 200 || fmt.Sprint(len(all)) != w.Header().Get("Content-Length") || string(all[:4]) != "RIFF" {
		t.Fatal(w.Code, len(all), w.Header())
	}
	at := 44 + 10*24000*2
	w, some := get(fmt.Sprintf("bytes=%d-%d", at, at+99999))
	if w.Code != 206 || len(some) != 100000 {
		t.Fatal(w.Code, len(some))
	}
	// The same place in the sound, give or take a few samples.
	best := 0.0
	for off := -400; off <= 400; off++ {
		var xy, xx, yy float64
		for i := 0; i < 20000; i += 2 {
			x := float64(int16(binary.LittleEndian.Uint16(some[20000+i:])))
			y := float64(int16(binary.LittleEndian.Uint16(all[at+20000+i+off*2:])))
			xy, xx, yy = xy+x*y, xx+x*x, yy+y*y
		}
		best = max(best, xy/math.Sqrt(xx*yy+1))
	}
	if best < 0.95 {
		t.Errorf("the part does not match the whole: %.2f", best)
	}
	if w, b := get("bytes=0-1"); w.Code != 206 || string(b) != "RI" {
		t.Error("probe:", w.Code, b)
	}
	if w, _ := get("bytes=999999999-"); w.Code != 416 {
		t.Error("past the end:", w.Code)
	}
}
