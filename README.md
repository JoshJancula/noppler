# Noppler

Local-first tool that processes video or audio to disrupt Doppler-style
geolocation from background aircraft, propeller and engine sounds, and strips
location metadata from photos and videos.

It raises the cost of matching a recording to a time and place. It does not
make a recording undetectable or guarantee that no location cue is left.

## Install

macOS and Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh                   # CLI
curl -fsSL https://raw.githubusercontent.com/JoshJancula/noppler/main/install.sh | sh -s -- --desktop  # CLI and desktop app
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1 | iex                                                  # CLI
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/JoshJancula/noppler/main/install.ps1))) -Desktop   # CLI and desktop app
```

Releases include ffmpeg, so you do not need Docker or anything else. The
installer checks the download against the release checksums.

| | CLI | Desktop app |
|---|---|---|
| macOS | `~/.local/bin/noppler` | `~/Applications/noppler.app` |
| Linux | `~/.local/bin/noppler` | Applications menu |
| Windows | `noppler` on your PATH | Start menu |

On Linux the desktop app needs WebKitGTK 4.1. The installer tells you if it
is missing:

| Distribution | Command |
|--------------|---------|
| Ubuntu, Debian | `sudo apt install libwebkit2gtk-4.1-0` |
| Fedora | `sudo dnf install webkit2gtk4.1` |
| Arch | `sudo pacman -S webkit2gtk-4.1` |
| openSUSE | `sudo zypper install libwebkit2gtk-4_1-0` |

To build from source instead, see [CONTRIBUTING.md](CONTRIBUTING.md). A source
build needs ffmpeg and ffprobe on your PATH, or Docker.

## Use

Desktop: open `noppler.app`, or run `noppler ui`.

CLI:

```bash
noppler doctor                                   # check that ffmpeg is available
noppler process -i in.mp4 --mode strip           # writes in_noppler.mp4
noppler process -i in.mp4 --mode destroy --strategy warp
noppler process -i in.mp4 --mode destroy --decoy # adds false passes
noppler analyze in.mp4 in_noppler.mp4            # report audio location cues, write nothing
noppler scrub --inspect IMG_1234.HEIC            # list GPS, device and time metadata
noppler scrub IMG_1234.HEIC clip.mov             # writes <name>_clean.<ext>
noppler logs export -o ./noppler-logs.zip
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

Apache-2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE). You can use, change
and redistribute Noppler, including commercially. If you build on it, please
credit it as "Powered by Noppler".
