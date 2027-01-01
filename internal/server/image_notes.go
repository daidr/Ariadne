package server

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/disintegration/imaging"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// Render once before the message transaction. The derived file has its own
// immutable identity for image budgets, cache keys and native session replay.
func (h *conversationServiceHandler) prepareMarkedImage(ctx context.Context, project, id string, notes []core.ImageNote) (files.Prepared, error) {
	if len(notes) == 0 {
		return files.Prepared{}, badInput("attachments.imageNotes")
	}
	store := h.api.files
	info, err := store.AttachmentMetadata(ctx, project, []string{id})
	if err != nil {
		return files.Prepared{}, err
	}
	switch info[id].MIME {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return files.Prepared{}, badInput("attachments.imageNotes")
	}
	file, err := store.Read(ctx, id)
	if err != nil {
		return files.Prepared{}, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(file.Data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32_000_000/cfg.Height {
		return files.Prepared{}, badInput("attachments.imageNotes")
	}
	src, err := imaging.Decode(bytes.NewReader(file.Data), imaging.AutoOrientation(true))
	if err != nil {
		return files.Prepared{}, badInput("attachments.imageNotes")
	}
	bounds := src.Bounds()
	ratio := math.Min(1, 2560/float64(max(bounds.Dx(), bounds.Dy())))
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(bounds.Dx())*ratio)), max(1, int(float64(bounds.Dy())*ratio))))
	if ratio < 1 {
		src = imaging.Resize(src, dst.Rect.Dx(), dst.Rect.Dy(), imaging.Linear)
	}
	draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Rect, src, src.Bounds().Min, draw.Over)
	for i, n := range notes {
		drawImageNote(dst, n, i+1)
	}
	var buf bytes.Buffer
	mime := "image/png"
	if err := png.Encode(&buf, dst); err != nil {
		return files.Prepared{}, err
	}
	if buf.Len() > 5<<20 {
		mime = "image/jpeg"
		buf.Reset()
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80}); err != nil {
			return files.Prepared{}, err
		}
	}
	if buf.Len() > 5<<20 {
		return files.Prepared{}, badInput("attachments.imageNotes")
	}
	return files.Prepare(mime, buf.Bytes(), true)
}

func drawImageNote(dst *image.RGBA, n core.ImageNote, number int) {
	width, height := dst.Rect.Dx(), dst.Rect.Dy()
	x, y := min(width-1, int(n.X*float64(width))), min(height-1, int(n.Y*float64(height)))
	stroke := max(2, max(width, height)/640)
	ink := image.NewUniform(color.RGBA{218, 25, 84, 255})
	fill := func(r image.Rectangle) {
		draw.Draw(dst, r.Inset(-1), image.White, image.Point{}, draw.Src)
		draw.Draw(dst, r, ink, image.Point{}, draw.Src)
	}
	if n.W == 0 {
		// Keep the target pixel visible through a contrasting ring.
		radius := 3 * stroke
		for dx := -radius - 1; dx <= radius+1; dx++ {
			for dy := -radius - 1; dy <= radius+1; dy++ {
				dist := math.Hypot(float64(dx), float64(dy))
				if dist >= float64(radius-stroke) && dist <= float64(radius) {
					dst.Set(x+dx, y+dy, ink.C)
				} else if dist >= float64(radius-stroke-1) && dist <= float64(radius+1) {
					dst.Set(x+dx, y+dy, color.White)
				}
			}
		}
	} else {
		right := max(x+stroke, int((n.X+n.W)*float64(width)))
		bottom := max(y+stroke, int((n.Y+n.H)*float64(height)))
		fill(image.Rect(x, y, right, y+stroke))
		fill(image.Rect(x, bottom-stroke, right, bottom))
		fill(image.Rect(x, y, x+stroke, bottom))
		fill(image.Rect(right-stroke, y, right, bottom))
	}
	// Put the label outside the region when possible, including at image edges.
	label := strconv.Itoa(number)
	scale := stroke / 2
	lw, lh := 7*len(label)+6, 17
	if lw*scale > width || lh*scale > height {
		return
	}
	badge := image.NewRGBA(image.Rect(0, 0, lw, lh))
	draw.Draw(badge, badge.Rect, ink, image.Point{}, draw.Src)
	pen := font.Drawer{Dst: badge, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(3, 13)}
	pen.DrawString(label)
	bx, by := min(x, width-lw*scale), y-lh*scale-4*stroke
	if by < 0 {
		by = min(height-lh*scale, y+4*stroke)
		if n.W != 0 && x+int(n.W*float64(width))+lw*scale+stroke < width {
			bx = x + int(n.W*float64(width)) + stroke
			by = min(y, height-lh*scale)
		}
	}
	labelRect := image.Rect(bx, by, bx+lw*scale, by+lh*scale)
	fill(labelRect)
	draw.Draw(dst, labelRect, imaging.Resize(badge, labelRect.Dx(), labelRect.Dy(), imaging.NearestNeighbor), image.Point{}, draw.Src)
}
