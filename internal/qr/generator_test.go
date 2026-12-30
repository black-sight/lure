package qr

import (
	"bytes"
	"encoding/xml"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestPNGAndSVGDecodeToExactDestination(t *testing.T) {
	for _, destination := range []string{"http://127.0.0.1:3492/example", "https://example.invalid/path?one=1&two=%E2%9C%93#section", "https://example.invalid/" + strings.Repeat("a", 1000)} {
		for _, format := range []string{"png", "svg"} {
			data, err := Render(destination, format)
			if err != nil {
				t.Fatal(err)
			}
			var img image.Image
			if format == "png" {
				img, err = png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var doc struct {
					Width  int `xml:"width,attr"`
					Height int `xml:"height,attr"`
					Rects  []struct {
						X    int    `xml:"x,attr"`
						Y    int    `xml:"y,attr"`
						W    int    `xml:"width,attr"`
						H    int    `xml:"height,attr"`
						Fill string `xml:"fill,attr"`
					} `xml:"rect"`
					Text []string `xml:"text"`
				}
				if err = xml.Unmarshal(data, &doc); err != nil {
					t.Fatal(err)
				}
				if strings.Join(doc.Text[1:], "") != destination {
					t.Fatal("readable destination missing")
				}
				raster := image.NewRGBA(image.Rect(0, 0, doc.Width, doc.Height))
				for _, rect := range doc.Rects {
					fill := image.White
					if rect.Fill == "black" {
						fill = image.Black
					}
					draw.Draw(raster, image.Rect(rect.X, rect.Y, rect.X+rect.W, rect.Y+rect.H), fill, image.Point{}, draw.Src)
				}
				img = raster
			}
			bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
			if err != nil {
				t.Fatal(err)
			}
			code, err := qrcode.NewQRCodeReader().Decode(bitmap, nil)
			if err != nil || code.GetText() != destination {
				t.Fatalf("%s failed independent QR decoding: %v", format, err)
			}

		}
	}
}

func TestInvalidDestinationAndFormat(t *testing.T) {
	for _, destination := range []string{"", "javascript:alert(1)", "file:///tmp/code", "https://user:pass@example.invalid", "https://:443", "https://example.invalid:", "https://example.invalid:70000", "https://example.invalid/a b", "https://example.invalid/\nprivate", "https://example.invalid/é", strings.Repeat("x", 1025)} {
		if _, err := Render(destination, "png"); err == nil {
			t.Fatal("invalid destination accepted")
		}
	}
	if _, err := Render("https://example.invalid", "html"); err == nil {
		t.Fatal("unsupported output format accepted")
	}
}
