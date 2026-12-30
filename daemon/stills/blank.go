package stills

import (
	"bytes"
	"image"
	"image/draw"
	"os"

	"github.com/gen2brain/webp"
)

const (
	// A picture is looked at in squares, blankCells of them across, and has nothing on it when fewer than one in
	// blankShare holds anything but its one colour: a speck, a spinner. A short line of text is more.
	blankCells = 60
	blankShare = 200
	// blankNear is how far a colour is from the picture's own and still that colour (a WebP's noise, a page's tint).
	blankNear = 32
	// blankBar is the part of a wide picture its window's tabs and address take, which say nothing of the page. A tall
	// one is the page alone, laid out for a phone.
	blankBar = 8
	// blankEdge is the share of its width left out all round: the window's own edge is a line there.
	blankEdge = 90
	// blankBytes is more than the file of a picture with nothing on it takes.
	blankBytes = 5 << 10
)

// nothingOn says whether a small picture is of a page with nothing on it: about:blank, one still empty while it loads.
// Such a page is no picture: it is not kept, not sent, and one kept before this rule is not given.
func nothingOn(img *image.RGBA) bool {
	box := img.Bounds()
	if box.Dx() > box.Dy() {
		box.Min.Y += box.Dy() / blankBar
	}
	box = box.Inset(box.Dx() / blankEdge)
	cell := max(1, box.Dx()/blankCells)
	counts := map[[3]uint8]int{}
	var own [3]uint8
	at := func(x, y int) [3]uint8 {
		p := img.Pix[img.PixOffset(x, y):]
		return [3]uint8{p[0], p[1], p[2]}
	}
	for y := box.Min.Y; y < box.Max.Y; y += 4 {
		for x := box.Min.X; x < box.Max.X; x += 4 {
			c := at(x, y)
			if counts[c]++; counts[c] > counts[own] {
				own = c
			}
		}
	}
	plain := func(c [3]uint8) bool {
		for i := range c {
			if d := int(c[i]) - int(own[i]); d > blankNear || d < -blankNear {
				return false
			}
		}
		return true
	}
	cells, held := 0, 0
	for top := box.Min.Y; top < box.Max.Y; top += cell {
		for left := box.Min.X; left < box.Max.X; left += cell {
			cells++
		look:
			for y := top; y < min(top+cell, box.Max.Y); y++ {
				for x := left; x < min(left+cell, box.Max.X); x++ {
					if !plain(at(x, y)) {
						held++
						break look
					}
				}
			}
		}
	}
	return held*blankShare < cells
}

// blankFile says whether a kept picture, size bytes long, is one of a page with nothing on it.
func blankFile(path string, size int64) bool {
	if size > blankBytes {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	picture, err := webp.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	img := image.NewRGBA(picture.Bounds())
	draw.Draw(img, img.Bounds(), picture, picture.Bounds().Min, draw.Src)
	return nothingOn(img)
}
