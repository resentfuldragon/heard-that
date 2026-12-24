package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const rate = 16000 // samples a second, as the speech models want it

var videoExt, audioExt = map[string]bool{}, map[string]bool{}

func init() {
	for _, e := range strings.Fields("mp4 mkv mov avi wmv webm m4v mpg mpeg ts m2ts mts flv 3gp 3g2 ogv vob mxf f4v asf divx rmvb rm") {
		videoExt[e] = true
	}
	for _, e := range strings.Fields("mp3 m4a wav ogg opus flac aac wma aiff aif amr m4b oga ape wv caf mka ac3 weba awb") {
		audioExt[e] = true
	}
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

func isMedia(name string) bool { e := extOf(name); return videoExt[e] || audioExt[e] }

func engineDir() string {
	if d := os.Getenv("HEARD_THAT_ENGINE"); d != "" {
		return d
	}
	self, err := os.Executable()
	if err != nil {
		return "engine"
	}
	if r, err := filepath.EvalSymlinks(self); err == nil {
		self = r // the menu entry on Linux may point here through a link
	}
	return filepath.Join(filepath.Dir(self), "engine")
}

func ffmpegPath() string {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(engineDir(), name)
}

// ffmpeg prepares a call that shows no window and gives way to everything else on
// the PC. The file: prefix keeps odd names from being read as options or addresses.
func ffmpeg(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, ffmpegPath(), append([]string{"-hide_banner", "-nostdin"}, args...)...)
	quiet(c)
	return c
}

var errUnreadable = errors.New("not a readable video or sound file")

type media struct {
	seconds float64 // 0 if the file does not say
	sound   bool
	picture bool
	codec   string // of the sound
}

var (
	reDuration = regexp.MustCompile(`Duration: (\d+):(\d\d):(\d\d(?:\.\d+)?)`)
	reAudio    = regexp.MustCompile(`(?m)^\s*Stream #\S+.*?: Audio: (\w+)`)
	reVideo    = regexp.MustCompile(`(?m)^\s*Stream #\S+.*?: Video:.*$`)
)

// probe looks at the header of a media file.
func probe(ctx context.Context, path string) (media, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	c := ffmpeg(ctx, "-i", "file:"+path)
	var b bytes.Buffer
	c.Stderr = &b
	if err := c.Run(); c.ProcessState == nil || ctx.Err() != nil {
		return media{}, errors.Join(err, ctx.Err()) // it never got to look
	}
	out := b.String()
	if !strings.Contains(out, "Input #0") {
		return media{}, errUnreadable
	}
	var m media
	if d := reDuration.FindStringSubmatch(out); d != nil {
		h, _ := strconv.Atoi(d[1])
		mi, _ := strconv.Atoi(d[2])
		s, _ := strconv.ParseFloat(d[3], 64)
		m.seconds = float64(h*3600+mi*60) + s
	}
	if c := reAudio.FindStringSubmatch(out); c != nil {
		m.sound, m.codec = true, c[1]
	}
	for _, v := range reVideo.FindAllString(out, -1) {
		m.picture = m.picture || !strings.Contains(v, "(attached pic)")
	}
	return m, nil
}

// sound streams a file from the given second on, as plain samples.
type sound struct {
	cmd  *exec.Cmd
	r    *bufio.Reader
	errs bytes.Buffer
	raw  []byte
}

func openSound(ctx context.Context, path string, from float64, hz int) (*sound, error) {
	args := []string{"-loglevel", "error"}
	if from > 0 {
		args = append(args, "-ss", strconv.FormatFloat(from, 'f', 3, 64))
	}
	args = append(args, "-i", "file:"+path, "-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "1", "-ar", strconv.Itoa(hz), "-c:a", "pcm_s16le", "-f", "s16le", "pipe:1")
	s := &sound{cmd: ffmpeg(ctx, args...)}
	s.cmd.Stderr = &s.errs
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	s.r = bufio.NewReaderSize(out, 256<<10)
	return s, nil
}

// read fills p with samples between -1 and 1 and says how many it got.
func (s *sound) read(p []float32) (int, error) {
	if len(s.raw) < 2*len(p) {
		s.raw = make([]byte, 2*len(p))
	}
	n, err := io.ReadFull(s.r, s.raw[:2*len(p)])
	for i := 0; i < n/2; i++ {
		p[i] = float32(int16(binary.LittleEndian.Uint16(s.raw[2*i:]))) / 32768
	}
	if err == io.ErrUnexpectedEOF {
		err = io.EOF
	}
	return n / 2, err
}

func (s *sound) close() error {
	if s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
	return s.cmd.Wait()
}

// frame takes a still picture out of a video.
func frame(ctx context.Context, path string, at float64, width int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c := ffmpeg(ctx, "-loglevel", "error", "-ss", strconv.FormatFloat(max(0, at), 'f', 2, 64), "-i", "file:"+path,
		"-map", "0:v:0", "-frames:v", "1", "-vf", "scale='min("+strconv.Itoa(width)+",iw)':-2,format=yuvj420p", "-c:v", "mjpeg", "-q:v", "4", "-f", "image2pipe", "pipe:1")
	b, err := c.Output()
	if err == nil && len(b) == 0 {
		err = errors.New("no picture there")
	}
	return b, err
}
