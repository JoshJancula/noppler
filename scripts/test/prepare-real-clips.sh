#!/usr/bin/env bash
# Builds the labelled real-clip set that internal/pipeline TestRealClips scores.
#
# Usage: scripts/test/prepare-real-clips.sh DATASETS_DIR OUT_DIR
#
# DATASETS_DIR holds the unpacked public datasets (kept in ignored local/):
#   aerosonicdb-0.3/  AeroSonicDB YPAD-0523 v0.3 (zenodo 8004108; its own
#                     LICENSE.txt says CC BY-NC 4.0: local, non-commercial
#                     testing only): sample_meta.csv plus the unzipped audio
#   fsd50k/           FSD50K (zenodo 4060432): FSD50K.ground_truth/,
#                     FSD50K.metadata/ and eval_whole.zip (joined eval audio)
# Only CC0 and CC BY clips are taken from FSD50K; without its eval audio the
# set is AeroSonicDB only. Clips are converted to
# 48 kHz 16-bit WAV with the noppler:local runtime image's ffmpeg and listed
# in OUT_DIR/manifest.csv. Nothing leaves the machine.
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 DATASETS_DIR OUT_DIR" >&2
  exit 2
fi
data=$(cd "$1" && pwd)
mkdir -p "$2"
out=$(cd "$2" && pwd)
image=${NOPPLER_IMAGE:-noppler:local}

python3 -I - "$data" "$out" <<'PY'
import csv, json, os, random, sys, zipfile

data, out = sys.argv[1], sys.argv[2]
rng = random.Random(7)
rows = []   # (source path relative to data, out name, source, label, positive)

aero = os.path.join(data, "aerosonicdb-0.3")
wavs = {}
for root, _, files in os.walk(aero):
    for f in files:
        if f.endswith(".wav"):
            wavs[f] = os.path.relpath(os.path.join(root, f), data)
sub = {"1": "plane-piston", "2": "plane-turboprop", "3": "plane-jet", "4": "helicopter"}
meta = list(csv.DictReader(open(os.path.join(aero, "sample_meta.csv"))))
jets = [m for m in meta if m["subclass"] == "3"]
keep_jets = {m["filename"] for m in jets if m["train-test"] == "test"}
keep_jets |= {m["filename"] for m in rng.sample([m for m in jets if m["train-test"] == "train"], 60)}
quiet = [m for m in meta if m["class"] == "0"]
keep_quiet = {m["filename"] for m in quiet if m["train-test"] == "test"}
keep_quiet |= {m["filename"] for m in rng.sample([m for m in quiet if m["train-test"] == "train"], 60)}
for m in meta:
    fn = m["filename"]
    if fn not in wavs:
        continue
    if m["class"] == "1" and (m["subclass"] != "3" or fn in keep_jets):
        rows.append((wavs[fn], "aero_" + fn, "aerosonicdb", sub[m["subclass"]], "1"))
    elif fn in keep_quiet:
        rows.append((wavs[fn], "aero_" + fn, "aerosonicdb", "background", "0"))

fsd = os.path.join(data, "fsd50k")
if not os.path.exists(os.path.join(fsd, "eval_whole.zip")):
    print("fsd50k eval_whole.zip missing: AeroSonicDB only")
    fsd = None
info = {} if fsd is None else json.load(open(os.path.join(fsd, "FSD50K.metadata", "eval_clips_info_FSD50K.json")))
def free(fname):
    lic = info.get(fname, {}).get("license", "").rstrip("/")
    return lic.endswith("/zero/1.0") or lic.endswith("/by/3.0") or lic.endswith("/by/4.0")
vehicle = {"Aircraft", "Fixed-wing_aircraft_and_airplane", "Train", "Rail_transport",
           "Car", "Car_passing_by", "Motor_vehicle_(road)", "Truck", "Bus", "Motorcycle",
           "Traffic_noise_and_roadway_noise", "Engine", "Vehicle", "Helicopter"}
pos = [("Fixed-wing_aircraft_and_airplane", "plane-fsd"), ("Train", "train"), ("Car_passing_by", "car-passing")]
# The later classes are steady or swelling roars a noise detector can mistake
# for an engine; appended so the earlier draws stay the same.
neg = [("Speech", "speech", 120), ("Wind", "wind", 60), ("Rain", "rain", 40), ("Bird", "birds", 40),
       ("Waves_and_surf", "surf", 30), ("Stream", "water", 30), ("Mechanical_fan", "fan", 30),
       ("Microwave_oven", "appliance", 15), ("Drill", "appliance", 15), ("Crowd", "crowd", 30),
       ("Music", "music", 40), ("Thunder", "thunder", 20)]
names = set() if fsd is None else set(zipfile.ZipFile(os.path.join(fsd, "eval_whole.zip")).namelist())
gt = [] if fsd is None else list(csv.DictReader(open(os.path.join(fsd, "FSD50K.ground_truth", "eval.csv"))))
member = {os.path.basename(n)[:-4]: n for n in names if n.endswith(".wav")}
taken = set()
for cls, label in pos:
    for g in gt:
        if cls in g["labels"].split(",") and free(g["fname"]) and g["fname"] in member and g["fname"] not in taken:
            taken.add(g["fname"])
            rows.append(("zip:" + member[g["fname"]], f"fsd_{g['fname']}.wav", "fsd50k", label, "1"))
for cls, label, n in neg:
    pool = [g for g in gt if cls in g["labels"].split(",") and not vehicle & set(g["labels"].split(","))
            and free(g["fname"]) and g["fname"] in member and g["fname"] not in taken]
    for g in rng.sample(pool, min(n, len(pool))):
        taken.add(g["fname"])
        rows.append(("zip:" + member[g["fname"]], f"fsd_{g['fname']}.wav", "fsd50k", label, "0"))

zips = [r for r in rows if r[0].startswith("zip:")]
if zips:
    z = zipfile.ZipFile(os.path.join(fsd, "eval_whole.zip"))
    stage = os.path.join(out, "stage")
    os.makedirs(stage, exist_ok=True)
    for r in zips:
        with z.open(r[0][4:]) as src, open(os.path.join(stage, r[1]), "wb") as dst:
            dst.write(src.read())
with open(os.path.join(out, "convert.list"), "w") as f:
    for r in rows:
        src = "/out/stage/" + r[1] if r[0].startswith("zip:") else "/in/" + r[0]
        f.write(f"{src}|/out/clips/{r[1]}\n")
with open(os.path.join(out, "manifest.csv"), "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["path", "source", "label", "positive"])
    for r in rows:
        w.writerow(["clips/" + r[1], r[2], r[3], r[4]])
print(f"{len(rows)} clips selected")
PY

mkdir -p "$out/clips"
docker run --rm --entrypoint sh -v "$data:/in:ro" -v "$out:/out" "$image" -c '
  while IFS="|" read -r src dst; do
    ffmpeg -nostdin -loglevel error -y -i "$src" -ar 48000 -c:a pcm_s16le "$dst" || echo "failed: $src" >&2
  done < /out/convert.list'
rm -rf "$out/stage" "$out/convert.list"
echo "manifest: $out/manifest.csv"
