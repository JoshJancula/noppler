<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/wordmark-dark.svg">
    <img src="docs/assets/wordmark-light.svg" alt="Noppler" width="320">
  </picture>
</h1>

Noppler removes the clues in your videos, audio and photos that can reveal
where you were and who you are. It does three things:

**Breaks up Doppler patterns.** Planes, propellers and engines in the
background leave Doppler patterns that can pin a recording to a time and place.
Noppler hunts down the cues an analyst would look for: Doppler passes, engine
and mains hum, and the ripple a ground reflection leaves. It breaks them up,
then runs the same searches on its own output and removes whatever they still
find.

**Scrubs metadata.** Your photos, videos and audio files often carry the GPS position,
the device that recorded them and when. Noppler shows you what a file reveals
and removes it without re-encoding, so the picture and sound stay exactly as
they were. It handles JPEG, PNG, WebP and HEIC photos as well as video and
audio.

**Redacts faces.** Black out or blur the faces in a photo, or cloak them: the
face still looks like you to friends, but carries a faint pattern meant to
throw off facial recognition software. Noppler then shows how well a facial
recognition model can still match each face. See [docs/faces.md](docs/faces.md).

No tool can promise a recording can't be traced or a face can't be recognised.
Noppler aims to make both annoyingly difficult.

## Install

macOS and Linux:

```bash
# CLI only
curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh
# CLI and desktop app
curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh -s -- --desktop
```

Windows (PowerShell):

```powershell
# CLI only
irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1 | iex
# CLI and desktop app
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1))) -Desktop
```



| | CLI | Desktop app |
|---|---|---|
| macOS | `~/.local/bin/noppler` | `~/Applications/noppler.app` |
| Linux | `~/.local/bin/noppler` | Applications menu |
| Windows | `noppler` on your PATH | Start menu |

#### On Linux the desktop app needs WebKitGTK 4.1. The installer tells you if it is missing:

| Distribution | Command |
|--------------|---------|
| Ubuntu, Debian | `sudo apt install libwebkit2gtk-4.1-0` |
| Fedora | `sudo dnf install webkit2gtk4.1` |
| Arch | `sudo pacman -S webkit2gtk-4.1` |
| openSUSE | `sudo zypper install libwebkit2gtk-4_1-0` |

To build from source instead, see [CONTRIBUTING.md](CONTRIBUTING.md).

## Use

**Desktop:** open Noppler from your Applications folder, applications menu or Start
menu, or run `noppler ui` from your terminal. It opens in your system language
if it is one of English, Deutsch, Español, Français, Polski, Português (Brasil),
Русский or Українська, and you can switch in Settings. The CLI is in English.

**CLI:**

```bash
# check that ffmpeg is available
noppler doctor
# open desktop app
noppler ui
# report audio location cues, write nothing
noppler analyze in.mp4 in_noppler.mp4
# list GPS, device and time metadata
noppler scrub --inspect IMG_1234.HEIC
# scrub metadata
noppler scrub IMG_1234.HEIC clip.mov
# cover faces in a photo (box, blur, or cloak)
noppler redact --list IMG_1234.HEIC
noppler redact IMG_1234.HEIC
noppler redact --style cloak --level strong IMG_1234.HEIC
# process files
noppler process -i in.mp4 --mode strip
noppler process -i in.mp4 --mode destroy --decoy
noppler process -i in.mp4 --mode destroy --strategy warp
# export logs
noppler logs export -o ./noppler-logs.zip
# view all available commands
noppler --help
```

## Modes

- **strip** keeps only the speech band (300-3400 Hz), then removes steady
  tones and Doppler passes inside it. Speech stays clear but sounds like a
  phone call.
- **destroy** keeps the full range and reworks the low band (50-500 Hz),
  where engine and rotor sounds carry furthest. `noise` replaces it with
  fresh noise (strongest; voices sound rough). `warp` bends it slightly and
  randomly (voices stay natural). `auto`, the default, leaves the band alone
  where people are talking (only detected engine sounds are removed there)
  and uses noise everywhere else. All sound closer to the
  original than strip.
- `--decoy` (both modes) adds quiet, plausible but false passes.

Video is never re-encoded. Processing and scrub both drop container metadata,
data tracks and per-frame camera data in the video stream.

Run `noppler analyze` on the original and the output to compare. Finding
nothing means these checks found nothing, not that no cue is left. See
[docs/how-it-works.md](docs/how-it-works.md) for what is removed and the known
limits.

## License

Apache-2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
