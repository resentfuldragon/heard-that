package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The speech engine is sherpa-onnx, called through its C interface. The structs
// below mirror its header, version 2.0.4, field by field. TestEngineLayout checks
// them against the real thing, so change both together.

type cstr = *byte

type cModel struct {
	transducer  struct{ encoder, decoder, joiner cstr }
	paraformer  cstr
	nemoCTC     cstr
	whisper     cWhisper
	tdnn        cstr
	tokens      cstr
	threads     int32
	debug       int32
	provider    cstr
	modelType   cstr
	unit        cstr
	bpe         cstr
	telespeech  cstr
	senseVoice  cSense
	moonshine   [5]cstr
	fireRed     [2]cstr
	dolphin     cstr
	zipformer   cstr
	canary      cCanary
	wenet       cstr
	omnilingual cstr
	medasr      cstr
	funasr      cFunASR
	fireRedCTC  cstr
	qwen        cQwen
	cohere      cCohere
	w2vBert     cstr
	kaldi       cstr
}

type cWhisper struct {
	encoder, decoder, language, task       cstr
	tailPaddings, tokenTimes, segmentTimes int32
}

type cSense struct {
	model, language cstr
	itn             int32
}

type cCanary struct {
	encoder, decoder, src, tgt cstr
	pnc                        int32
}

type cCohere struct {
	encoder, decoder, language cstr
	punct, itn                 int32
}

type cFunASR struct {
	adaptor, llm, embedding, tokenizer, system, user cstr
	maxTokens                                        int32
	temperature, topP                                float32
	seed                                             int32
	language                                         cstr
	itn                                              int32
	hotwords                                         cstr
}

type cQwen struct {
	frontend, encoder, decoder, tokenizer cstr
	totalLen, maxTokens                   int32
	temperature, topP                     float32
	seed                                  int32
	hotwords                              cstr
}

type cRecognizer struct {
	rate, dim int32
	model     cModel
	lm        struct {
		model cstr
		scale float32
	}
	method        cstr
	activePaths   int32
	hotwords      cstr
	hotwordsScore float32
	ruleFsts      cstr
	ruleFars      cstr
	blankPenalty  float32
	hr            [3]cstr
	ctc           struct {
		graph     cstr
		maxActive int32
	}
}

type cResult struct {
	text         cstr
	timestamps   *float32
	count        int32
	tokens       cstr
	tokensArr    *cstr
	json         cstr
	lang         cstr
	emotion      cstr
	event        cstr
	durations    *float32
	logProbs     *float32
	segTimes     *float32
	segDurations *float32
	segTexts     cstr
	segTextsArr  *cstr
	segCount     int32
}

type cVadModel struct {
	model                            cstr
	threshold, minSilence, minSpeech float32
	window                           int32
	maxSpeech                        float32
}

type cVad struct {
	silero   cVadModel
	rate     int32
	threads  int32
	provider cstr
	debug    int32
	ten      cVadModel
}

type cSegment struct {
	start   int64
	samples *float32
	n       int32
}

var sherpa struct {
	version       func() string
	newRecognizer func(*cRecognizer) uintptr
	newStream     func(rec uintptr) uintptr
	freeStream    func(st uintptr)
	accept        func(st uintptr, rate int32, p *float32, n int32)
	setOption     func(st uintptr, key, value string)
	decode        func(rec, st uintptr)
	result        func(st uintptr) *cResult
	freeResult    func(*cResult)
	newVad        func(c *cVad, seconds float32) uintptr
	vadAccept     func(v uintptr, p *float32, n int32)
	vadEmpty      func(v uintptr) int32
	vadPop        func(v uintptr)
	vadFront      func(v uintptr) *cSegment
	freeSegment   func(*cSegment)
	vadFlush      func(v uintptr)
	vadFree       func(v uintptr)
}

func loadSherpa() error {
	h, err := openLibraries(engineDir())
	if err != nil {
		return err
	}
	for name, fn := range map[string]any{
		"SherpaOnnxGetVersionStr":                       &sherpa.version,
		"SherpaOnnxCreateOfflineRecognizer":             &sherpa.newRecognizer,
		"SherpaOnnxCreateOfflineStream":                 &sherpa.newStream,
		"SherpaOnnxDestroyOfflineStream":                &sherpa.freeStream,
		"SherpaOnnxAcceptWaveformOffline":               &sherpa.accept,
		"SherpaOnnxOfflineStreamSetOption":              &sherpa.setOption,
		"SherpaOnnxDecodeOfflineStream":                 &sherpa.decode,
		"SherpaOnnxGetOfflineStreamResult":              &sherpa.result,
		"SherpaOnnxDestroyOfflineRecognizerResult":      &sherpa.freeResult,
		"SherpaOnnxCreateVoiceActivityDetector":         &sherpa.newVad,
		"SherpaOnnxVoiceActivityDetectorAcceptWaveform": &sherpa.vadAccept,
		"SherpaOnnxVoiceActivityDetectorEmpty":          &sherpa.vadEmpty,
		"SherpaOnnxVoiceActivityDetectorPop":            &sherpa.vadPop,
		"SherpaOnnxVoiceActivityDetectorFront":          &sherpa.vadFront,
		"SherpaOnnxDestroySpeechSegment":                &sherpa.freeSegment,
		"SherpaOnnxVoiceActivityDetectorFlush":          &sherpa.vadFlush,
		"SherpaOnnxDestroyVoiceActivityDetector":        &sherpa.vadFree,
	} {
		p, err := symbol(h, name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(fn, p)
	}
	if v := sherpa.version(); v != sherpaVersion {
		return errors.New("wrong speech engine version " + v)
	}
	return nil
}

const sherpaVersion = "2.0.4"

func c(s string) cstr { return unsafe.StringData(s + "\x00") }

func goStr(p cstr) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

// recognizer turns up to half a minute of sound into words.
type recognizer struct {
	h        uintptr
	whisper  bool
	language string // set by the user
	heard    string // in the last long stretch
}

func newRecognizer(m *model, dir, language string, threads int) (*recognizer, error) {
	at := func(name string) cstr { return c(filepath.Join(dir, name)) }
	// The engine tests every path for being empty, never for being missing.
	cfg := &cRecognizer{rate: rate, dim: 80, method: c("greedy_search"), activePaths: 4}
	cfg.model.threads = int32(threads)
	cfg.model.provider = c("cpu")
	cfg.model.tokens = at(m.tokens)
	if m.whisper {
		cfg.model.whisper = cWhisper{encoder: at(m.encoder), decoder: at(m.decoder), language: c(language), task: c("transcribe"), tailPaddings: -1, segmentTimes: 1}
	} else {
		cfg.model.transducer.encoder, cfg.model.transducer.decoder, cfg.model.transducer.joiner = at(m.encoder), at(m.decoder), at(m.joiner)
		cfg.model.modelType = c("nemo_transducer")
	}
	h := sherpa.newRecognizer(cfg)
	runtime.KeepAlive(cfg)
	if h == 0 {
		return nil, errors.New("the speech model could not be opened")
	}
	return &recognizer{h: h, whisper: m.whisper, language: language}, nil
}

// piece is a bit of recognised text and the second it starts at.
type piece struct {
	text string
	at   float64
	end  float64 // 0 if not known
}

func (r *recognizer) listen(pcm []float32) []piece {
	st := sherpa.newStream(r.h)
	defer sherpa.freeStream(st)
	if r.whisper {
		// Languages the model spells out in small bits need more than the default six a second.
		sherpa.setOption(st, "max_tokens_per_second", "14")
		sherpa.setOption(st, "max_context_tokens", "-1") // as many as the model can take
		// A word or two is not enough to tell the language, so go by what came before.
		if r.language == "" && r.heard != "" && len(pcm) < 5*rate {
			sherpa.setOption(st, "language", r.heard)
		}
	}
	sherpa.accept(st, rate, &pcm[0], int32(len(pcm)))
	sherpa.decode(r.h, st)
	res := sherpa.result(st)
	if res == nil {
		return nil
	}
	defer sherpa.freeResult(res)
	if lang := goStr(res.lang); r.whisper && lang != "" && len(pcm) >= 5*rate {
		r.heard = strings.Trim(lang, "<|>")
	}
	var out []piece
	if r.whisper && res.segCount > 0 {
		texts := unsafe.Slice(res.segTextsArr, res.segCount)
		times, lens := unsafe.Slice(res.segTimes, res.segCount), unsafe.Slice(res.segDurations, res.segCount)
		for i, t := range texts {
			if s := strings.TrimSpace(goStr(t)); s != "" {
				out = append(out, piece{s, float64(times[i]), float64(times[i] + lens[i])})
			}
		}
		return out
	}
	if !r.whisper && res.count > 0 && res.timestamps != nil {
		toks, times := unsafe.Slice(res.tokensArr, res.count), unsafe.Slice(res.timestamps, res.count)
		for i, t := range toks {
			out = append(out, piece{text: goStr(t), at: float64(times[i])})
		}
		return out
	}
	if s := strings.TrimSpace(goStr(res.text)); s != "" {
		out = append(out, piece{s, 0, float64(len(pcm)) / rate})
	}
	return out
}

// detector finds the stretches of a recording in which somebody speaks.
type detector struct{ h uintptr }

type stretch struct{ from, to int64 } // in samples

func newDetector(path string) (*detector, error) {
	cfg := &cVad{rate: rate, threads: 1, provider: c("cpu"), silero: cVadModel{model: c(path), threshold: 0.4, minSilence: 0.35, minSpeech: 0.2, window: vadWindow, maxSpeech: 20}}
	h := sherpa.newVad(cfg, 60)
	runtime.KeepAlive(cfg)
	if h == 0 {
		return nil, errors.New("the speech detector could not be opened")
	}
	return &detector{h}, nil
}

const vadWindow = 512

// feed takes the next window of sound; nil means there is no more.
func (d *detector) feed(pcm []float32) []stretch {
	if pcm == nil {
		sherpa.vadFlush(d.h)
	} else {
		sherpa.vadAccept(d.h, &pcm[0], int32(len(pcm)))
	}
	var out []stretch
	for sherpa.vadEmpty(d.h) == 0 {
		s := sherpa.vadFront(d.h)
		out = append(out, stretch{s.start, s.start + int64(s.n)})
		sherpa.freeSegment(s)
		sherpa.vadPop(d.h)
	}
	return out
}
