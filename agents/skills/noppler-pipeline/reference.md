# Pipeline reference

## Stages

1. Validate input path and options
2. Probe (ffprobe)
3. Extract PCM/WAV
4. DSP (`strip` or `destroy`)
5. Remux (`-c:v copy`, new audio, metadata and data tracks dropped, SEI
   units dropped from H.264/HEVC)
6. Cleanup temp files

## Video bitstream (SEI)

- A stream copy keeps SEI messages, and cameras put per-frame vendor data
  there (iPhone: an Apple user-data SEI on every frame; some drones and
  dashcams: flight or GPS logs). Both `Remux` and `StripMetadata` add
  `-bsf:v:N filter_units=remove_types=...` per video stream from the probed
  codec: H.264 type 6, HEVC 39|40. Never apply one codec's types to another:
  HEVC type 6 is a picture slice.
- `filter_units` drops whole SEI units, so HDR hints in SEI go too; VUI
  transfer/primaries, rotation and Dolby Vision RPUs stay. SEI inside the
  stream header (hvcC/avcC) is not filtered; on iPhone it is only the
  ambient-viewing-environment hint.
- The remux already loses the Dolby Vision configuration record (profile 8.4
  then plays as plain HLG); that predates SEI stripping.

## Docker run shape (host)

- `--rm`
- Bind mount work dir only (input copy or path + output)
- Entry: image default `noppler` **or** override to `ffmpeg`/`ffprobe` for
  tool-only invocations — keep one clear pattern in code and document it here
  when implemented.

## Scripts

- Build image: `scripts/build/`
- Integration smoke: `scripts/test/`
