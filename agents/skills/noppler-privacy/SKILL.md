---
name: noppler-privacy
description: >-
  Enforce Noppler local-first processing, honest anti-Doppler claims language,
  and boundaries that keep source media and processing decisions under user
  control.
globs:
  - "internal/**"
  - "web/src/**"
  - "desktop/**"
  - "README.md"
  - "docs/**"
---

# Noppler privacy

## Invariants

- Processing is local-first. Do not upload source or output media unless the
  user explicitly chooses an external share path outside this app.
- Angular must not own processing decisions, trust hashes, or filesystem
  authority for open/save of media.
- Copy and UI must not promise “undetectable,” “anonymous,” or guaranteed
  anti-geolocation. Prefer: disrupts Doppler-style low-frequency matching.
- Face redaction claims: a box or blur covers a face; a cloak "aims to
  confuse facial recognition software" and "may reduce matching by some current
  systems". Never say a cloak defeats recognition, anonymizes, is undetectable,
  or guarantees anything. The recognition check is "one test model, not a
  guarantee"; report its numbers as measured, low or high.
- Photos the user picks for redaction or for the "compare with another photo"
  check stay in memory or are written only where the user saves. Never log
  their paths in error messages, copy them, or add the comparison photo to
  history.
- Real people's photos never go into the repository, test data, or CI. Face
  tests use generated images or fixtures the user has approved.
- Temp work dirs are private, rooted, and cleaned up after success or failure
  when safe.
- Log export is user-triggered. Do not phone home diagnostics.
- Only two features use the network, and each only after the user clicks
  for it: the location map (tiles for the area around the position, from
  the map tile host) and "Look up exact address" (the exact position, sent
  from Go by `internal/geocode` to Photon, with a disclosure shown before
  the click). The nearest town shown by default comes from embedded data
  (`internal/places`) and sends nothing. Never prefetch, never send a
  position anywhere else, and never log coordinates, places or addresses.

## Escalate

Stop and report if asked to add silent network exfil of media, weaken claims
into guarantees, or let the frontend authorize processing paths without native
dialogs.
