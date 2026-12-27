package storage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"onyx/domain"

	_ "image/gif"
	_ "image/png"

	xdraw "golang.org/x/image/draw"
)

const (
	thumbMaxDim    = 320
	thumbQuality   = 75
	thumbMaxPixels = 50_000_000
)

// lee la imagen de src y devuelve un io.Reader con su miniatura en
// JPEG, con el lado mayor reducido a thumbMaxDim y la proporción conservada.
func Thumbnail(src io.ReadSeeker) (io.Reader, error) {
	cfg, _, err := image.DecodeConfig(src)
	if err != nil {
		return nil, fmt.Errorf("%w: no es una imagen válida", domain.ErrInvalidInput)
	}

	if cfg.Width*cfg.Height > thumbMaxPixels {
		return nil, fmt.Errorf("%w: imagen demasiado grande (%dx%d)", domain.ErrInvalidInput, cfg.Width, cfg.Height)
	}

	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("%w: rebobinar origen: %w", domain.ErrFileSystem, err)
	}

	img, _, err := image.Decode(src)
	if err != nil {
		return nil, fmt.Errorf("%w: no se pudo decodificar la imagen", domain.ErrInvalidInput)
	}

	bounds := img.Bounds()
	w, h := fitWithin(bounds.Dx(), bounds.Dy(), thumbMaxDim)

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, bounds, xdraw.Src, nil)

	// Decode ignora la orientación EXIF y Encode no la conserva: hay que girar la miniatura
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("%w: rebobinar origen: %w", domain.ErrFileSystem, err)
	}
	for range quarterTurns(src) {
		dst = rotate90(dst)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: thumbQuality}); err != nil {
		return nil, fmt.Errorf("%w: codificar thumbnail: %w", domain.ErrFileSystem, err)
	}

	return &buf, nil
}

// ajusta w y h para que el lado mayor sea max, conservando la
// proporción. Devuelve las medidas originales si ya caben.
func fitWithin(w, h, max_ int) (int, int) {
	if w <= max_ && h <= max_ {
		return w, h
	}

	if w > h {
		return max_, max(h*max_/w, 1)
	}

	return max(w*max_/h, 1), max_
}

// giros de 90° en sentido horario que pide la orientación EXIF de un JPEG.
// Las orientaciones con reflejo, que las cámaras no suelen usar, se ignoran.
func quarterTurns(src io.Reader) int {
	head, _ := io.ReadAll(io.LimitReader(src, 64<<10))
	_, tiff, _ := bytes.Cut(head, []byte("Exif\x00\x00"))
	if len(tiff) < 8 {
		return 0
	}

	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}

	// Un contador de 2 bytes y etiquetas de 12, con el id al principio y el valor en el byte 8
	ifd := tiff[min(int64(order.Uint32(tiff[4:])), int64(len(tiff)-2)):]
	count, tags := order.Uint16(ifd), ifd[2:]
	for ; count > 0 && len(tags) >= 12; count, tags = count-1, tags[12:] {
		if order.Uint16(tags) == 0x0112 { // Orientación
			return map[uint16]int{6: 1, 3: 2, 8: 3}[order.Uint16(tags[8:])]
		}
	}
	return 0
}

func rotate90(img *image.RGBA) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := range h {
		for x := range w {
			dst.SetRGBA(h-1-y, x, img.RGBAAt(x, y))
		}
	}
	return dst
}
