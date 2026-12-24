package main

import (
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// token is a word made comparable, and where it stands in its line.
type token struct {
	text     string
	from, to int
}

// tokens cuts a line into words: lower case, without accents, vowel marks or
// punctuation. Scripts written without spaces are cut into single characters.
func tokens(s string) []token {
	var out []token
	var b strings.Builder
	start, stop := -1, 0 // of the word being read
	end := func() {
		if start >= 0 && b.Len() > 0 {
			out = append(out, token{tidy(b.String()), start, stop})
		}
		start = -1
		b.Reset()
	}
	for i, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r) || r == 'ـ' || r == '\u200c' || r == '\u200d': // marks, and the bar that stretches Arabic words
			continue
		case solo(r):
			end()
			t := token{string(r), i, i + utf8.RuneLen(r)}
			out = append(out, t)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if start < 0 {
				start = i
			}
			stop = i + utf8.RuneLen(r)
			plain(&b, r)
		case (r == '\'' || r == '’') && start >= 0 && !elided(b.String()):
			// it's and its, Ankara'da and Ankarada
		case (r == '.' || r == ',') && start >= 0 && digitAt(s, i-1) && digitAt(s, i+1):
			// 2,500 stays one number; 2.40 becomes 240 on both sides
		default:
			end()
		}
	}
	end()
	return numbers(out)
}

func digitAt(s string, i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }

// elided reports short words that lean on the next one, as in l'eau or dell'anno.
func elided(w string) bool {
	switch w {
	case "l", "d", "j", "m", "t", "s", "c", "n", "qu", "un", "all", "dell", "nell", "dall", "sull", "quest":
		return true
	}
	return false
}

func solo(r rune) bool {
	return r > 0xE00 && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

func plain(b *strings.Builder, r rune) {
	switch r {
	case 'ı', 'İ':
		b.WriteByte('i')
		return
	case 'ß':
		b.WriteString("ss")
		return
	case 'æ', 'Æ':
		b.WriteString("ae")
		return
	case 'œ', 'Œ':
		b.WriteString("oe")
		return
	case 'ø', 'Ø':
		b.WriteByte('o')
		return
	case 'ł', 'Ł':
		b.WriteByte('l')
		return
	case 'đ', 'Đ', 'ð':
		b.WriteByte('d')
		return
	case 'أ', 'إ', 'آ', 'ٱ':
		b.WriteRune('ا')
		return
	case 'ى':
		b.WriteRune('ي')
		return
	case 'ة':
		b.WriteRune('ه')
		return
	}
	if r < utf8.RuneSelf {
		b.WriteRune(unicode.ToLower(r))
		return
	}
	for _, d := range norm.NFKD.String(string(r)) {
		if !unicode.Is(unicode.Mn, d) {
			b.WriteRune(unicode.ToLower(d))
		}
	}
}

// tidy drops the Arabic article, which joins on to the word after it.
func tidy(w string) string {
	if t, ok := strings.CutPrefix(w, "ال"); ok && utf8.RuneCountInString(t) >= 3 {
		return t
	}
	return w
}

var small = map[string]int{"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9,
	"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90}

// numbers writes English number words as digits, since some models spell numbers
// out and others don't. Years become two numbers, the way they are spoken.
func numbers(in []token) []token {
	out := in[:0:0]
	for i := 0; i < len(in); i++ {
		t := in[i]
		if n, ok := small[t.text]; ok {
			if n >= 20 && i+1 < len(in) {
				if u, ok := small[in[i+1].text]; ok && u > 0 && u < 10 {
					n += u
					t.to = in[i+1].to
					i++
				}
			}
			t.text = strconv.Itoa(n)
		} else if len(t.text) == 4 && t.to-t.from == 4 {
			if n, err := strconv.Atoi(t.text); err == nil && n >= 1100 && n < 2100 && n/100 != 20 && n%100 >= 10 {
				out = append(out, token{strconv.Itoa(n / 100), t.from, t.from + 2}, token{strconv.Itoa(n % 100), t.from + 2, t.to})
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

// index numbers every word that was ever heard, so a search compares numbers.
type index struct {
	words map[string]int32
	list  []string
	count []int32 // how often each was heard
}

// doc is a transcript as word numbers.
type doc struct {
	words []int32
	line  []int32 // which line each word is in
}

func newIndex() *index { return &index{words: map[string]int32{}} }

func (x *index) add(lines []line) *doc {
	d := &doc{}
	x.extend(d, lines, 0)
	return d
}

// extend adds the lines from the given one on.
func (x *index) extend(d *doc, lines []line, from int) {
	for i := from; i < len(lines); i++ {
		for _, t := range tokens(lines[i].Text) {
			id, ok := x.words[t.text]
			if !ok {
				id = int32(len(x.list))
				x.words[t.text] = id
				x.list = append(x.list, t.text)
				x.count = append(x.count, 0)
			}
			x.count[id]++
			d.words = append(d.words, id)
			d.line = append(d.line, int32(i))
		}
	}
}

func (x *index) drop(d *doc) {
	if d != nil {
		for _, w := range d.words {
			x.count[w]--
		}
	}
}

// query is a search made ready: for every word ever heard, which of the words
// searched for it stands for.
type query struct {
	n      int // words searched for
	exact  bool
	enough float64 // how much of it has to be there
	reach  int     // words that may lie between two searched ones
	mask   []uint16
	weight [maxTerms]float64 // rarer words count for more; together 1
	word   [maxTerms]int32   // the searched words themselves, -1 if never heard
	close  bool              // some word was only matched by likeness
}

const maxTerms = 16

// makeQuery works out what to look for. typing means the last word may be
// unfinished. loose also accepts words that merely look alike.
func (x *index) makeQuery(s string, typing, loose bool) *query {
	q := &query{enough: 0.6, reach: 9}
	if loose {
		q.enough, q.reach = 0.42, 14
	}
	if t := strings.TrimSpace(s); len(t) > 2 && strings.ContainsRune("\"“”„«", first(t)) {
		q.exact, typing, loose = true, false, false
	}
	terms := tokens(s)
	if len(terms) > maxTerms {
		terms = terms[:maxTerms]
	}
	q.n = len(terms)
	q.mask = make([]uint16, len(x.list))
	total := 0.0
	for i, t := range terms {
		q.word[i] = -1
		if id, ok := x.words[t.text]; ok {
			q.word[i] = id
		}
		last := i == len(terms)-1
		heard := x.match(q.mask, i, t.text, q.exact, typing && last, false)
		if heard == 0 && last && !typing && !q.exact && utf8.RuneCountInString(t.text) >= 3 {
			heard = x.match(q.mask, i, t.text, false, true, false)
		}
		if !q.exact && (loose || heard == 0) {
			if n := x.match(q.mask, i, t.text, false, false, true); n > 0 {
				q.close = true
				heard += n
			}
		}
		w := 1.0
		if heard == 0 {
			w = 0.3 // nobody ever said it, so it is probably remembered wrong
		}
		for n := heard; n > 20; n /= 3 {
			w *= 0.72
		}
		q.weight[i] = w
		total += w
	}
	for i := range q.weight {
		q.weight[i] /= max(total, 1e-9)
	}
	return q
}

func first(s string) rune { r, _ := utf8.DecodeRuneInString(s); return r }

// match marks the words that stand for one searched word and returns how often
// they were heard.
func (x *index) match(mask []uint16, bit int, want string, exact, unfinished, alike bool) int {
	n, l := 0, utf8.RuneCountInString(want)
	number := digitAt(want, 0)
	for id, w := range x.list {
		if x.count[id] == 0 {
			continue
		}
		ok := w == want
		if !ok && !exact && !number {
			switch {
			case unfinished && l >= 2 && strings.HasPrefix(w, want):
				ok = true
			case alike:
				ok = l >= 4 && similar(want, w, l)
			default:
				ok = sameStem(want, w)
			}
		}
		if ok {
			mask[id] |= 1 << bit
			n += int(x.count[id])
		}
	}
	return n
}

// sameStem takes invoice and invoices, or talk and talked, for the same word.
func sameStem(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := utf8.RuneCountInString(a)
	extra := utf8.RuneCountInString(b) - n
	if extra > 3 || extra < 0 {
		return false
	}
	if strings.HasPrefix(b, a) {
		return n >= 4 || n == 3 && b == a+"s" // bee and bees, but not the and they
	}
	// carry and carried, driving and drive
	if n >= 5 {
		if stem, ok := strings.CutSuffix(a, "y"); ok {
			return b == stem+"ies" || b == stem+"ied"
		}
		if stem, ok := strings.CutSuffix(a, "e"); ok {
			return b == stem+"ing"
		}
	}
	return false
}

// similar allows one slip in a word, two in a long one, or a doubled letter less.
func similar(a, b string, la int) bool {
	lb := utf8.RuneCountInString(b)
	allow := 1
	if la >= 8 {
		allow = 2
	}
	if lb < 3 || la-lb > allow || lb-la > allow || digitAt(b, 0) {
		return false
	}
	if la == 4 && first(a) != first(b) {
		return false
	}
	return distance([]rune(a), []rune(b), allow) <= allow
}

// distance counts the slips between two words, giving up past limit. Swapped
// neighbours count as one.
func distance(a, b []rune, limit int) int {
	var rows [3][64]int
	if len(b) >= 63 || len(a) >= 63 {
		return limit + 1
	}
	prev2, prev, cur := &rows[0], &rows[1], &rows[2]
	for j := 0; j <= len(b); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		low := i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			low = min(low, v)
		}
		if low > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

// hit is a place in a transcript.
type hit struct {
	score float64 // 1 is every word as it is, next to each other and in order
	words []int   // positions in the doc
}

func (d *doc) search(q *query) []hit {
	if q.n == 0 {
		return nil
	}
	var at []int // places where any searched word was heard
	for i, w := range d.words {
		if int(w) < len(q.mask) && q.mask[w] != 0 {
			at = append(at, i)
		}
	}
	var out []hit
	for k := 0; k < len(at); {
		h, next := d.best(q, at, k)
		if h.score > 0 {
			out = append(out, h)
		}
		k = next
	}
	return out
}

// best finds the best match around at[k], and where to go on after it.
func (d *doc) best(q *query, at []int, k int) (hit, int) {
	h, end := d.from(q, at, k)
	if q.exact || q.n == 1 || h.score > 0.9 {
		return h, max(end, k+1)
	}
	// A common word may have come first by chance, so try from the others too.
	for i, stop := k+1, end; i < stop; i++ {
		if o, e := d.from(q, at, i); o.score > h.score {
			h, end = o, e
		}
	}
	return h, max(end, k+1)
}

// from finds the match that begins at at[k].
func (d *doc) from(q *query, at []int, k int) (hit, int) {
	if q.mask[d.words[at[k]]]&1 != 0 {
		row := []int{at[k]}
		for t := 1; t < q.n; t++ {
			p := at[k] + t
			if p >= len(d.words) || q.mask[d.words[p]]&(1<<t) == 0 {
				break
			}
			row = append(row, p)
		}
		if len(row) == q.n {
			score := 1.0
			for t, p := range row {
				if d.words[p] != q.word[t] {
					score = 0.93 // another form of a word
				}
			}
			return hit{score, row}, k + skipTo(at[k:], at[k]+q.n)
		}
	}
	if q.exact || q.n == 1 {
		return hit{}, k + 1
	}
	var have uint16
	var got []int
	sum, order, last, j := 0.0, 0, -1, k
	for ; j < len(at); j++ {
		if j > k && at[j]-at[j-1] > q.reach {
			break
		}
		m := q.mask[d.words[at[j]]] &^ have
		if m == 0 {
			continue
		}
		t := bits.TrailingZeros16(m)
		if m&(1<<(last+1)) != 0 { // prefer the word that comes next in the search
			t = last + 1
		}
		have |= 1 << t
		sum += q.weight[t]
		if t == last+1 && len(got) > 0 {
			order++
		}
		last = t
		got = append(got, at[j])
		if len(got) == q.n {
			j++
			break
		}
	}
	if len(got) < 2 || sum < q.enough {
		return hit{}, j
	}
	span := float64(got[len(got)-1] - got[0] + 1 - len(got))
	score := sum * (0.7 + 0.25*float64(order)/float64(q.n-1)) / (1 + 0.02*span)
	return hit{min(score, 0.9), got}, k + skipTo(at[k:], got[len(got)-1]+1)
}

func skipTo(at []int, p int) int {
	n, _ := slices.BinarySearch(at, p)
	return max(1, n)
}
