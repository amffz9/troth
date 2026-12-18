// Command windows-icon packages the knot artwork as a Windows ICO.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: windows-icon source.png target.ico")
	}
	sourceFile, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	source, err := png.Decode(sourceFile)
	_ = sourceFile.Close()
	if err != nil {
		log.Fatal(err)
	}
	if source.Bounds().Dx() != source.Bounds().Dy() {
		log.Fatal("icon artwork must be square")
	}
	data, err := encodeICO(source)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[2], data, 0o644); err != nil {
		log.Fatal(err)
	}
}

func encodeICO(source image.Image) ([]byte, error) {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	const headerSize = 6
	const entrySize = 16
	header := make([]byte, headerSize+len(sizes)*entrySize)
	binary.LittleEndian.PutUint16(header[2:], 1) // icon file
	binary.LittleEndian.PutUint16(header[4:], uint16(len(sizes)))
	var images bytes.Buffer
	for i, size := range sizes {
		offset := images.Len()
		if err := png.Encode(&images, resize(source, size)); err != nil {
			return nil, err
		}
		entry := header[headerSize+i*entrySize:]
		entry[0], entry[1] = byte(size), byte(size) // 0 encodes 256
		binary.LittleEndian.PutUint16(entry[4:], 1) // color planes
		binary.LittleEndian.PutUint16(entry[6:], 32)
		binary.LittleEndian.PutUint32(entry[8:], uint32(images.Len()-offset))
		binary.LittleEndian.PutUint32(entry[12:], uint32(len(header)+offset))
	}
	return append(header, images.Bytes()...), nil
}

// Average a regular grid over each pixel footprint. RGBA returns premultiplied
// colors, so the transparent pixels do not darken the edges of the knot.
func resize(source image.Image, size int) *image.RGBA {
	const samples = 8
	const fullSample = 2 * samples
	const colorScale = 257 * samples * samples
	bounds := source.Bounds()
	target := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			var red, green, blue, alpha uint32
			for dy := range samples {
				sy := bounds.Min.Y + (y*fullSample+2*dy+1)*bounds.Dy()/(size*fullSample)
				for dx := range samples {
					sx := bounds.Min.X + (x*fullSample+2*dx+1)*bounds.Dx()/(size*fullSample)
					r, g, b, a := source.At(sx, sy).RGBA()
					red, green, blue, alpha = red+r, green+g, blue+b, alpha+a
				}
			}
			target.SetRGBA(x, y, color.RGBA{
				R: uint8((red + colorScale/2) / colorScale),
				G: uint8((green + colorScale/2) / colorScale),
				B: uint8((blue + colorScale/2) / colorScale),
				A: uint8((alpha + colorScale/2) / colorScale),
			})
		}
	}
	return target
}
