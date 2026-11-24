# noppler

Local-first tool that processes video or audio to disrupt Doppler-style
geolocation from background aircraft, propeller and engine sounds, and strips
location metadata from photos and videos.

It raises the cost of matching a recording to a time and place. It does not
make a recording undetectable or guarantee that no location cue is left.

## Requirements

- Docker (video and audio processing run ffmpeg in the `noppler:local` image)
- To build from source: Go 1.26+, and Node.js 22.22.3+ or 24.x for the desktop UI

## Install

```bash
./scripts/build/build-with-docker.sh --install             # CLI to ~/.local/bin
./scripts/build/build-with-docker.sh --desktop --install   # also the desktop app
```

`--install` puts the CLI in `~/.local/bin` (`NOPPLER_INSTALL_DIR` overrides)
and, with `--desktop` on macOS, the app in `~/Applications/noppler.app`
(`NOPPLER_APP_INSTALL_DIR` overrides). The `noppler:local` runtime image is
built as well.

## Use

Desktop: open `noppler.app`, or run `noppler ui`.

CLI:

```bash
noppler doctor                                   # check Docker and the runtime image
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

MIT. See [LICENSE](LICENSE).
