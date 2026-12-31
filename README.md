# Heard That

Search what was said in your videos, voice notes, podcasts and meetings, and play it from that second.

It works offline on Windows 10 and 11 and on Linux (64-bit Intel or AMD). Your recordings, and what is said in them, never leave your PC.

![A search for "send the invoice", with the video open at the moment it was said](docs/search.png)

## Install

Pick the download for your computer. These links always fetch the newest version.

| Your computer | Download |
| --- | --- |
| Windows 10 or 11 (64-bit) | [HeardThat-Setup-Windows-x64.exe](https://github.com/resentfuldragon/heard-that/releases/latest/download/HeardThat-Setup-Windows-x64.exe) |
| Ubuntu, Debian or Linux Mint | [heard-that-linux-amd64.deb](https://github.com/resentfuldragon/heard-that/releases/latest/download/heard-that-linux-amd64.deb) |
| Any other 64-bit Linux, or no admin rights | [HeardThat-Linux-x86_64.AppImage](https://github.com/resentfuldragon/heard-that/releases/latest/download/HeardThat-Linux-x86_64.AppImage) |

Everything the app needs is inside the download. You don't need to install anything else first.

### Windows

1. Open `HeardThat-Setup-Windows-x64.exe`.
2. The installer isn't signed yet, so Windows may say it protected your PC. Click **More info**, then **Run anyway**.
3. Click through the setup. It doesn't need administrator rights. You can choose whether you want a desktop shortcut.
4. Open **Heard That** from the Start menu.

To remove it, go to **Settings → Apps → Installed apps**, find **Heard That** and choose **Uninstall**.

### Ubuntu, Debian and Linux Mint

1. Open `heard-that-linux-amd64.deb`. It opens in your software installer (in Mint this is **Package Installer**). Click **Install** and type your password.
   Or, in a terminal in your Downloads folder: `sudo apt install ./heard-that-linux-amd64.deb`
2. Open **Heard That** from your app menu.

To remove it: `sudo apt remove heard-that`, or remove it in your software manager.

### Any 64-bit Linux, without installing (AppImage)

1. Move `HeardThat-Linux-x86_64.AppImage` to wherever you want to keep it, for example a folder called `Applications` in your home folder.
2. Make it runnable: right-click it, open **Properties → Permissions** and tick **Allow executing file as program**. Or, in a terminal: `chmod +x HeardThat-Linux-x86_64.AppImage`
3. Double-click it. The first time, it also adds Heard That to your app menu, for your user only.

If it doesn't start, your system may lack FUSE. Install the `fuse3` package (or `fuse` on older systems), or run it as `./HeardThat-Linux-x86_64.AppImage --appimage-extract-and-run`.

To remove it: run `./HeardThat-Linux-x86_64.AppImage --remove-menu`, then delete the file.

### Check a download (optional)

`SHA256SUMS.txt` on the same release lists the checksum of each file. On Linux: `sha256sum -c SHA256SUMS.txt --ignore-missing`.

### What it downloads

The first time, the app downloads a speech model. It comes straight from where the speech engine's makers publish it (the sherpa-onnx project), not from this repository. That is the only thing it ever uses the internet for. The installers themselves never fetch anything.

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
- On Linux the window needs WebKitGTK (`libwebkit2gtk-4.1`), which most desktops already have and the `.deb` brings along. Without it, the app uses your browser.
- On Windows the window uses Microsoft Edge WebView2, which comes with Windows 11 and up-to-date Windows 10. Without it, the app uses your browser.

## Build it yourself

You need Linux with [Go](https://go.dev/dl/), `curl`, `git`, `gcc`, `make`, `nasm`, `gcc-mingw-w64-x86-64`, `nsis` and `desktop-file-utils`. This makes the three installers and `SHA256SUMS.txt` in `dist/`. The first time it also fetches the speech engine, the AppImage tools and builds a small FFmpeg, which takes a few minutes:

```bash
./build.sh
```

The app folders the installers are made from are left in `dist/app/`, for trying it without installing.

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
| `packaging/` | The Windows setup, the `.deb` and the AppImage, and the scripts that try them out |
| `.github/workflows/build.yml` | Tests, builds, tries out and publishes the installers |

To publish a version:

1. Change the version in `main.go` (`const version = "1.2.3"`) and in `winres/winres.json` (`1.2.3.0` and `1.2.3`), then run `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --arch amd64`.
2. Commit, then tag and push: `git tag v1.2.3 && git push origin v1.2.3`.

GitHub then tests it on Windows and Linux, builds the installers, installs and starts each one on a fresh machine, and adds them to the release for that tag. You can also run **Build and release** by hand from the Actions tab, with or without a tag.

## License

[MIT](LICENSE). Heard That stands on [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx), [ONNX Runtime](https://github.com/microsoft/onnxruntime), [Silero VAD](https://github.com/snakers4/silero-vad) and [FFmpeg](https://ffmpeg.org), with speech models by NVIDIA and OpenAI. All of them are listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
