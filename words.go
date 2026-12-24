package main

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// line is one line of a transcript, about as long as a subtitle.
type line struct {
	Start float64  `json:"s"`
	End   float64  `json:"e"`
	Text  string   `json:"t"`
	Words []uint16 `json:"w"` // when each word begins, in hundredths of a second after Start
}

func cents(s float64) float64 { return math.Round(s*100) / 100 }

type word struct {
	text string
	at   float64
}

// wordsOf joins the bits a model puts out into whole words. Bits that begin a new
// word start with a space. from is where the bits begin in the recording.
func wordsOf(bits []piece, from float64) []word {
	var out []word
	for _, b := range bits {
		t := strings.ReplaceAll(b.text, "\u2581", " ")
		if b.end > 0 { // a whole phrase with one time: spread its words over it
			out = append(out, spread(t, from+b.at, from+b.end)...)
			continue
		}
		fresh := strings.HasPrefix(t, " ") || len(out) == 0
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(t); !fresh && unicode.Is(unicode.Sc, r) {
			l, _ := utf8.DecodeLastRuneInString(out[len(out)-1].text)
			fresh = unicode.IsLetter(l) // "costs$2.40"
		}
		if fresh {
			out = append(out, word{t, from + b.at})
		} else {
			out[len(out)-1].text += t
		}
	}
	return out
}

func spread(t string, from, to float64) []word {
	fields := strings.Fields(breakWide(t))
	total := 0
	for _, f := range fields {
		total += utf8.RuneCountInString(f) + 1
	}
	var out []word
	n := 0
	for _, f := range fields {
		out = append(out, word{f, from + (to-from)*float64(n)/float64(max(1, total))})
		n += utf8.RuneCountInString(f) + 1
	}
	return out
}

// breakWide puts a space after sentences in scripts written without spaces.
func breakWide(t string) string {
	return strings.NewReplacer("。", "。 ", "？", "？ ", "！", "！ ").Replace(t)
}

// linesOf cuts words into lines at the ends of sentences, at pauses, and where a
// line would get too long to read. end is when the last word is over.
func linesOf(ws []word, end float64) []line {
	const long, longest, pause = 72, 104, 1.1
	var out []line
	for i := 0; i < len(ws); {
		var b strings.Builder
		l := line{Start: ws[i].at}
		j, comma, upTo := i, -1, 0 // the last comma with enough before it
		for ; j < len(ws); j++ {
			if j > i {
				b.WriteByte(' ')
			}
			b.WriteString(ws[j].text)
			l.Words = append(l.Words, uint16(min(65535, max(0, math.Round((ws[j].at-l.Start)*100)))))
			if j+1 == len(ws) {
				continue
			}
			n := utf8.RuneCountInString(b.String())
			last, _ := utf8.DecodeLastRuneInString(ws[j].text)
			breath := strings.ContainsRune(",;:،؛、，", last)
			if breath && n >= 36 {
				comma, upTo = j, b.Len()
			}
			switch {
			case strings.ContainsRune(".?!…。？！؟۔", last) && n >= 12 && !initial(ws[j].text),
				ws[j+1].at-ws[j].at > pause+float64(utf8.RuneCountInString(ws[j].text))*0.08,
				n >= long && breath:
				goto cut
			case n+1+utf8.RuneCountInString(ws[j+1].text) > longest:
				if comma >= 0 {
					j = comma
					l.Words = l.Words[:j-i+1]
					goto trim
				}
				goto cut
			}
		}
		j--
	cut:
		upTo = b.Len()
	trim:
		l.Text = b.String()[:upTo]
		if j+1 < len(ws) {
			l.End = ws[j+1].at
			if e := ws[j].at + 0.6 + float64(utf8.RuneCountInString(ws[j].text))*0.09; e < l.End {
				l.End = e // there is a pause after this line
			}
		} else {
			l.End = max(end, l.Start)
		}
		l.Start, l.End = cents(l.Start), cents(l.End)
		out = append(out, l)
		i = j + 1
	}
	return out
}

// initial reports things like "J." or "Dr." that do not end a sentence.
func initial(w string) bool {
	switch strings.ToLower(w) {
	case "mr.", "mrs.", "ms.", "dr.", "st.", "vs.", "prof.":
		return true
	}
	return utf8.RuneCountInString(w) == 2 && unicode.IsUpper([]rune(w)[0])
}

// stuck reports a line that a model keeps repeating over music or noise.
func stuck(have []line, l line) bool {
	n := len(have)
	return n >= 3 && have[n-1].Text == l.Text && have[n-2].Text == l.Text && have[n-3].Text == l.Text
}
