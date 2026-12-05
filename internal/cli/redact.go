package cli

import (
	"fmt"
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

func redactCommand() *cobra.Command {
	var (
		output   string
		list     bool
		noDetect bool
		boxArgs  []string
		style    string
		opacity  float64
		blur     float64
	)
	cmd := &cobra.Command{
		Use:   "redact [flags] FILE",
		Short: "Cover faces in a photo with solid black boxes, without a review step",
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
			"the measured blur minimum, face-recognition software could likely still match a face.",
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
			boxes := make([]redact.Mask, len(rects))
			for i, r := range rects {
				boxes[i] = redact.Mask{Rect: r, Style: redact.Style(style), Opacity: opacity, Blur: blur}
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
			written, err := snap.Save(dest, boxes)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), written)
			fmt.Fprintln(cmd.ErrOrStderr(), fileURL(written))
			fmt.Fprint(cmd.ErrOrStderr(), redactReminder)
			return nil
		},
	}
	cmd.Flags().BoolVar(&list, "list", false, "print the detection result and the suggested boxes; write nothing")
	cmd.Flags().StringArrayVar(&boxArgs, "box", nil, "add a box x,y,width,height in photo pixels (repeatable)")
	cmd.Flags().BoolVar(&noDetect, "no-detect", false, "skip face detection and use only --box")
	cmd.Flags().StringVarP(&output, "output", "o", "", "output path (default: <input>_redacted.<ext> beside the input)")
	cmd.Flags().StringVar(&style, "style", string(redact.StyleBox), "how to hide each box: box or blur")
	cmd.Flags().Float64Var(&opacity, "opacity", 1, "opacity of black boxes, above 0 and at most 1")
	cmd.Flags().Float64Var(&blur, "blur", redact.DefaultBlur, "blur strength: sigma as a fraction of the box width")
	return cmd
}

// warnWeakStyle prints when a setting falls below what spike S1 measured as
// enough to stop face-recognition models matching the face.
func warnWeakStyle(w io.Writer, m redact.Mask) {
	switch {
	case m.Style == redact.StyleBox && m.Opacity < redact.OpacityWarnBelow:
		fmt.Fprintln(w, "Warning: boxes below full opacity can be seen through; face-recognition software could likely still match the faces.")
	case m.Style == redact.StyleBlur && m.Blur < redact.BlurWarnBelow:
		fmt.Fprintf(w, "Warning: blur %.2f is below the measured minimum of %.2f; face-recognition software could likely still match the faces.\n", m.Blur, redact.BlurWarnBelow)
	}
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
