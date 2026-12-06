# Test scripts

Integration and smoke tests only. Do not put image/package builds here.

- [`prepare-real-clips.sh`](prepare-real-clips.sh) `DATASETS_DIR OUT_DIR`:
  converts labelled public recordings (AeroSonicDB v0.3, FSD50K CC0/CC BY
  clips; download them into ignored `local/datasets/`) into a manifest for
  `NOPPLER_CLIPS=OUT_DIR/manifest.csv go test -run TestRealClips -v ./internal/pipeline`.
