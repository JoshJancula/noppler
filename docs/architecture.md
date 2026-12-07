# Architecture

For what the audio processing removes and why, see
[how-it-works.md](how-it-works.md).

## Overview

```mermaid
flowchart TD
    cli(["Noppler CLI"])
    ui(["Angular UI"])
    host[["Wails host"]]
    svc[["desktop.Service"]]
    pipe["pipeline"]
    scrub["scrub"]
    dsp["dsp"]
    ff["ffmpeg client"]
    bin[("ffmpeg, ffprobe")]
    docker[("Docker image")]

    ui -- "Wails bindings" --> host --> svc
    svc -- "progress events" --> ui
    cli --> pipe & scrub
    svc --> pipe & scrub
    pipe --> dsp
    pipe --> ff
    scrub --> ff
    ff -- "bundled or PATH" --> bin
    ff -. "fallback" .-> docker
```

| Package | What it does |
|---------|--------------|
| [`internal/cli`](../internal/cli) | Cobra commands, flags and terminal output |
| [`internal/desktop`](../internal/desktop) | The `Service` the UI calls: file selection, batch runs, history |
| [`internal/pipeline`](../internal/pipeline) | Takes one file through probe, extract, DSP and remux |
| [`internal/dsp`](../internal/dsp) | Strip, destroy and analyze on raw samples; no file or process I/O |
| [`internal/dsp/yamnet`](../internal/dsp/yamnet) | Sound classifier that tells voices from vehicles |
| [`internal/ffmpeg`](../internal/ffmpeg) | Every ffprobe and ffmpeg call, bundled, on PATH or in Docker |
| [`internal/scrub`](../internal/scrub) | Removes metadata from photos, video and audio |
| [`internal/redact`](../internal/redact) | Covers faces in photos and videos: detection, tracking, box, blur and cloak, and the recognition check ([faces.md](faces.md)) |
| [`internal/places`](../internal/places) | Names the town nearest a GPS position, offline, from embedded GeoNames data |
| [`internal/geocode`](../internal/geocode) | Looks up the street address at a position online (Photon), only when the user asks |
| [`internal/paths`](../internal/paths) | Config, state and log folders, output names, atomic writes |
| [`internal/applog`](../internal/applog) | Logging setup, log files, retention and export |
| [`internal/history`](../internal/history) | Recent desktop runs on disk |
| [`internal/i18n`](../internal/i18n) | Translated strings; the catalog is shared with the UI |
| [`desktop/`](../desktop) | The Wails app: window, native dialogs, events |
| [`web/`](../web) | The Angular UI |

## Processing a file

`pipeline.Process` runs for `noppler process` and for the desktop's
anti-Doppler action. `pipeline.Analyze` starts the same way but measures the
audio instead of changing it.

```mermaid
sequenceDiagram
    participant C as CLI
    participant P as pipeline.Process
    participant F as ffmpeg client
    participant D as dsp

    C->>P: input, mode, output
    P->>P: check input, pick output path
    P->>P: copy input into a temp folder
    P->>F: Probe
    P->>F: ExtractWAV
    P->>D: Strip or Destroy
    P->>P: write processed WAV
    alt video
        P->>F: Remux (video copied as is)
    else audio only
        P->>F: EncodeAudio
    end
    P->>P: write output atomically
    P-->>C: output path, media info
    P->>P: delete temp folder
```

Worth knowing:

- ffmpeg only ever works on a copy of the input in the temp folder. The
  original is never opened for writing.
- Video is never re-encoded. Only the audio track changes.
- The output goes to a temp file next to the destination and is then renamed
  (`paths.WriteAtomic`), so a failed run never leaves half a file. Unless
  replace is on, an existing file is never overwritten; `paths.Unused` picks
  `name-1.ext` instead.
- Progress is reported through `OnProgress`. The CLI prints it, and the
  desktop turns it into one progress bar for the whole batch.

## Where ffmpeg runs

`ffmpeg.New` picks the first of these that applies:

1. Inside the container (`/.dockerenv` exists or `NOPPLER_IN_CONTAINER=1`):
   ffmpeg and ffprobe from PATH.
2. An image set with `--image` or `NOPPLER_FFMPEG_IMAGE`: Docker.
3. The folder in `NOPPLER_FFMPEG_DIR`.
4. ffmpeg and ffprobe shipped beside the `noppler` executable, or in the
   `Resources` folder of the macOS app. Symlinks are resolved first, so a
   linked install still finds them.
5. ffmpeg and ffprobe on PATH.
6. Docker, as the last resort. Each call is
   `docker run --rm -v <temp folder>:/work <image> ffmpeg ...`, with paths in
   the temp folder rewritten to `/work/...`. It uses `noppler:local` if that
   image exists, otherwise the published one, and fails with
   `ErrRuntimeImageMissing` rather than pulling.

`noppler doctor` reports which one was picked and the ffmpeg version.

## Inside the DSP

Passes are found once, on the first channel, and every channel removes the
same ones. By default the audio is mixed to mono first, so there
is only one channel.

| Stage | Strip | Destroy | Code |
|-------|:-----:|:-------:|------|
| Classify voice and vehicle sounds (YAMNet) | 1 | 1 | `newVoiceVeto`, [`voiceveto.go`](../internal/dsp/voiceveto.go) |
| Remove steady tones and mains hum | 2 | 3 | `cleanFine`, [`fine.go`](../internal/dsp/fine.go) |
| Search for Doppler passes | 3 | 2 | `findPasses`, `slowPasses`, [`doppler.go`](../internal/dsp/doppler.go) |
| Clear each pass and refill it from the recording | 4 | 4 | `removePasses`, [`borrow.go`](../internal/dsp/borrow.go) |
| Search again and remove what is still found | 5 | 7 | same as above |
| Find where people are talking (`auto` only) | | 5 | `speechShare`, [`voiceveto.go`](../internal/dsp/voiceveto.go) |
| Rework the frequency band, frame by frame | 6 | 6 | [`strip.go`](../internal/dsp/strip.go), [`destroy.go`](../internal/dsp/destroy.go), [`texture.go`](../internal/dsp/texture.go) |
| Fill the ground-reflection ripple | 7 | 8 | `fringeFill`, [`fringe.go`](../internal/dsp/fringe.go) |
| Add false passes (`--decoy`) | 8 | 9 | `decoys`, [`decoy.go`](../internal/dsp/decoy.go) |

Destroy searches before removing steady tones, because removing them first
can cut a notch in a pass's curve right where the search needs it. Destroy
also runs its second search on the finished output, then redoes the channel
from the original with the extra passes removed. Strip runs its second
search before the band rework.

The band rework is where the two modes really differ. Strip zeroes
everything outside 300-3400 Hz. Destroy zeroes everything below 50 Hz and
reworks 50-500 Hz: `noise` swaps it for the recording's own quiet background,
`warp` bends it, and `auto` leaves it alone while people talk and uses the
background everywhere else.

Code both modes share:

- [`stft.go`](../internal/dsp/stft.go): splitting audio into frames, the
  overlap-add loop (`stftProcess`) and the worker pool (`parallelFor`).
- [`tonal.go`](../internal/dsp/tonal.go): finding narrow tones and filling
  them back in at the surrounding level.
- [`rng.go`](../internal/dsp/rng.go): all randomness. Seed 0 means fresh
  `crypto/rand` keys. Each step gets its own random stream, so one step
  using more randomness never changes another step's output.

`dsp.Analyze` ([`analyze.go`](../internal/dsp/analyze.go)) runs the same
detectors without changing the audio. It produces the report and charts that
`noppler analyze` and the desktop show.

## Desktop

Every UI action calls a method on `desktop.Service` through
[`api.service.ts`](../web/src/app/services/api.service.ts). File paths always
come from native dialogs, never from JavaScript.

For each media file in a desktop run, Go:

1. analyzes the original,
2. runs `pipeline.Process`, then `scrub.Run` if scrubbing is also on,
3. analyzes the output and returns a before and after comparison.

When both actions are on, processing writes to a hidden temp file next to the
output, and scrub writes the final file from it. Progress arrives on the
`noppler:progress` event. If one file fails, the rest of the batch still
runs and the error is reported at the end.
