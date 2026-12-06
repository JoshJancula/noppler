package cli

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // decode the saved copy for the check
	_ "image/png"  // decode the saved copy for the check
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JoshJancula/noppler/internal/redact"
	"github.com/spf13/cobra"
)

// redactReminder prints after every successful run; no flag turns it off.
const redactReminder = "Check the file before you share it. Face detection can miss faces, and people can still be\n" +
	"recognized from other details. To cover a missed face, run `noppler redact --list FILE` to see\n" +
	"the boxes, then run again with --box for the face.\n"

// suggest is Snapshot.Suggest; tests replace it to simulate a detector failure.
var suggest = (*redact.Snapshot).Suggest

// saveRedaction and checkSaved are Snapshot.SaveContext and the recognition
// check; tests replace them because a real cloak needs a real face.
var (
	saveRedaction = (*redact.Snapshot).SaveContext
	checkSaved    = func(snap *redact.Snapshot, saved image.Image) ([]redact.Face, []redact.FaceEffect, error) {
		faces := snap.Faces(redact.CheckDetect)
		if len(faces) == 0 {
			return nil, nil, nil
		}
		eff, err := snap.Effectiveness(saved, faces)
		return faces, eff, err
	}
)

func redactCommand() *cobra.Command {
	var (
		output   string
		list     bool
		noDetect bool
		boxArgs  []string
		style    string
		opacity  float64
		blur     float64
		level    string
		faint    bool
		noCheck  bool
	)
	cmd := &cobra.Command{
		Use:   "redact [flags] FILE",
		Short: "Cover faces in a photo with black boxes, blur, or a cloak, without a review step",
		Long: "redact writes a copy of a JPEG, PNG, or HEIC photo with solid black boxes over the faces\n" +
			"face detection suggests, plus any boxes given with --box. The copy is built from the\n" +
			"pixels alone, so it carries none of the source's metadata; only the colour profile is kept.\n" +
			"HEIC photos are saved as JPEG. An existing file is never replaced.\n\n" +
			"For a photo you will share, use the desktop app: it shows every box for you to check and\n" +
			"correct before saving. This command does not review its output. Face detection can miss\n" +
			"faces, and a box hides only what is under it: clothing, tattoos, surroundings, and other\n" +
			"details can still identify someone. Check the output before you share it.\n\n" +
			"Boxes are x,y,width,height in pixels of the upright photo, measured from the top-left.\n" +
			"Use --list to see the suggested boxes, then --box to add a face that was missed.\n\n" +
			"--style box (the default) fills each box with black; it is the strongest style.\n" +
			"--style blur blurs a soft oval inside each box instead. Below full opacity, or below\n" +
			"the measured blur minimum, facial recognition software could likely still match a face.\n" +
			"--style cloak keeps the face recognisable to people and adds a faint pattern that aims to\n" +
			"confuse facial recognition software. It may reduce matching by some current systems; it is\n" +
			"not a guarantee, and it is weaker than a box or blur. --level light, standard, or strong\n" +
			"sets how hard it works (stronger is more visible and slower: about 10 to 25 seconds per\n" +
			"face). --faint-blur softens the face slightly under the cloak for more protection. A\n" +
			"cloaked photo is saved as a sharing copy at most 1080 pixels on its long side.\n\n" +
			"After saving, each face of the original is looked for in the copy after a simulated\n" +
			"upload and compared with one recognition model (SFace). The result is printed per face;\n" +
			"it is one test model, not a guarantee about any other. --no-check skips it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra, err := parseBoxes(boxArgs)
			if err != nil {
				return err
			}
			in, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			data, err := redact.ReadFile(in)
			if err != nil {
				return err
			}
			snap, err := redact.Decode(cmd.Context(), data, redact.Options{})
			if err != nil {
				return err
			}

			status := "skipped (--no-detect)"
			var suggested []redact.Rect
			if !noDetect {
				var st redact.Status
				suggested, st = suggest(snap, redact.DefaultDetect)
				status = string(st)
				if st == redact.StatusUnavailable {
					fmt.Fprintln(cmd.ErrOrStderr(), "Face detection could not run on this photo. Add a box over each face with --box x,y,width,height.")
				}
			}
			if list {
				printRedactList(cmd.OutOrStdout(), filepath.Base(in), snap, status, suggested)
				return nil
			}

			rects := append(suggested, extra...)
			if len(rects) == 0 {
				return fmt.Errorf("no boxes to cover: run with --list to see what detection found, or add --box x,y,width,height")
			}
			cloak := redact.Style(style) == redact.StyleCloak
			if !cloak && (cmd.Flags().Changed("level") || faint) {
				return fmt.Errorf("--level and --faint-blur apply only to --style cloak")
			}
			boxes := make([]redact.Mask, len(rects))
			for i, r := range rects {
				boxes[i] = redact.Mask{Rect: r, Style: redact.Style(style), Opacity: opacity, Blur: blur}
				if cloak {
					boxes[i].Level, boxes[i].FaintBlur = redact.CloakLevel(level), faint
				}
			}
			if err := redact.Validate(boxes, snap.Width(), snap.Height()); err != nil {
				return err
			}
			warnWeakStyle(cmd.ErrOrStderr(), boxes[0])
			dest := snap.DefaultOutput(in)
			if output != "" {
				if dest, err = filepath.Abs(output); err != nil {
					return err
				}
				if dest, err = snap.OutputPath(dest); err != nil {
					return err
				}
			}
			written, err := saveRedaction(snap, cmd.Context(), dest, boxes, cloakProgress(cmd.ErrOrStderr()))
			if err != nil {
				return cloakError(err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), written)
			fmt.Fprintln(cmd.ErrOrStderr(), fileURL(written))
			if !noCheck {
				if err := printCheck(cmd.ErrOrStderr(), snap, written, boxes); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "The recognition check could not run: %v\n", err)
				}
			}
			fmt.Fprint(cmd.ErrOrStderr(), redactReminder)
			return nil
		},
	}
	cmd.Flags().BoolVar(&list, "list", false, "print the detection result and the suggested boxes; write nothing")
	cmd.Flags().StringArrayVar(&boxArgs, "box", nil, "add a box x,y,width,height in photo pixels (repeatable)")
	cmd.Flags().BoolVar(&noDetect, "no-detect", false, "skip face detection and use only --box")
	cmd.Flags().StringVarP(&output, "output", "o", "", "output path (default: <input>_redacted.<ext> beside the input)")
	cmd.Flags().StringVar(&style, "style", string(redact.StyleBox), "how to hide each box: box, blur, or cloak")
	cmd.Flags().StringVar(&level, "level", string(redact.CloakStandard), "cloak strength: light, standard, or strong")
	cmd.Flags().BoolVar(&faint, "faint-blur", false, "soften the face slightly under the cloak")
	cmd.Flags().BoolVar(&noCheck, "no-check", false, "skip the recognition check after saving")
	cmd.Flags().Float64Var(&opacity, "opacity", 1, "opacity of black boxes, above 0 and at most 1")
	cmd.Flags().Float64Var(&blur, "blur", redact.DefaultBlur, "blur strength: sigma as a fraction of the box width")
	return cmd
}

// warnWeakStyle prints when a setting falls below what spike S1 measured as
// enough to stop facial recognition models matching the face.
func warnWeakStyle(w io.Writer, m redact.Mask) {
	switch {
	case m.Style == redact.StyleBox && m.Opacity < redact.OpacityWarnBelow:
		fmt.Fprintln(w, "Warning: boxes below full opacity can be seen through; facial recognition software could likely still match the faces.")
	case m.Style == redact.StyleBlur && m.Blur < redact.BlurWarnBelow:
		fmt.Fprintf(w, "Warning: blur %.2f is below the measured minimum of %.2f; facial recognition software could likely still match the faces.\n", m.Blur, redact.BlurWarnBelow)
	}
}

// cloakProgress prints cloak progress to w as overall percent, at most once per
// ten percent and at the start of each face.
func cloakProgress(w io.Writer) func(redact.CloakProgress) {
	last, lastFace := -1, 0
	return func(p redact.CloakProgress) {
		if p.Faces < 1 || p.Steps < 1 {
			return
		}
		pct := ((p.Face-1)*p.Steps + p.Step) * 100 / (p.Faces * p.Steps)
		if p.Face == lastFace && pct/10 == last/10 {
			return
		}
		last, lastFace = pct, p.Face
		fmt.Fprintf(w, "[%3d%%] cloak: face %d of %d\n", pct, p.Face, p.Faces)
	}
}

// cloakError explains a box the cloak could not work on.
func cloakError(err error) error {
	be, ok := errors.AsType[*redact.CloakBoxError](err)
	switch {
	case !ok:
		return err
	case errors.Is(err, redact.ErrNoFace):
		return fmt.Errorf("box %d: no face was found for the cloak to work on; check the box with --list, or use --style box or blur: %w", be.Index+1, err)
	case errors.Is(err, redact.ErrCloakFace):
		return fmt.Errorf("box %d: the face is too small to cloak; use --style box or blur: %w", be.Index+1, err)
	}
	return err
}

// printCheck runs the recognition check on the written copy and prints one
// line per face of the original.
func printCheck(w io.Writer, snap *redact.Snapshot, path string, masks []redact.Mask) error {
	data, err := redact.ReadFile(path)
	if err != nil {
		return err
	}
	saved, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	faces, effects, err := checkSaved(snap, saved)
	if err != nil {
		return err
	}
	if len(faces) == 0 {
		fmt.Fprintln(w, "Recognition check: no face was found in the original to test.")
		return nil
	}
	if len(effects) != len(faces) {
		return fmt.Errorf("%d results for %d faces", len(effects), len(faces))
	}
	fmt.Fprintln(w, "Recognition check (after a simulated upload):")
	for i, f := range faces {
		fmt.Fprintf(w, "  face %d at %d,%d,%d,%d%s: %s\n", i+1, int(f.X), int(f.Y), int(f.Width), int(f.Height), coveredNote(f, masks), verdict(effects[i]))
	}
	fmt.Fprintf(w, "Tested with one face detector (YuNet) and one recognition model (SFace); a similarity of %.1f%%\n"+
		"or more counts as the same person. This is one test model, not a guarantee: other systems may do\n"+
		"better or worse.\n", redact.SFaceMatch*100)
	return nil
}

func verdict(e redact.FaceEffect) string {
	pct := max(0, e.Similarity*100)
	switch {
	case !e.Found:
		return "no face found in the copy"
	case e.Match:
		return fmt.Sprintf("%.0f%% match, still recognised as the same person", pct)
	}
	return fmt.Sprintf("%.0f%% match, not recognised as the same person", pct)
}

// coveredNote flags a face whose centre no box covers.
func coveredNote(f redact.Face, masks []redact.Mask) string {
	cx, cy := f.X+f.Width/2, f.Y+f.Height/2
	for _, m := range masks {
		r := m.Rect
		if cx >= float64(r.X) && cx < float64(r.X+r.Width) && cy >= float64(r.Y) && cy < float64(r.Y+r.Height) {
			return ""
		}
	}
	return " (not covered by a box)"
}

// parseBoxes reads --box values of the form x,y,width,height.
func parseBoxes(args []string) ([]redact.Rect, error) {
	boxes := make([]redact.Rect, 0, len(args))
	for _, a := range args {
		parts := strings.Split(a, ",")
		if len(parts) != 4 {
			return nil, fmt.Errorf("--box %q: want x,y,width,height", a)
		}
		var v [4]int
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil {
				return nil, fmt.Errorf("--box %q: %q is not a whole number", a, p)
			}
			v[i] = n
		}
		boxes = append(boxes, redact.Rect{X: v[0], Y: v[1], Width: v[2], Height: v[3]})
	}
	return boxes, nil
}

func printRedactList(w io.Writer, name string, snap *redact.Snapshot, status string, boxes []redact.Rect) {
	fmt.Fprintf(w, "%s: %dx%d, saves as %s\n", name, snap.Width(), snap.Height(), snap.Output())
	fmt.Fprintf(w, "detection: %s\n", status)
	for i, b := range boxes {
		fmt.Fprintf(w, "box %d: %d,%d,%d,%d\n", i+1, b.X, b.Y, b.Width, b.Height)
	}
}

// fileURL is a file:// link to an absolute path, with spaces and other
// characters escaped.
func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive paths: /C:/Users/...
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
