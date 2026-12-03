package friends

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func rsvgTool(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		t.Skip("rsvg-convert is not on this computer")
	}
}

func writeTestFile(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodePrepared(t *testing.T, dir string, file MediaFile) image.Image {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, file.File))
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestPrepareSVGDrawsItIntoAPictureAndKeepsNoneOfItsSource(t *testing.T) {
	rsvgTool(t)
	source, out := t.TempDir(), t.TempDir()
	svg := "\xEF\xBB\xBF<?xml version=\"1.0\"?>\n<!-- drawn for Kai Lindqvist -->\n" +
		`<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100" viewBox="0 0 200 100">` +
		`<title>secret-title-northwind</title><desc>secret-desc</desc>` +
		`<rect width="200" height="100" fill="#d02020"/></svg>`
	file, err := PrepareMedia(context.Background(), writeTestFile(t, filepath.Join(source, "drawing.svg"), []byte(svg)), out)
	if err != nil {
		t.Fatal(err)
	}
	if file.Kind != KindImage || file.Width != maxImageSide || file.Height != maxImageSide/2 {
		t.Fatalf("file = %+v, want a %dx%d picture", file, maxImageSide, maxImageSide/2)
	}
	raw, _ := os.ReadFile(filepath.Join(out, file.File))
	for _, secret := range []string{"secret-title", "secret-desc", "Lindqvist", "<svg"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("prepared picture carries %q", secret)
		}
	}
	r, g, b, _ := decodePrepared(t, out, file).At(file.Width/2, file.Height/2).RGBA()
	if r>>8 < 180 || g>>8 > 60 || b>>8 > 60 {
		t.Errorf("centre = %d,%d,%d, want the drawing's red", r>>8, g>>8, b>>8)
	}
}

func TestPrepareSVGLoadsNoOtherFile(t *testing.T) {
	rsvgTool(t)
	source, out := t.TempDir(), t.TempDir()
	green := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			green.Set(x, y, color.RGBA{0, 200, 0, 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, green); err != nil {
		t.Fatal(err)
	}
	sibling := writeTestFile(t, filepath.Join(source, "private.png"), encoded.Bytes())
	svg := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100" height="100">` +
		`<rect width="100" height="100" fill="#d02020"/>` +
		`<image href="private.png" x="0" y="0" width="50" height="100"/>` +
		`<image xlink:href="file://` + sibling + `" x="50" y="0" width="50" height="100"/></svg>`
	file, err := PrepareMedia(context.Background(), writeTestFile(t, filepath.Join(source, "drawing.svg"), []byte(svg)), out)
	var refused *MediaRefusedError
	if errors.As(err, &refused) {
		return // refusing it outright keeps the other file out too
	}
	if err != nil {
		t.Fatal(err)
	}
	img := decodePrepared(t, out, file)
	for _, x := range []int{file.Width / 4, 3 * file.Width / 4} {
		if _, g, _, _ := img.At(x, file.Height/2).RGBA(); g>>8 > 100 {
			t.Errorf("x=%d shows the other file's green", x)
		}
	}
}

func TestPrepareSVGWithoutRsvgIsRefused(t *testing.T) {
	saved := lookRsvg
	lookRsvg = func() (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { lookRsvg = saved })
	source := t.TempDir()
	path := writeTestFile(t, filepath.Join(source, "drawing.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`))
	_, err := PrepareMedia(context.Background(), path, t.TempDir())
	var refused *MediaRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

func TestSniffSVGFromTheBytes(t *testing.T) {
	for text, want := range map[string]bool{
		`<svg xmlns="http://www.w3.org/2000/svg"/>`:            true,
		"\xEF\xBB\xBF \n<?xml version=\"1.0\"?><svg>":          true,
		`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN"><svg>`: true,
		`<!-- a comment --><svg>`:                              true,
		`<html><body><svg></svg></body></html>`:                false,
		`<?xml version="1.0"?><feed>not a drawing</feed>`:      false,
		`plain text that mentions <svg> later`:                 false,
	} {
		if got := sniff([]byte(text)) == "svg"; got != want {
			t.Errorf("sniff(%q) svg = %v, want %v", text, got, want)
		}
	}
}
