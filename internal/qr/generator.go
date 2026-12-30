// Package qr renders QR images locally. It performs no network access.
package qr

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"strconv"
	"strings"

	"github.com/black-sight/lure/internal/fault"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type layout struct {
	matrix                                    [][]bool
	scale, width, height, left, top, captionY int
	lines                                     []string
}

func prepare(destination string) (layout, error) {
	if !ValidDestination(destination) {
		return layout{}, fault.Invalid
	}
	code, err := qrcode.New(destination, qrcode.Medium)
	if err != nil {
		return layout{}, fault.Invalid
	}
	matrix := code.Bitmap()
	scale := max(4, 480/len(matrix))
	width := max(512, len(matrix)*scale+32)
	lines := []string{"Destination"}
	lineLength := (width - 32) / 7
	for text := destination; text != ""; {
		n := min(lineLength, len(text))
		lines = append(lines, text[:n])
		text = text[n:]
	}
	captionY := 16 + len(matrix)*scale + 20
	return layout{matrix, scale, width, captionY + len(lines)*17 + 16, (width - len(matrix)*scale) / 2, 16, captionY, lines}, nil
}

// ValidDestination validates an exact QR destination without fetching it.
func ValidDestination(destination string) bool {
	if len(destination) == 0 || len(destination) > 1024 {
		return false
	}
	for _, c := range destination {
		if c < 33 || c > 126 {
			return false
		}
	}
	u, err := url.Parse(destination)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

func Render(destination, format string) ([]byte, error) {
	l, err := prepare(destination)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	switch format {
	case "png":
		img := image.NewRGBA(image.Rect(0, 0, l.width, l.height))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		for y, row := range l.matrix {
			for x, black := range row {
				if black {
					draw.Draw(img, image.Rect(l.left+x*l.scale, l.top+y*l.scale, l.left+(x+1)*l.scale, l.top+(y+1)*l.scale), image.Black, image.Point{}, draw.Src)
				}
			}
		}
		d := font.Drawer{Dst: img, Src: image.NewUniform(color.Black), Face: basicfont.Face7x13}
		for i, text := range l.lines {
			d.Dot = fixed.P(16, l.captionY+i*17)
			d.DrawString(text)
		}
		if err = png.Encode(&buffer, img); err != nil {
			return nil, fault.Unavailable
		}
	case "svg":
		fmt.Fprintf(&buffer, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img"><title>QR code</title><rect width="%d" height="%d" fill="white"/>`, l.width, l.height, l.width, l.height, l.width, l.height)
		for y, row := range l.matrix {
			for x, black := range row {
				if black {
					fmt.Fprintf(&buffer, `<rect x="%d" y="%d" width="%d" height="%d" fill="black"/>`, l.left+x*l.scale, l.top+y*l.scale, l.scale, l.scale)
				}
			}
		}
		for i, text := range l.lines {
			fmt.Fprintf(&buffer, `<text x="16" y="%d" font-family="monospace" font-size="13" textLength="%d" lengthAdjust="spacingAndGlyphs" fill="black">`, l.captionY+i*17, len(text)*7)
			_ = xml.EscapeText(&buffer, []byte(text))
			buffer.WriteString("</text>")
		}
		buffer.WriteString("</svg>")
	default:
		return nil, fault.Invalid
	}
	return buffer.Bytes(), nil
}
