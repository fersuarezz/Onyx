package storage

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"testing"

	"onyx/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var red = color.RGBA{R: 255, A: 255}

func solidImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(red), image.Point{}, draw.Src)
	return img
}

// Devuelve los bytes de un PNG válido
func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, solidImage(w, h)))
	return buf.Bytes()
}

// Devuelve solo la cabecera de un GIF, que basta para declarar sus medidas
func gifHeader(w, h uint16) []byte {
	header := []byte("GIF89a")
	header = binary.LittleEndian.AppendUint16(header, w)
	header = binary.LittleEndian.AppendUint16(header, h)
	return append(header, 0, 0, 0)
}

func TestFitWithin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		w, h         int
		wantW, wantH int
	}{
		{name: "si ya cabe no la cambia", w: 100, h: 50, wantW: 100, wantH: 50},
		{name: "si mide justo el máximo no la cambia", w: 320, h: 320, wantW: 320, wantH: 320},
		{name: "horizontal limita el ancho", w: 640, h: 480, wantW: 320, wantH: 240},
		{name: "vertical limita el alto", w: 480, h: 640, wantW: 240, wantH: 320},
		{name: "cuadrada limita ambos lados", w: 1000, h: 1000, wantW: 320, wantH: 320},
		{name: "si solo sobra el ancho también reduce", w: 640, h: 100, wantW: 320, wantH: 50},
		{name: "si solo sobra el alto también reduce", w: 100, h: 640, wantW: 50, wantH: 320},
		{name: "muy ancha conserva al menos 1 px de alto", w: 10000, h: 1, wantW: 320, wantH: 1},
		{name: "muy alta conserva al menos 1 px de ancho", w: 1, h: 10000, wantW: 1, wantH: 320},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w, h := fitWithin(tt.w, tt.h, 320)
			assert.Equal(t, tt.wantW, w, "ancho")
			assert.Equal(t, tt.wantH, h, "alto")
		})
	}
}

func TestThumbnail(t *testing.T) {
	t.Parallel()

	formats := []struct {
		name   string
		encode func(w io.Writer, img image.Image) error
	}{
		{name: "png", encode: png.Encode},
		{name: "jpeg", encode: func(w io.Writer, img image.Image) error { return jpeg.Encode(w, img, nil) }},
		{name: "gif", encode: func(w io.Writer, img image.Image) error { return gif.Encode(w, img, nil) }},
	}

	for _, tt := range formats {
		t.Run("convierte a un JPEG reducido desde "+tt.name, func(t *testing.T) {
			t.Parallel()
			var src bytes.Buffer
			require.NoError(t, tt.encode(&src, solidImage(640, 480)))

			th, err := Thumbnail(bytes.NewReader(src.Bytes()))
			require.NoError(t, err)

			img, format, err := image.Decode(th)
			require.NoError(t, err)
			assert.Equal(t, "jpeg", format)
			assert.Equal(t, image.Rect(0, 0, 320, 240), img.Bounds())

			// JPEG tiene pérdidas, así que el color solo es aproximado
			got := color.RGBAModel.Convert(img.At(160, 120)).(color.RGBA)
			assert.InDelta(t, red.R, got.R, 10, "rojo")
			assert.InDelta(t, red.G, got.G, 10, "verde")
			assert.InDelta(t, red.B, got.B, 10, "azul")
		})
	}

	valid := pngBytes(t, 640, 480)

	invalid := []struct {
		name    string
		src     []byte
		wantMsg string
	}{
		{name: "vacía", src: nil, wantMsg: "no es una imagen válida"},
		{name: "que no es una imagen", src: []byte("hola"), wantMsg: "no es una imagen válida"},
		{name: "truncada", src: valid[:len(valid)/2], wantMsg: "no se pudo decodificar"},
		{name: "con demasiados píxeles", src: gifHeader(10000, 5001), wantMsg: "demasiado grande"},
		{name: "con el máximo de píxeles pero sin datos", src: gifHeader(10000, 5000), wantMsg: "no se pudo decodificar"},
	}

	for _, tt := range invalid {
		t.Run("con una entrada "+tt.name+" devuelve ErrInvalidInput", func(t *testing.T) {
			t.Parallel()

			_, err := Thumbnail(bytes.NewReader(tt.src))
			assert.ErrorIs(t, err, domain.ErrInvalidInput)
			assert.ErrorContains(t, err, tt.wantMsg)
		})
	}

	t.Run("si no puede rebobinar devuelve ErrFileSystem", func(t *testing.T) {
		t.Parallel()

		_, err := Thumbnail(failingSeeker{bytes.NewReader(valid)})
		assert.ErrorIs(t, err, domain.ErrFileSystem)
		assert.ErrorIs(t, err, errSeek)
	})
}

func TestThumbnailAppliesExifOrientation(t *testing.T) {
	t.Parallel()
	// Negra, con el cuarto superior izquierdo en rojo
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	draw.Draw(img, image.Rect(0, 0, 320, 240), image.NewUniform(red), image.Point{}, draw.Src)
	var src bytes.Buffer
	require.NoError(t, jpeg.Encode(&src, img, nil))

	for tiff, want := range map[string]image.Point{ // Dónde debe acabar el centro del cuarto rojo
		"MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06": image.Pt(180, 80),
		"II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x03\x00": image.Pt(240, 180),
		"II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x08\x00": image.Pt(60, 240),
	} {
		exif := "\xff\xe1\x00\x22Exif\x00\x00" + tiff + "\x00\x00\x00\x00\x00\x00"
		th, err := Thumbnail(bytes.NewReader([]byte(src.String()[:2] + exif + src.String()[2:])))
		require.NoError(t, err)
		got, err := jpeg.Decode(th)
		require.NoError(t, err)
		assert.InDelta(t, red.R, color.RGBAModel.Convert(got.At(want.X, want.Y)).(color.RGBA).R, 10, "%q", tiff)
	}
}
