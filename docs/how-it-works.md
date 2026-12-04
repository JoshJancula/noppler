# How Noppler processes audio

A vehicle passing a microphone bends the pitch of its engine, rotor or
propeller tones along a Doppler curve. Fitting that curve gives speed, closest
distance and time of the pass, and steady tones such as mains hum can be
matched against grid or flight records. Noppler removes those cues and checks
its output with the same searches an analyst would run.

## Steps, both modes

1. **Steady tones.** Long steady spectral lines (rotor, propeller, turbine,
   mains hum and its harmonics) are found at two time resolutions, including
   faint lines that only show in a ~10 s average. They are removed and refilled
   with noise at the surrounding level so they leave no dip.
2. **Doppler passes.** For each guess of a pass (speed, distance, time) the
   search undoes its Doppler shift and looks for harmonics that line up. Each
   pass it finds has its curves cleared and refilled with the same frequencies
   taken from a moment when no found source sounds there. The refilled audio
   holds the same speech and room sound as its surroundings.
3. **Distant aircraft.** A slower search with ~1.4 s windows looks for
   aircraft a few kilometres off. Their pitch bends over a minute or more, often
   too faintly to hear.
4. **Re-check.** The output is searched again and anything still found is
   removed.
5. **Ground reflection.** Over hard ground the microphone also hears a pass
   off the ground a few milliseconds late. The two copies make a ripple across
   the spectrum whose spacing follows the pass, even without any engine tone.
   The ripple is found in the output and its troughs are filled with noise.

A sound classifier (YAMNet) tells voices from vehicles. A pass found where it
hears a voice and no vehicle is a syllable's falling pitch and is left alone,
and steady lines are not removed from such a moment, because a voice holding
its pitch looks like an engine. Mains hum is removed everywhere.

Each run uses fresh cryptographic randomness. `--seed` exists for
reproducible tests only.

## Mode differences

- **strip** hard-zeros everything outside 300-3400 Hz before the steps above.
- **destroy** hard-zeros below 50 Hz and reworks 50-500 Hz for the whole
  recording. `noise` replaces it with the recording's own quiet background,
  copied from elsewhere in the file a stretch at a time (generated noise
  when there is too little of it), which takes a voice's pitch
  and depth with it. `warp` bends it along a slow random path over a noise
  bed, which a voice survives; but a steady tone the removal missed still
  shows in a long average, and a removed pass can leave its curve a little
  emptier than its surroundings. `auto` (default), where the classifier
  hears speech and no vehicle, keeps only the voice's own loud bins (12 dB
  over the background), removing what was detected there, and uses the
  `noise` fill for the quieter bins between them, everywhere else, and below
  the lowest voice pitch (65 Hz). A vehicle under a voice that detection
  misses stays in only where it is about as loud as the voice.
  `--strength` (0-1, default 0.85)
  sets how loud the noise is and how far `warp` bends.
- Both modes average stereo to mono by default. The time and level difference
  between two microphones can give a passing source's bearing.
  `--mono=false` keeps stereo and those cues.
- `--decoy` adds quiet false passes shaped like cars, propellers and
  helicopters. Some are random. Others imitate a removed pass a few seconds
  away from it.

## How it is tested

The Go tests attack the output. They fit Doppler curves, look for the trough
a removed curve leaves, run long-window, mains-hum, ridge-tracking and
ground-reflection searches and check stereo bearing. The scenes include helicopters, cars, jets, propeller aircraft,
drones and overlapping passes. `NOPPLER_ATTACK=full` runs the full scene matrix.
A labelled set of real recordings can be scored as well (see
[CONTRIBUTING.md](../CONTRIBUTING.md)).

## Known limits

- A source whose harmonics are faint everywhere can escape every search.
- A distant flyover too faint for the slow search can still be fit over a
  long recording by an analyst who knows roughly what to look for.
- A helicopter's dense rotor comb is removed only when the recording has a
  clean moment to refill it from. Otherwise it is left in place, because a
  noise-filled sweep is easier to fit than the faint comb.
- A loud source passing within metres can leave a slight trace along its
  curve. It fills most of the band for many seconds, so little clean audio
  is left to refill from.
- The loudness rise and fall of a pass is not removed and gives its time.
- A pass found while the classifier hears a voice and no vehicle is left
  to the band-wide steps (strip's band limit, destroy's low band), not
  removed along its curve. An aircraft the classifier misses under talking
  is treated that way.
- After the ground-reflection fill, a weaker ripple can remain in quiet
  outdoor recordings. In tests it no longer gives the pass's distance.
- Very loud tones (50 dB or more over the floor) can leave faint window
  skirts.
- The whole recording is held in memory, about 3x its decoded size.
