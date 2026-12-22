package comics

import (
	"bytes"
	"embed"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"path/filepath"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Onlora may send WebP.

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

//go:embed marks/*.png
var marks embed.FS

// Pets are the cats a comic can star, by the id the apps know them by.
var Pets = []string{"p05", "p11", "p12", "p13", "p14", "p15"}

// Pet is id when a comic can star it, and the first cat otherwise.
func Pet(id string) string {
	for _, pet := range Pets {
		if pet == id {
			return id
		}
	}
	return Pets[0]
}

const jpegQuality = 92

// keep writes a drawn picture into dir twice, as it is and with the cat mark
// under it, and returns the two file names. JPEG, because every app a comic is
// shared to shows one.
func keep(dir, name string, data []byte, pet string) (file, marked string, err error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 64 || config.Height < 64 || config.Width > 8192 || config.Height > 8192 {
		return "", "", errors.New("Onlora sent something that is no picture")
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", "", errors.New("the picture cannot be read")
	}
	write := func(name string, picture image.Image) error {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, picture, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return err
		}
		if err := atomicfile.Write(filepath.Join(dir, name), out.Bytes(), 0o600); err != nil {
			logger.Error("a comic's picture could not be kept", applog.Err(err))
			return errNotKept
		}
		return nil
	}
	file, marked = name+".jpg", name+"-cat.jpg"
	if err := write(file, picture); err != nil {
		return "", "", err
	}
	with, err := withMark(picture, pet)
	if err != nil {
		return "", "", err
	}
	return file, marked, write(marked, with)
}

// withMark is the picture with a strip of its own paper under it, the cat and
// mewla.ai at the right. Nothing of the drawing is covered.
func withMark(picture image.Image, pet string) (image.Image, error) {
	raw, err := marks.ReadFile("marks/" + Pet(pet) + ".png")
	if err != nil {
		return nil, err
	}
	mark, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	bounds := picture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	// Sizes are of a comic 1024 wide.
	scale := func(n int) int { return max(1, n*width/1024) }
	strip := scale(104)
	out := image.NewRGBA(image.Rect(0, 0, width, height+strip))
	draw.Draw(out, out.Bounds(), image.NewUniform(paper(picture)), image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, 0, width, height), picture, bounds.Min, draw.Src)
	w, h := scale(mark.Bounds().Dx()), scale(mark.Bounds().Dy())
	left, top := width-w-scale(36), height+(strip-h)/2-scale(6)
	xdraw.CatmullRom.Scale(out, image.Rect(left, top, left+w, top+h), mark, mark.Bounds(), xdraw.Over, nil)
	return out, nil
}

// paper is the colour of the picture's lowest rows, which are margin.
func paper(picture image.Image) color.Color {
	bounds := picture.Bounds()
	var r, g, b, n uint64
	for y := max(bounds.Min.Y, bounds.Max.Y-4); y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x += 3 {
			red, green, blue, _ := picture.At(x, y).RGBA()
			r, g, b, n = r+uint64(red), g+uint64(green), b+uint64(blue), n+1
		}
	}
	return color.RGBA64{uint16(r / n), uint16(g / n), uint16(b / n), 0xffff}
}
