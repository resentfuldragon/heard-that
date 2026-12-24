# Heard That

Search what was said in your videos, voice notes, podcasts and meetings, and play it from that second.

It works offline on Windows 10 and 11 and on Linux (64-bit Intel or AMD). Your recordings, and what is said in them, never leave your PC.

![A search for "send the invoice", with the video open at the moment it was said](docs/search.png)

## Install

Get the latest version from the Releases page of this repository.

**Windows:** right-click `Heard-That-Windows.zip`, choose **Extract All**, and open `Heard That.exe` in the new folder. Keep the `engine` folder next to it. The app isn't signed, so Windows may warn about an unknown publisher. Click **More info**, then **Run anyway**.

**Linux:** unpack `Heard-That-Linux.tar.gz` and run `./install.sh` in the `heard-that` folder. It adds the app to your menu, for your user only. `./install.sh --remove` takes it away again.

The first time, the app downloads a speech model. That is the only thing it ever uses the internet for.

| Model | Download | An hour of sound takes about |
| --- | --- | --- |
| English | 108 MB | 2 minutes |
| English and 24 other European languages | 488 MB | 5 minutes |
| Almost any language, among them Arabic, Turkish, Urdu, Hindi, Chinese and Japanese | 564 MB | half an hour |

The times are for an ordinary PC and differ from one to the next.

## What it does

- **Listens once.** It goes through your folders in the background and writes down what is said. You can pause it or close it, and it carries on later. New recordings are picked up by themselves.
- **Finds phrases.** It also finds other forms of a word, words that are close by, and slips of the keyboard. Put a phrase in quotes to get exactly that.
- **Plays the moment.** Click a line and it plays from there. The text follows along.
- **Saves the text.** As subtitles next to the recording, or as plain text.

It reads the usual formats: MP4, MOV, MKV, AVI, WMV, WebM, MTS, MPG, MP3, M4A, WAV, FLAC, OGG, Opus, WMA and more.

## Good to know

- It finds words that are spoken, not text or things in the picture.
- Speech recognition makes mistakes, above all with names, mumbling, loud music and people talking at once. Listen to the recording before you rely on a quote.
- Your recordings are never changed, moved or deleted. Subtitles and text files are new files, and nothing is overwritten.
- What was heard is kept in `%LOCALAPPDATA%\Heard That` on Windows and in `~/.local/share/heard-that` on Linux. Anyone who can open your files can read it there.
- If the window doesn't open within 25 seconds, the app opens in your browser instead. `log.txt` in the folder above says why.
- On Linux the window needs WebKitGTK (`libwebkit2gtk-4.1`), which most desktops already have. Without it, the app uses your browser.

## Build it yourself

You need Linux with [Go](https://go.dev/dl/), `zip`, `curl`, `git`, `gcc`, `make`, `nasm` and `gcc-mingw-w64-x86-64`. This makes both downloads in `dist/`. The first time it also fetches the speech engine and builds a small FFmpeg, which takes a few minutes:

```bash
./build.sh
```

To run all the tests, fetch the English model as well:

```bash
./deps.sh --model
```

```bash
HEARD_THAT_ENGINE="$PWD/deps/linux" HEARD_THAT_MODELS="$PWD/deps/models" go test .
```

| Where | What |
| --- | --- |
| `ui/` | The interface |
| `worker.go`, `asr*.go`, `words.go` | Listening, in a process of its own |
| `listener.go`, `library.go` | What to listen to next, and what was heard |
| `search.go`, `results.go` | Searching |
| `media.go`, `sound.go` | Reading and playing recordings |
| `models.go` | Downloading speech models |
| `platform_*.go`, `window*.go`, `run_*.go` | What differs between Windows and Linux |
| `deps.sh`, `ffmpeg.sh` | Collecting the parts that aren't Go |

To publish a version, make a new release on GitHub with a tag such as `v1.0`. GitHub tests it on Windows and Linux, builds both downloads and adds them to the release a while later.

## License

[MIT](LICENSE). Heard That stands on [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx), [ONNX Runtime](https://github.com/microsoft/onnxruntime), [Silero VAD](https://github.com/snakers4/silero-vad) and [FFmpeg](https://ffmpeg.org), with speech models by NVIDIA and OpenAI. All of them are listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
