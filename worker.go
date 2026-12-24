package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The listening happens in a second process of the same program. It can be stopped
// at any moment, runs at low priority, and a crash in it costs one file, not the app.

type job struct {
	Model    string  `json:"model,omitempty"` // only in the first message
	Dir      string  `json:"dir,omitempty"`
	Language string  `json:"language,omitempty"`
	Path     string  `json:"path,omitempty"`
	From     float64 `json:"from,omitempty"` // carry on from this second
}

type news struct {
	Ready bool    `json:"ready,omitempty"`
	Lines []line  `json:"lines,omitempty"`
	UpTo  float64 `json:"upTo,omitempty"` // everything before this second is done
	Done  bool    `json:"done,omitempty"`
	Err   string  `json:"err,omitempty"`
}

func workerMain() int {
	lowPriority()
	in := json.NewDecoder(bufio.NewReader(os.Stdin))
	w := bufio.NewWriter(os.Stdout)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	tell := func(n news) {
		enc.Encode(n)
		w.Flush()
	}
	var set job
	if in.Decode(&set) != nil {
		return 2
	}
	m := modelByID(set.Model)
	if m == nil {
		return 2
	}
	if err := loadSherpa(); err != nil {
		tell(news{Err: "engine: " + err.Error()})
		return 3
	}
	rec, err := newRecognizer(m, set.Dir, set.Language, threads())
	if err != nil {
		tell(news{Err: "engine: " + err.Error()})
		return 3
	}
	tell(news{Ready: true})
	jobs := make(chan job)
	go func() {
		for {
			var j job
			if in.Decode(&j) != nil {
				os.Exit(0) // the app is gone
			}
			jobs <- j
		}
	}()
	for j := range jobs {
		if x := os.Getenv("HEARD_THAT_DIE_ON"); x != "" && strings.Contains(j.Path, x) {
			os.Exit(9) // for the tests
		}
		if err := listen(context.Background(), rec, j.Path, j.From, tell); err != nil {
			tell(news{Err: err.Error()})
			continue
		}
		tell(news{Done: true})
	}
	return 0
}

// threads is how many the recogniser uses. More than one per real core only gets in
// the way, and most PCs report two per core.
func threads() int { return min(8, max(1, (runtime.NumCPU()+1)/2)) }

// chunk is a stretch of sound to recognise in one go, or just a sign of progress.
type chunk struct {
	pcm  []float32
	from float64
	upTo float64
}

const (
	chunkMax = 28 * rate    // the models take up to half a minute
	chunkGap = 5 * rate / 2 // a longer silence ends a chunk
	padFront = rate / 4     // the detector likes to clip the first sound
	padBack  = 2 * rate / 5
)

// listen writes down everything said in a file.
func listen(ctx context.Context, rec *recognizer, path string, from float64, tell func(news)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	snd, err := openSound(ctx, path, from, rate)
	if err != nil {
		return err
	}
	det, err := newDetector(filepath.Join(engineDir(), "silero_vad.onnx"))
	if err != nil {
		return err
	}
	chunks := make(chan chunk, 2)
	var total int64
	go func() {
		defer close(chunks)
		total = cutSpeech(snd.read, det.feed, from, chunks)
	}()
	for c := range chunks {
		n := news{UpTo: c.upTo}
		if c.pcm != nil {
			n.Lines = linesOf(wordsOf(rec.listen(c.pcm), c.from), c.from+float64(len(c.pcm))/rate)
		}
		tell(n)
	}
	sherpa.vadFree(det.h)
	err = snd.close()
	if total == 0 && from == 0 {
		why := strings.TrimSpace(snd.errs.String())
		if why == "" && err == nil {
			return nil // it really is empty
		}
		return errors.New("the sound could not be read: " + firstLine(why))
	}
	return nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// cutSpeech reads sound, asks detect where the speech is, and sends it on in chunks
// that begin and end in silence. It returns how many samples it read.
func cutSpeech(read func([]float32) (int, error), detect func([]float32) []stretch, from float64, out chan<- chunk) int64 {
	var (
		kept  []float32 // sound that may still be needed
		first int64     // position of kept[0]
		pos   int64     // how far we have read
		sent  int64     // end of the last chunk
		told  int64     // last progress sent
		cur   stretch
	)
	sec := func(p int64) float64 { return from + float64(p)/rate }
	flush := func() {
		if cur.to == 0 {
			return
		}
		a, b := max(cur.from-padFront, sent, first), min(cur.to+padBack, pos)
		for b > a {
			e := b
			if b-a > chunkMax { // no pause to cut at: use the quietest spot
				e = a + quietest(kept[a-first:a-first+chunkMax])
			}
			out <- chunk{append([]float32(nil), kept[a-first:e-first]...), sec(a), sec(e)}
			a = e
		}
		sent, told, cur = b, b, stretch{}
	}
	win := make([]float32, vadWindow)
	take := func(list []stretch) {
		for _, s := range list {
			s.to = min(s.to, pos)
			if cur.to != 0 && (s.to-cur.from > chunkMax || s.from-cur.to > chunkGap) {
				flush()
			}
			if cur.to == 0 {
				cur = s
			}
			cur.to = s.to
		}
	}
	for {
		n, err := read(win)
		if n > 0 {
			clear(win[n:])
			kept = append(kept, win[:n]...)
			pos += int64(n)
			take(detect(win))
		}
		if err != nil || n == 0 {
			break
		}
		// The detector reports speech only once it is over, up to 20 seconds or so
		// later, so the last 40 seconds always stay.
		if cur.to != 0 && pos-cur.to > 40*rate {
			flush()
		}
		if cur.to == 0 && pos-40*rate-told > 30*rate {
			told = pos - 40*rate
			out <- chunk{upTo: sec(told)}
		}
		need := pos - 40*rate
		if cur.to != 0 {
			need = min(need, cur.from-padFront)
		}
		if need-first > 30*rate {
			kept = append(kept[:0], kept[need-first:]...)
			first = need
		}
	}
	take(detect(nil))
	flush()
	out <- chunk{upTo: sec(pos)}
	return pos
}

// quietest finds the calmest moment in the last third of a stretch of sound.
func quietest(p []float32) int64 {
	const w = rate / 20
	best, at := float32(1e30), len(p)
	for i := len(p) * 2 / 3; i+w <= len(p); i += w / 2 {
		var e float32
		for _, v := range p[i : i+w] {
			e += v * v
		}
		if e < best {
			best, at = e, i+w/2
		}
	}
	return int64(at)
}
