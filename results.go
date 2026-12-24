package main

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// part is a bit of a line; the marked ones are what was searched for.
type part struct {
	Text string `json:"t"`
	Mark bool   `json:"m,omitempty"`
}

type place struct { // a match, ready to show
	Line   int     `json:"line"`
	At     float64 `json:"at"` // when its first word is said
	Parts  []part  `json:"parts"`
	Before string  `json:"before,omitempty"`
	After  string  `json:"after,omitempty"`
	score  float64
}

type result struct {
	File   fileView  `json:"file"`
	Count  int       `json:"count"`
	Marks  []float64 `json:"marks"` // where in the recording the matches are, from 0 to 1
	Places []place   `json:"places"`
}

type answer struct {
	Results []result `json:"results"`
	Files   int      `json:"files"`
	Count   int      `json:"count"`
	Close   bool     `json:"close"` // only words that look alike were found
	Words   int      `json:"words"` // searched words that mean something
}

type fileView struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Folder  string  `json:"folder"`
	Video   bool    `json:"video,omitempty"`
	Seconds float64 `json:"seconds"`
	Date    int64   `json:"date"`
	State   string  `json:"state"`
	Done    float64 `json:"done"` // how much of it was listened to, from 0 to 1
	Text    bool    `json:"text,omitempty"`
	Away    bool    `json:"away,omitempty"`
	Copies  int     `json:"copies,omitempty"` // the same recording elsewhere
	Old     bool    `json:"old,omitempty"`    // heard with another model
	Why     string  `json:"why,omitempty"`
	Talk    string  `json:"talk,omitempty"`  // how much is said along the way, one digit per slice
	Plays   bool    `json:"plays,omitempty"` // a web page can play it as it is
}

const talkSlices = 120

// talkOf measures how many words fall into each slice of a recording, from 0 to 9.
func talkOf(lines []line, seconds float64) string {
	if len(lines) == 0 {
		return ""
	}
	seconds = max(seconds, lines[len(lines)-1].End, 1)
	var n [talkSlices]float64
	for _, l := range lines {
		for _, w := range l.Words {
			n[min(talkSlices-1, int((l.Start+float64(w)/100)/seconds*talkSlices))]++
		}
	}
	// Four words a second is about as fast as people talk; short recordings are
	// smoothed, since one word more or less says nothing.
	full := max(1, seconds/talkSlices*4)
	b := make([]byte, talkSlices)
	for i := range n {
		v := n[i]
		if seconds < 240 {
			v = (n[max(0, i-1)] + 2*n[i] + n[min(talkSlices-1, i+1)]) / 4
		}
		b[i] = '0' + byte(min(9, math.Ceil(v/full*9)))
	}
	return string(b)
}

// plays reports whether the web views on both systems handle a file. Films with
// cinema sound would play silently, without an error.
func plays(f *file) bool {
	switch extOf(f.Path) {
	case "mp4", "m4v", "mov", "m4a", "m4b", "3gp", "webm", "weba", "mkv", "mka", "ogg", "oga", "opus", "ogv", "mp3", "wav", "flac", "aac":
	default:
		return false
	}
	switch f.Codec {
	case "aac", "mp3", "opus", "vorbis", "flac", "pcm_s16le", "pcm_u8", "pcm_s24le", "pcm_f32le":
		return true
	}
	return false
}

// view describes a file for the page. l.mu must be held.
func (l *library) view(f *file) fileView {
	v := fileView{ID: f.id(), Name: filepath.Base(f.Path), Folder: filepath.Dir(f.Path), Video: f.Video, Seconds: f.Seconds,
		Date: f.Mod / 1e6, State: l.state(f), Away: f.away, Plays: plays(f)}
	if t := l.texts[f.Key]; t != nil && f.Skip == "" {
		s := t.shown()
		v.Text = len(s.Lines) > 0
		v.Talk = talkOf(s.Lines, f.Seconds)
		v.Old = t.cur != nil && t.cur.Model != l.set.Model
		w := t.next
		if w == nil {
			w = t.cur
		}
		v.Why = w.Err
		if w.Done {
			v.Done = 1
		} else if f.Seconds > 0 {
			v.Done = min(1, w.UpTo/f.Seconds)
		}
	}
	return v
}

const (
	placesShown = 4
	resultsMax  = 60
	marksMax    = 400
)

// search answers a search. only limits it to one file and then gives every match.
func (l *library) search(s string, typing bool, only string) answer {
	l.mu.RLock()
	defer l.mu.RUnlock()
	// Files by recording, the reachable copy first.
	owner := map[string]*file{}
	copies := map[string]int{}
	for _, f := range l.files {
		if f.Skip != "" || f.Key == "" || l.texts[f.Key] == nil {
			continue
		}
		copies[f.Key]++
		o := owner[f.Key]
		if o == nil || o.away && !f.away || o.away == f.away && f.Path < o.Path {
			owner[f.Key] = f
		}
	}
	if only != "" {
		f := l.fileByID(only)
		if f == nil {
			return answer{Results: []result{}}
		}
		owner = map[string]*file{f.Key: f}
	}
	q, hits := l.find(s, typing, owner)
	out := l.answer(hits, owner, copies, only != "")
	out.Close = q.close && out.Count > 0
	out.Words = q.n
	return out
}

// find looks for a search in the given recordings, first as it is and then, if
// nobody said that, for what comes close.
func (l *library) find(s string, typing bool, owner map[string]*file) (*query, map[string][]hit) {
	q := l.idx.makeQuery(s, typing, false)
	hits := l.hits(q, owner)
	if len(hits) == 0 && !q.exact && q.n > 0 {
		for _, t := range rejoin(s) {
			q := l.idx.makeQuery(t, typing, true)
			if hits := l.hits(q, owner); len(hits) > 0 {
				q.close = true
				return q, hits
			}
		}
	}
	return q, hits
}

// hits gives the matches by recording. Next to a perfect one, vague ones are only
// in the way.
func (l *library) hits(q *query, owner map[string]*file) map[string][]hit {
	out := map[string][]hit{}
	top := 0.0
	for key := range owner {
		if t := l.texts[key]; t != nil && t.doc != nil {
			if list := t.doc.search(q); len(list) > 0 {
				out[key] = list
				for _, h := range list {
					top = max(top, h.score)
				}
			}
		}
	}
	for key, list := range out {
		list = slices.DeleteFunc(list, func(h hit) bool { return h.score < top*0.62 })
		if out[key] = list; len(list) == 0 {
			delete(out, key)
		}
	}
	return out
}

// rejoin gives the search itself, and versions of it with two neighbouring words
// written as one: cup board, cupboard.
func rejoin(s string) []string {
	f := strings.Fields(s)
	out := []string{s}
	for i := 0; i+1 < len(f) && len(f) <= 6; i++ {
		if utf8.RuneCountInString(f[i])+utf8.RuneCountInString(f[i+1]) >= 5 {
			out = append(out, strings.Join(append(append(slices.Clone(f[:i]), f[i]+f[i+1]), f[i+2:]...), " "))
		}
	}
	return out
}

func (l *library) answer(found map[string][]hit, owner map[string]*file, copies map[string]int, all bool) answer {
	type raw struct {
		f    *file
		t    *text
		hits []hit
		best float64
	}
	out := answer{Results: []result{}}
	var kept []raw
	for key, hits := range found {
		r := raw{owner[key], l.texts[key], hits, 0}
		for _, h := range hits {
			r.best = max(r.best, h.score)
		}
		out.Count += len(hits)
		kept = append(kept, r)
	}
	out.Files = len(kept)
	step := func(v float64) float64 { return math.Round(v * 8) }
	slices.SortFunc(kept, func(a, b raw) int {
		switch {
		case step(a.best) != step(b.best):
			return int(step(b.best) - step(a.best))
		case len(a.hits) != len(b.hits):
			return len(b.hits) - len(a.hits)
		case a.f.Mod != b.f.Mod:
			return int(max(-1, min(1, b.f.Mod-a.f.Mod)))
		}
		return strings.Compare(a.f.Path, b.f.Path)
	})
	if len(kept) > resultsMax {
		kept = kept[:resultsMax]
	}
	for _, k := range kept {
		r := result{File: l.view(k.f), Count: len(k.hits), Marks: []float64{}}
		r.File.Copies = copies[k.f.Key] - 1
		lines := k.t.shown().Lines
		length := max(k.f.Seconds, lines[len(lines)-1].End, 1)
		pick := k.hits
		if !all && len(pick) > placesShown {
			// The best ones, in the order they are said.
			pick = slices.Clone(pick)
			slices.SortStableFunc(pick, func(a, b hit) int { return int(math.Round((b.score - a.score) * 100)) })
			pick = pick[:placesShown]
			slices.SortFunc(pick, func(a, b hit) int { return a.words[0] - b.words[0] })
		}
		for _, h := range pick {
			r.Places = append(r.Places, k.t.doc.place(lines, h))
		}
		for i, h := range k.hits {
			if len(k.hits) > marksMax && i%(len(k.hits)/marksMax+1) != 0 {
				continue
			}
			at := k.t.doc.timeOf(lines, h.words[0])
			r.Marks = append(r.Marks, math.Round(min(1, at/length)*1e4)/1e4)
		}
		out.Results = append(out.Results, r)
	}
	return out
}

// lineParts marks the words of a line that are in the set, given by their number in
// the line. Neighbours share one stroke.
func lineParts(text string, set func(n int) bool) []part {
	var out []part
	at, open := 0, -1 // open is where the current stroke ends
	from := 0
	for n, t := range tokens(text) {
		if !set(n) {
			continue
		}
		if open >= 0 && blank(text[open:t.from]) {
			open = t.to
			continue
		}
		if open >= 0 {
			out = append(out, part{text[from:open], true})
			at = open
		}
		if t.from > at {
			out = append(out, part{Text: text[at:t.from]})
		}
		from, open = t.from, t.to
	}
	if open >= 0 {
		out = append(out, part{text[from:open], true})
		at = open
	}
	if at < len(text) {
		out = append(out, part{Text: text[at:]})
	}
	return out
}

// lineStart finds the first word of the line that a word is in.
func (d *doc) lineStart(at int) int {
	n, _ := slices.BinarySearch(d.line, d.line[at])
	return n
}

// place turns a match into marked text. What lies in the next line is shown as
// part of this one.
func (d *doc) place(lines []line, h hit) place {
	at := h.words[0]
	li, end := int(d.line[at]), int(d.line[h.words[len(h.words)-1]])
	p := place{Line: li, At: d.timeOf(lines, at), score: h.score}
	first := d.lineStart(at)
	for i := li; i <= end; i++ {
		if i > li {
			p.Parts = append(p.Parts, part{Text: " "})
		}
		p.Parts = append(p.Parts, lineParts(lines[i].Text, func(n int) bool { return slices.Contains(h.words, first+n) })...)
		for first < len(d.line) && int(d.line[first]) <= i {
			first++
		}
	}
	if li > 0 {
		p.Before = lines[li-1].Text
	}
	if end+1 < len(lines) {
		p.After = lines[end+1].Text
	}
	return p
}

// timeOf says when a word is spoken.
func (d *doc) timeOf(lines []line, at int) float64 {
	l := lines[d.line[at]]
	from := tokens(l.Text)[at-d.lineStart(at)].from
	if w := len(strings.Fields(l.Text[:from])); w < len(l.Words) {
		return cents(l.Start + float64(l.Words[w])/100)
	}
	return l.Start
}

type spoken struct {
	Start float64 `json:"s"`
	End   float64 `json:"e"`
	Text  string  `json:"t"`
	Parts []part  `json:"p,omitempty"` // if something in it is marked
}

type match struct {
	Line int     `json:"line"`
	At   float64 `json:"at"`
}

// read gives a transcript from a line on, with the matches of a search marked.
func (l *library) read(f *file, q string, from int) (out []spoken, hits []match) {
	out, hits = []spoken{}, []match{}
	t := l.texts[f.Key]
	if t == nil || f.Skip != "" {
		return
	}
	lines := t.shown().Lines
	marks := map[int]bool{}
	if q != "" && t.doc != nil {
		_, ans := l.find(q, false, map[string]*file{f.Key: f})
		for _, h := range ans[f.Key] {
			for _, w := range h.words {
				marks[w] = true
			}
			if li := int(t.doc.line[h.words[0]]); li >= from {
				hits = append(hits, match{li, t.doc.timeOf(lines, h.words[0])})
			}
		}
	}
	first := 0
	for i, x := range lines {
		n := first
		marked := false
		if len(marks) > 0 {
			for ; n < len(t.doc.line) && int(t.doc.line[n]) <= i; n++ {
				marked = marked || marks[n]
			}
		}
		if i >= from {
			s := spoken{Start: x.Start, End: x.End, Text: x.Text}
			if marked {
				start := first
				s.Parts = lineParts(x.Text, func(n int) bool { return marks[start+n] })
			}
			out = append(out, s)
		}
		first = n
	}
	return
}

func blank(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0
}
