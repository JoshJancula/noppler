# How noppler processes audio

A vehicle passing a microphone bends the pitch of its engine, rotor or
propeller tones along a Doppler curve. Fitting that curve gives speed, closest
distance and time of the pass, and steady tones such as mains hum can be
matched against grid or flight records. noppler removes those cues and checks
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

Each run uses fresh cryptographic randomness. `--seed` exists for
reproducible tests only.

## Mode differences

- **strip** hard-zeros everything outside 300-3400 Hz before the steps above.
- **destroy** hard-zeros below 50 Hz and replaces 50-500 Hz with new noise
  (`noise`) or bends what is left of it along a slow random path over a noise
  bed (`warp`). `--strength` (0-1, default 0.85) sets how loud the
  replacement is and how far `warp` bends. Speech in 50-500 Hz is replaced
  too.
- Both modes average stereo to mono by default. The time and level difference
  between two microphones can give a passing source's bearing.
  `--mono=false` keeps stereo and those cues.
- `--decoy` adds quiet false passes shaped like cars, propellers and
  helicopters. Some are random. Others imitate a removed pass a few seconds
  away from it.

## How it is tested

The Go tests attack the output. They fit Doppler curves, look for the trough
a removed curve leaves, run long-window and mains-hum searches and check
stereo bearing. The scenes include helicopters, cars, jets, propeller aircraft,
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
- Broadband cues (the loudness rise and fall of a pass, ground-reflection
  patterns) are not removed.
- Very loud tones (50 dB or more over the floor) can leave faint window
  skirts.
- The whole recording is held in memory, about 3x its decoded size.
