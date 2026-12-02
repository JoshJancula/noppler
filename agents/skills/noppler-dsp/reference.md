# DSP reference

## Target packages

| File | Role |
|------|------|
| `stft.go` | Forward/inverse STFT, overlap-add; `stftProcessSome` skips untouched frames |
| `strip.go` | Hard-zero outside speech band, then line removal inside it |
| `destroy.go` | Line removal, hard-zero below `LowHz`, low-band `noise`/`warp` replacement |
| `voiceveto.go` | YAMNet voice check: drops passes and spares steady lines where only a voice is heard |
| `bed.go` | Noise bed: steady noise over the kept band at the clip's quiet level |
| `wobble.go` | Slow random frequency bend of the output (modulated delay) |
| `decoy.go` | False passes (car, propeller, helicopter kinds), both modes |
| `fringe.go` | Ground-reflection fringes: finds the cepstral delay curve, adds complementary noise to fill its troughs |
| `tonal.go` | Peak tracker (`trackRules`), line spans, noise refill |
| `fine.go` | ~0.35 s window pass: faint lines, harmonic families, ~10 s segment steady lines, mains comb |
| `doppler.go` | Doppler pass search (realign log-frequency spectrogram per guess) |
| `borrow.go` | Doppler curve removal, refilled from the recording at clean moments |
| `analyze.go` | Read-only report of the cues the detectors find (`noppler analyze`) |
| `fft.go` | Complex radix-2 plan; `realPlan` does real frames via an n/2 complex FFT |

## Line removal rules

- Two resolutions. The 2048-point pass (`shortRules`) follows fast Doppler
  sweeps; the ~0.35 s pass (`fineRules`) catches faint steady lines an analyst
  with a long window would see. Size windows by duration, not samples: 2048
  points is 128 ms at 16 kHz but 43 ms at 48 kHz.
- Gap bridging, density and phase-coherence checks live only in `fineRules`.
  Bridging gaps in the short pass chains speech harmonics into false lines.
- Span widening must stop where the spectrum rises again; widening while
  merely "above the floor" cuts wide holes in speech, and the hole edges look
  like new lines to the next pass.
- Refill removed bins at the local floor scaled for overlap-add
  (`sqrt(fftSize/hop)`); without it every removal leaves a ~6 dB dip, which is
  itself evidence a line was there.
- Mains comb removal triggers on the file-averaged spectrum only when on-grid
  harmonics clearly beat an off-grid control; speech must not trigger it.
- Both modes draw decoys from their own random stream so line removal does
  not change them.
- Tracks are split where their level falls below 0.15 of their median:
  engines change loudness over seconds, a voice dips between syllables. At
  48 kHz the short window is longer than the shortest syllable gap.
- Family completion only clears a missing harmonic where a segment average
  shows a hint of a peak there (`familyEvidenceDB`); clearing blindly cut
  voices whose syllables were taken for lines.
- Steady lines from ~10 s segment averages need both prominence and per-frame
  presence with fixed-frequency phase advance; weak ones only count as
  harmonics of a family confirmed by strong ones. A tone between two bins
  splits its energy and never trips the per-frame tracker, but averages fine.
- The Doppler pass search runs after the fine pass (so mains and steady lines
  are gone) and before the short pass, once per file on channel 0, and its
  curves are removed from every channel. It has its own window
  (`dopGeometry`, nearest power of two to 0.3 s): `fineGeometry` rounds up,
  which doubles the window at 48 kHz and smears a jet's sweep.
- Search stages: coarse grid pooled two ways (mean ranks multi-line sources,
  max keeps a lone line); shortlist from both rankings rescored at full
  resolution; refine the best of the coarse, max and full rankings, plus the
  raw shortlist. The beta grid is finer at jet speeds. A guess must bend its
  lines at least `dopMinSwing` (6 %): flatter guesses fit slowly drifting
  voices.
- Detection needs lines that stand out on both sides of closest approach,
  with at least half the window inside the clip on each side (a sliver of
  speech at the clip edge confirms too easily).
- z is measured against calibration guesses whose windows do not overlap the
  candidate's (`zScorer`): a strong source otherwise raises its own bar, and
  widening the band (more bins) shifted every z. Thresholds by distinct
  confirmed lines: 1 -> 10, 2 -> 10.5, 3 -> 8.5, 4+ -> 8, measured on natural
  and synthetic speech and source-free scenes (max 9.0 / 10.0 / 7.8 / 7.2).
  Re-measure after any change to scoring or bands; do not retune by eye.
- Destroy searches 300-5000 Hz, before its steady-line pass, and removes
  found curves up to Nyquist (a harmonic's approach rises above the band).
  Starting at 500 Hz left a car's few upper harmonics too weak to find; after
  the 40 Hz steady-line pass, family completion notches every curve at its
  rest pitch (closest approach) and sank the car below threshold. Two exact-multiple lines (a
  jet's 1300/2600) are enough to complete the family (`pairFundamental`).
- `combRefine`: a found pass is re-searched locally on a comb score (mean
  over up to 12 multiples of the best fundamental, 12-500 Hz). In a dense
  comb a guess off in speed shifts harmonics onto their neighbours and wins
  on its strongest lines; the comb score prefers the true pass.
- Dense combs (fundamental < 25 Hz, a helicopter's rotor): per-frame spans
  merge into one band that sweeps with the pass. They are removed as one
  refill job from a clean moment and left in place where none exists: the
  shifted-bin fallback pastes the comb's other harmonics onto the curve
  (matrix heli fit 0.78 against 0.32). Cleared without any refill, the band
  was a stronger trace than the comb (0.43-0.46 against 0.30).
- Searches start at the kept band (strip 300 Hz, destroy `dopDestroyLowHz`).
  Strip adds `rotorPasses`: a search from 40 Hz (`dopSearchLowHz`) whose
  dense combs only are kept, since from 300 Hz no search found the matrix
  helicopter. Starting the main search at 40 Hz drowned the passes above
  the band (strip jet true curve 0.76 against 0.29, all jet scenes failed)
  and, in destroy, took a voice for passes (natural speech 0.86 kept).
- Curve refill borrows the same bins from the recording at another moment
  when no found source (removed or left in place) sounds there: a source
  counts as sounding within `dopHalfSpan` of closest approach, and beyond
  wherever its predicted bins peak 2x over the frame floor, with the lines'
  measured skirts checked too (`borrow.go`). Any source energy carried into a
  cleared span lands exactly on the curve; a fixed 10 d/v horizon and a 3x
  test both let a close car's harmonics through. Never synthetic noise: noise at any level relative to the
  frame stands out between syllables and hides under them, so it left a bump
  or a trough depending on the scene (fixed 0.6-0.88 and median-matched 0.8-1.0
  all failed somewhere).
- The borrowing offset is kept per harmonic while it stays clean; a new one
  is the nearest that lasts 2 s. Offsets that change every frame overlap-add
  incoherently: measured -0.28 trough on pure noise, and the defence's own
  search then found ghost passes in its output. Content moved in frequency
  instead (fallback when nothing is clean within 15 s) must move by a
  multiple of 4 bins to stay coherent at hop N/4. A moved bin more than 10x
  the floor where it lands is brought down to that floor (`dopShiftCap`): a
  beep beside a false pass on an appliance clip was moved 400 Hz up at full
  level and read as a new pass (`TestShiftFallbackDoesNotMoveTones`). 3x also
  cut speech harmonics and failed `TestDistantFlyoverRemoved` (strip).
  The fallback also brings to the floor what it moves from the harmonics of a
  pass being removed that lie below its lowest listed line (`familyBins`): a
  near car's low harmonics, moved up onto its cleared ones, made a
  non-harmonic comb the curve fit took for a slower pass (strip car scene 1:
  6/18 defence seeds over the margin, 0/18 with it; trough unchanged). The
  floor is one level, so every bin set to it along a curve draws a level
  track there: flooring the listed harmonics too gave doppler-locate a
  medium-confidence phantom on a real aircraft clip and pushed
  `TestDistantFlyoverRemoved` (strip, 60 s) to 1.03 dB, hence below the
  lowest listed line only. Strip only (`removePasses(..., lowFamily)`): in
  destroy, even below-only, the track along a cleared harmonic was fitted to
  the real pass (high); taking the level from neighbouring bins instead left
  a medium phantom on another clip. Destroy's car scenes pass without it.
  The same is why the fallback keeps a span's own bins when no shift is
  clear (60 s strip 1.19 dB floored, 0.95 kept). `familyF0` was checked on
  both clips and matched the listed lines; a search that lists only every
  other harmonic gives twice the source's fundamental, which no family guess
  from those lines can correct.
- A found pass is second-guessed: a dense local search around its closest
  approach may replace it with a guess that explains more separate
  harmonics. Curves are removed only within the searched window plus a
  second: refilling far-off asymptotes leaves its own pattern.
- Found passes get their harmonic family completed only where the realigned
  average shows a hint (`dopFamilyZ`), up to twice the highest found line.

## Golden checks

- 100 Hz tone → after `strip`, band energy near zero even if caller scales output.
- Slow chirp in 80–200 Hz → after `destroy`, ridge continuity metric drops vs input.
- Speech retention: `naturalSpeech` (random syllables, pauses, intonation,
  jitter) is the reference; it must keep 95 % in both modes. `speechLike`
  repeats one perfect vibrato for the whole clip and looks steadier than any
  real voice; keep its looser floor but do not tune against it.
- At 48 kHz with a 32768-point averaged spectrum (`coverage_test.go`): faint
  steady lines, intermittent lines, harmonic families and the mains comb end
  within -3..+4 dB of the floor; sub-50 Hz tones are gone after `destroy`;
  10 s of speech keeps at least 60 % of its 400–3000 Hz energy.
- Any change to line removal: check speech retention against the previous
  code, not just the test floor, and run `NOPPLER_PERF=1` for the 10-minute
  timing.

## Attacker matrix (`scenes_test.go`)

- Scenes are physical: a source radiates fixed harmonics and the microphone
  hears it at the retarded time, so Doppler, loudness and inter-mic delay come
  from geometry. Attack models must use the same retarded geometry.
- Attackers: Doppler curve fit with the source class known (window sized to
  give eight bins between harmonics; harmonics chosen inside the band the
  defence keeps), looking for the fullest curve and the emptiest one (a
  removal can leave a trough as easily as a bump; the true curve must not
  score 0.1 under its control score), clip-averaged line search at the
  approach/recede frequencies, mains comb, GCC-PHAT bearing track on stereo.
- Distant flyover (`far_test.go`): a prop 3 km off at 70 m/s (d/v 43 s),
  harmonics 1-8 of 90 Hz, under speech, 120 s and 60 s. The analyst is
  dopplertrack-style: ~1.4 s windows, per-bin median over the clip, ideal
  curve over +-60 s, harmonics 4-8. Strip and destroy must not let it
  recover the pass (fullest or emptiest curve), and the true curve must not
  stand more than 1 dB over the scene without the aircraft.
- The slow search (`slowPasses`, `long` guesses) finds such passes: ~1.4 s
  window, 40-2000 Hz, d/v 4-150 s, +-90 s; its noise reference is the grid
  played backwards (a pass falls in pitch, reversed it rises), because a
  slow pass fills a short clip and inflates the usual calibration. It
  removes every multiple of the fundamental up to 1 kHz. Near fast passes
  (d/v < 4 s) are erased from its grid first.
- On the slow grid a fast pass's erase covers the bins each line sweeps
  through during the 1.4 s window; the instantaneous pitch alone left a
  smear that fitted as slow passes around a car's closest approach.
- Slow-search calibration stays the median of the backwards grid. Tried and
  reverted: lower-tail calibration (more margin for the flyover, but false
  slow passes in car scenes whose whole-clip removal failed the matrix) and
  calibrating each candidate with its family erased (z 43 false on a
  helicopter). A false slow pass costs more than a missed margin: its
  removal spans the whole clip. Measure slow-search changes on speech
  recordings, real clips and every matrix scene, not the flyover alone.
- Near passes with a family fundamental <= `dopGapFillHz` (150) have the
  whole band along the curve refilled, gaps between harmonics too: a loud
  dense comb leaves the gaps emptier to a whitening analyst, and line-only
  removal left that shadow for the emptiest-curve fit (car scenes). It
  falls back to line spans when the wide span has no clean moment.
- A slow pass is refilled with a 60 s borrowing reach (`dopBorrowLongSec`):
  within 15 s its lines barely move, so almost nothing was clean, and the
  shifted-bin fallback left a staircase and a trough the emptiest-curve fit
  found on 60 s clips. Reaching further is only safe while the fit is right:
  a neighbouring harmonic lies on the refilled bins ~100 s away, and 120 s
  let the analyst recover a 180 s pass. Spans keep their data-driven
  widening: fixed predicted spans were smoother but leaked when the fit was
  two bins off. A fast pass lying on a slow pass's curve (`withSlow`,
  `onCurve`) is not removed separately. Check refill changes across seeds 4,
  9, 13 at 60, 120 and 180 s, not one scene.
- Check and repeat: strip searches its output again and removes what is
  still confirmed (`stripRecheckRounds` 3); destroy searches its finished
  output (before any decoy) and redoes channel 0 from the input with those
  passes removed too (`destroyRecheckRounds` 3; searching before the band
  replacement barely helped). On 100 real vehicle clips (manifest_p4):
  strip 22 -> 16 still found (14 -> 9 at the pass time), destroy 25 -> 8
  (11 -> 5). Wider removal (2 extra bins, or 2 s past the window) left less
  on real clips but failed the matrix: troughs (overlap seed1, jet 48k
  seed3) and a refilled 433 Hz line in the short car scene. Check any
  removal change with the full matrix and a real-clip re-search.
- Refill offsets: a whole-band (gap-fill) refill needs a moment clean for
  the full 2 s run, else it falls back to the lines. When the only clean
  audio ends just past a pass's edge, the longest-lasting offset lasts a
  frame and is re-picked every frame, freezing the same frames across the
  curve (overlap scene: +0.38 and -0.40 bands, a trough). Repeated lines
  (one harmonic listed twice, or a pass found twice) share one refill job
  (`sharedLines`); merging the guesses instead lost the union's coverage.
- Voices (`voiceveto.go`, always on unless `KeepTonal`): the pass search
  found passes on 21 of 120 real FSD50K speech clips (falling syllables);
  YAMNet (speech classes 0-3, vehicle 294-345) drops a pass when within 3 s
  of t0 speech > 0.2 and vehicle < 0.2 (21 -> 2 clips; 35/95 car, 29/99
  train, 14/36 aircraft clips all kept). The same check per moment (+-0.5 s)
  removes steady-line and short-line detections there (mains comb kept).
  Destroy's low band is reworked for the whole file: gating it to passes
  under a voice failed TestDistantFlyoverRemoved and three other tests, and
  left a plane 6 dB under a voice untouched (YAMNet still heard voice only).
  `noise` replaces the band at its own level, a rumble as loud as the
  voice (the user heard voices ruined); `warp` keeps voices natural but
  fails TestFrameAveragingDoesNotRestoreRidge (a missed steady line still
  peaks in the average) and TestDistantFlyoverRemoved (the emptiest-curve
  fit finds the refill trough). `auto` (default, `StrategyAuto`) keeps the band
  as found where YAMNet hears speech (> 0.3) and no vehicle (< 0.2) within
  1.5 s (1 s fades), so only detected passes, lines and reflection go there, and uses
  noise elsewhere. Below 65 Hz (`voiceFloorHz`) it is noise even under
  speech, and voice sparing of steady lines stops there too: a 45 Hz drone
  under speech went through untouched. Under speech the coarse (23 Hz)
  steady-line refill is also limited to below 65 Hz: it took a voice's
  fundamental along with a 102 Hz drone and left choppy holes; cleanFine
  removes drones there. Warp under speech cost the voice 6-9 dB in 80-500 Hz
  (random phase per frame cancels across overlapping frames); the user heard
  lost bass. Cost: a pass under a voice that detection misses stays.
- Fill texture (`texture.go`, noise and auto): the replaced band is the
  recording's own quiet background (classifier hears no speech and no
  vehicle, smoothed level <= file median; quiet alone replayed an
  aircraft's tail and doppler-locate found a pass in it) replayed in 1-3 s stretches with 0.1 s crossfades: magnitudes
  only, new random phase, scaled to the frame's level, a fixed per-bin EQ
  to the smoothed shape, and each bin clipped at 2x its frame's level there.
  Copying with phase carried a sub-bin hum, and replayed vehicle tails
  summed into a 102 Hz line (TestFrameAveragingDoesNotRestoreRidge seed
  31: 2.63, 1.17 with clip). Detected line bins get shaped noise. Falls back to shaped noise
  with under 2 s of such background. Flat noise held the level still and the
  band heard as cutting in and out; frame-to-frame movement moved toward the
  input's (crowd 1.30 -> 1.47 dB, input 1.58).
- Ground reflection (`fringe.go`, always on unless `KeepTonal`): over hard
  ground the reflection lags the direct sound by tau, a spectral ripple of
  spacing 1/tau whose curve tau_max/sqrt(1+((t-tc)/T)^2) gives the pass
  geometry with no tone at all (a public tool fits it). After removal and
  before decoys, channel 0 is searched (0.34 s frames, 150-4000 Hz inside the
  kept band, quartic-detrended log power, quefrency 1-60 ms, per-quefrency
  median removed, curve must beat two time-shuffled fits by 0.3); along a
  found curve each frame's delay is refined within 25 % (a fast jet's curve is
  not symmetric), depth g and phase come from the first cosine term, and noise
  of power floor*2g(1-cos) fills the troughs. The curve is followed until
  its delay drops below 0.75 ms (a receding jet stays loud past 3T); past 3T
  a frame is filled only where its ripple z is 2 or more, or the fill adds
  ripple to plain noise. In destroy the replaced band (50-500 Hz) does not
  rise with a pass, so it is lifted by as much as the band above it rises
  over the clip median (references 50 Hz clear of the edge, lift capped at
  +6 dB); without that the edge is a step that moves with the aircraft and
  reads as a 2-3 ms ripple. A curve is filled only when its second cosine
  term (at 2 tau, projected on the first's phase doubled) sums negative over
  its frames: a reflection's ripple has narrow troughs, a voice's harmonics
  narrow peaks. Without that check the fill took speech pitch for a
  reflection and added noise as loud as the voice (real speech clips,
  500-4000 Hz change 0 to -4 dB; with it, no fill on any). Up to 3 rounds. Tests:
  `TestFringeAttacker` (quiet jet and prop scenes with `emitter.ground`).
- After removal, opt-in: the bed (`bed.go`, `Bed`; 20th percentile per bin
  under a +-190 Hz running median, 0 dB = that level, about +3 dB to the
  quiet floor; per-bin shaping repainted a distant aircraft's lines). Off by
  default: no gain on 100 real vehicle clips, and on a quiet user clip the
  report confirmed two passes the bed made. The wobble
  (`wobble.go`, 1.5 % peak, 0.3-2.5 s swings, a few ms of delay) is opt-in:
  after the steady-line pass it bent leftover lines into curves the search
  fits (destroy real vehicle clips 12 found, 7 without it), before it hid
  steady lines from that pass (short car scene 423 Hz line), and destroy's
  re-check took wobbled voices for passes (speech 0.66-0.82 kept). Anything
  added must be the same over the whole clip: shaped by the removed curves,
  it traces them again.
- Decoys (opt-in) are pegged to the median level per frequency (real passes
  are judged against it), not the bed's quiet level: against the band-wide
  quiet level they were too faint at low frequencies. One falls near each
  removed pass and imitates it (pitch, speed, distance within tens of
  percent; speed held to 5-100 m/s, engine drift to 6 s either side of
  closest approach, or the harmonics leave strip's band).
- Parallel work (`par.go` `parallelFor`, `stftAnalyzeParallel`): the pass
  searches, ridge tracing and grid STFT spread over GOMAXPROCS. Each worker
  has its own scratch and writes only to slots indexed by item, so output
  never depends on scheduling. Check any change with 1 vs 4 cores (identical
  passes) and `go test -race`.
- `dsp.Analyze` on a defended scene must report no pass (outside dense
  combs), no mains and identical channels (`analyze_test.go`): the defence's
  own search is a stronger matched filter than the class-known fit.
- Analyze searches 300-3400, 500-5000 and 40-400 Hz; a pass seen only in
  the low band under `lowConfirmZ` is listed possible (`Faint`). The voice
  mask (`voice.go`, `voiceSpans`) marks a fast pass whose closest moment
  falls on speech-like syllables as possible (`Voice`). A tier of weak
  traces under the gate was tried and removed: on real clips it fired on
  controls as often as on vehicles.
- Analyze also reports engine noise without a pitch (`noise.go`,
  `Analysis.Noise`): swells (a steady, tonal, rolled-off level rise and fall
  of a second or more each side; counted) and rumbles (the low band's lower
  quartile standing 5 dB over the clip's quiet level, its 10th percentile,
  for 5 s or more; always possible). Rumbles are measured against the whole
  clip, not the level either side, because a distant aircraft is often
  already loud when recording starts or still rising when it stops: the
  side-minimum rule missed four of five user clips with audible planes. The
  rumble fires on 30-43 % of FSD50K speech, wind, rain and crowd clips, so it
  must stay possible. A rumble is marked Distant when it is low-heavy (low
  band 14 dB or more over the middle), its highs fall no more steeply than
  11 dB from middle to high (thunder and rain fall further) and its low band
  steps under 2 dB a frame (wind gusts more): 3 of 5 user clips, 2 % of
  FSD50K controls, still possible. With no Distant rumble, the whole clip
  is tested (`Whole`: low over middle 12 dB or more, middle over high 8 dB
  or less, same flick bar): a plane heard from start to finish leaves no
  quiet stretch to rise from. It adds a recorded plane clip (0.5 dB over the
  bar), not a cars-only one; adds 1.1-1.3 % of controls, 0 % of cars. Tried and
  dropped for detection: slow level wobble (turbulence) in the middle band
  over the low band (AUC 0.45 aircraft vs controls), and a single
  rise-and-fall event shape (AUC 0.67, 0.37 vs cars; labelled clips are too
  short for 10-90 s events). A spectral-shape classifier tuned on the
  labelled sets did not transfer to handheld clips of distant planes (their
  aircraft are near), and clip length confounds whole-clip features
  (AeroSonicDB aircraft clips are 20 s, background 10 s). Swells
  that hold a confirmed pass are dropped as already reported. Tried and
  dropped: per-second spectral features alone (fire on wind and fans as
  often as on cars), approach-versus-recede brightness, onset sharpness.
- Analyze also runs YAMNet (`internal/dsp/yamnet`, pure Go, Apache-2.0
  weights as float16, NOTICE alongside; `aircraft.go`, `Analysis.Aircraft`):
  0.975 s patches every 0.24 s, each scaled to RMS 0.1 over the 4 s around
  it (phone clips at their own level read as silence), aircraft score = max
  of the six aircraft classes, a patch at 0.25 or more is flagged, flagged
  patches within 5 s join. Always possible. Labelled clips at 0.25: heli
  100 %, jet 80 %, small plane 72 %, turboprop 68 %, piston 44 %; background
  5 %, car 21 %, train 34 %, fan 33 %. User phone clips: 5 of 10 plane clips,
  not the cars-only one. Scores near the bar move with the patch phase (a
  shifted or resampled copy can flip a clip). Changing the front end or the
  weights: `go test ./internal/dsp/yamnet` compares against the reference
  model's output in `testdata/chirp.txt`. Air-minus-traffic scoring was
  tried and dropped (kills recall).
- Detection changes are scored on real labelled clips, not only synthetic
  scenes: `scripts/test/prepare-real-clips.sh` (AeroSonicDB v0.3, CC BY-NC,
  and FSD50K CC0/CC BY clips in ignored `local/datasets/`) and
  `NOPPLER_CLIPS=... go test -run TestRealClips ./internal/pipeline`. Use a
  fixed per-label subset while iterating (full set ~90 min). AeroSonicDB
  "background" means no aircraft; it can hold road vehicles.
- Outputs are quantized to 16-bit before attacking; `NOPPLER_AAC=1` also
  round-trips through AAC 192k (ffmpeg on PATH or `noppler:local`).
- Heavy: the full matrix saturates every core for ~13 minutes. Ask before
  running it and prefer `GOMAXPROCS=4`.
- Default run: 48 kHz, 12 s, three scenes. `NOPPLER_ATTACK=full`: every scene,
  44.1 and 48 kHz, 60 s, three seeds, warp too.
- The steady-line attacker is judged against the defended control at the same
  frequency; without that, speech peaks at the source's fixed pitches read as
  leaks.
- `knownLeaks` lists defence/source/attacker cases the attacker still wins;
  they are logged, and
  `NOPPLER_ATTACK_STRICT=1` fails them. Remove an entry only when the fix
  passes the full matrix. Never loosen a threshold to make a case pass.
