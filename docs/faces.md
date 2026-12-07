# How Noppler covers faces

Noppler saves a copy of a JPEG, PNG or HEIC photo with faces covered. The copy
is built from the pixels alone, so it carries none of the source's metadata.
Only the colour profile is kept. HEIC photos are saved as JPEG, and an
existing file is never replaced.

## Finding faces

A face detector (YuNet) suggests a box over each face it finds. It finds
turned and partly hidden faces as well as frontal ones, but it can miss faces
and it can flag things that are not faces.

## Styles

| Style | What it does | What people see |
|-------|--------------|-----------------|
| Black box | Fills the box with black | Nothing of the face |
| Blur | Blurs a soft oval inside the box | A blurred shape |
| Cloak | Adds a faint pattern aimed at facial recognition software | The face, slightly mottled |

A black box at full opacity is the strongest style. Below full opacity, or
below the default blur strength, facial recognition software could likely still match
the face. Noppler warns when a setting is that weak.

A cloak is for photos you want to share with the faces still visible. It aims
to confuse facial recognition software and may reduce matching by some current
systems. It is weaker than a box or blur, and it is not a guarantee.

## The cloak

The cloak changes the face's pixels, within a small limit, to move the face
away from the person as a recognition model (InsightFace MobileFaceNet) sees
it. It is
tuned to survive the resizing and JPEG compression of a social media upload.
A cloaked photo is saved as a sharing copy at most 1080 pixels on its long
side, the size most sites show.

| Level | Time per face | Change to the face |
|-------|---------------|--------------------|
| Light | up to about 10 s | Least visible |
| Standard | up to about 20 s | Slightly mottled skin |
| Strong | up to about 25 s | Mottled skin, darker brows |

**Faint blur** softens the face slightly under the cloak for more protection.
People can still recognise the face.

## The recognition check

Noppler checks each face the way a recognition system would see a shared
copy:

1. The copy is shrunk to 1080 pixels on its long side and JPEG compressed.
2. The face detector looks for the face there again.
3. A second recognition model (SFace), not the one the cloak was made with,
   compares that face with the original. A similarity of 36.4% or more counts
   as the same person.

A face can also be compared with another photo of the same person. That photo
is only read for the check. It is not saved, copied or uploaded.

The check is one test model. Other systems may do better or worse, and results
vary by photo.

## Measured results

These come from a small set of private test photos: 14 faces for the
same-photo test, and 20 pairs of photos of one person for the other-photo
test. They were measured with two recognition models the cloak was not made
with (SFace and FaceNet), after a simulated upload. Without a cloak, 90% of the other-photo pairs
matched.

| Level | Still matched, same photo | Still matched, other photos |
|-------|---------------------------|-----------------------------|
| Light | 86% | 30% |
| Standard | 46% | 12% |
| Strong | 18% | 5% |

Matching a face against another photo of the person is how most recognition
is used, and it is where the cloak does best. Matching against the uncloaked
original of the same photo is much harder to beat.

## Videos

Noppler finds the faces in every frame and follows each one through the
video. You review them on a timeline: remove a face, add one the detector
missed by drawing a box on a few frames (frames in between are filled in),
and choose blur or black box for each. Faces the detector was unsure of
start uncovered and are marked for you to check. Cloaking is for photos only.

The saved copy is an MP4 with the faces covered, the sound kept and no
metadata. An existing file is never replaced. Noppler then checks the saved
video: whether the test model still recognises each covered face, and
whether any face is in view with nothing covering it.

If you also want to remove Doppler signals, run Anti-doppler first and
redact faces in the video it saves. The sound is then encoded only once, and
the face check looks at the file you share.

## Known limits

- The detector can miss faces. A face with no box is not covered. In a video
  it is most likely to miss a face for a few frames, far away or turned
  aside, so watch the whole video before you share it.
- People can be recognised by clothing, tattoos, surroundings, their voice
  in a video, or the people around them. Covering a face hides only the face.
- A cloak is measured against today's models. Newer or different models may
  match a cloaked face, and a photo once shared cannot be taken back.
- A cloak needs a face the detector can find, at least 24 pixels wide. For
  other faces use a box or blur.
- The measured results above come from few faces and one person's photos.
