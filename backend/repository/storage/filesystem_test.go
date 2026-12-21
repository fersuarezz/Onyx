package storage

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"

	"onyx/domain"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	errRead = errors.New("fallo de lectura")
	errSeek = errors.New("fallo al rebobinar")
)

// Ningún sistema operativo admite un byte nulo en una ruta
const unusableRoot = "\x00"

type failingReader struct {
	io.ReadSeeker
}

func (failingReader) Read([]byte) (int, error) {
	return 0, errRead
}

type failingSeeker struct {
	io.ReadSeeker
}

func (failingSeeker) Seek(int64, int) (int64, error) {
	return 0, errSeek
}

func newTestStorage(t *testing.T) (*FileSystem, string) {
	t.Helper()
	root := t.TempDir()
	return NewFileSystem(root), root
}

func mustSave(t *testing.T, fs *FileSystem, imgs ...[]byte) []string {
	t.Helper()
	var srcs []io.ReadSeeker
	for _, img := range imgs {
		srcs = append(srcs, bytes.NewReader(img))
	}

	keys, err := fs.SaveAttachments(srcs)
	require.NoError(t, err)
	require.Len(t, keys, len(imgs))
	return keys
}

func mustRead(t *testing.T, fs *FileSystem, key, size string) []byte {
	t.Helper()
	f, err := fs.Open(key, size)
	require.NoError(t, err)
	defer f.Close()

	content, err := io.ReadAll(f)
	require.NoError(t, err)
	return content
}

// Comprueba que solo están las carpetas de keys y que no quedan temporales
func assertStored(t *testing.T, root string, keys ...string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)

	var stored []string
	for _, entry := range entries {
		if entry.Name() != tempDir {
			stored = append(stored, entry.Name())
		}
	}
	assert.ElementsMatch(t, keys, stored, "carpetas guardadas")

	temps, err := os.ReadDir(filepath.Join(root, tempDir))
	if !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err)
	}
	assert.Empty(t, temps, "carpetas temporales")
}

func TestSaveAttachments(t *testing.T) {
	t.Parallel()

	t.Run("guarda cada original y su miniatura en orden", func(t *testing.T) {
		t.Parallel()
		fs, root := newTestStorage(t)
		imgs := [][]byte{pngBytes(t, 640, 480), pngBytes(t, 100, 50)}
		wantThumbs := []image.Rectangle{image.Rect(0, 0, 320, 240), image.Rect(0, 0, 100, 50)}

		keys := mustSave(t, fs, imgs...)
		assertStored(t, root, keys...)

		for i, key := range keys {
			assert.NoError(t, uuid.Validate(key))
			assert.Equal(t, imgs[i], mustRead(t, fs, key, SizeFull))

			thumb, format, err := image.Decode(bytes.NewReader(mustRead(t, fs, key, SizeThumb)))
			require.NoError(t, err)
			assert.Equal(t, "jpeg", format)
			assert.Equal(t, wantThumbs[i], thumb.Bounds())
		}
	})

	t.Run("sin adjuntos no guarda nada", func(t *testing.T) {
		t.Parallel()
		fs, root := newTestStorage(t)

		keys, err := fs.SaveAttachments(nil)
		require.NoError(t, err)
		assert.Empty(t, keys)
		assertStored(t, root)
	})

	t.Run("crea la carpeta raíz si no existe", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "media")

		keys := mustSave(t, NewFileSystem(root), pngBytes(t, 10, 10))
		assertStored(t, root, keys...)
	})

	img := pngBytes(t, 10, 10)

	failures := []struct {
		name     string
		src      func() io.ReadSeeker
		wantErrs []error
	}{
		{
			name:     "no es una imagen",
			src:      func() io.ReadSeeker { return bytes.NewReader([]byte("hola")) },
			wantErrs: []error{domain.ErrInvalidInput},
		},
		{
			name:     "no se puede leer",
			src:      func() io.ReadSeeker { return failingReader{bytes.NewReader(img)} },
			wantErrs: []error{domain.ErrFileSystem, errRead},
		},
		{
			name:     "no se puede rebobinar",
			src:      func() io.ReadSeeker { return failingSeeker{bytes.NewReader(img)} },
			wantErrs: []error{domain.ErrFileSystem, errSeek},
		},
	}

	for _, tt := range failures {
		t.Run("si un adjunto "+tt.name+" deshace solo los de esta llamada", func(t *testing.T) {
			t.Parallel()
			fs, root := newTestStorage(t)
			previous := mustSave(t, fs, img)

			keys, err := fs.SaveAttachments([]io.ReadSeeker{bytes.NewReader(img), tt.src()})
			for _, wantErr := range tt.wantErrs {
				assert.ErrorIs(t, err, wantErr)
			}
			assert.Nil(t, keys)
			assertStored(t, root, previous...)
		})
	}

	t.Run("si no puede crear carpetas devuelve ErrFileSystem", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(t.TempDir(), "archivo")
		require.NoError(t, os.WriteFile(root, nil, 0o600))

		_, err := NewFileSystem(root).SaveAttachments([]io.ReadSeeker{bytes.NewReader(img)})
		assert.ErrorIs(t, err, domain.ErrFileSystem)
	})
}

func TestOpen(t *testing.T) {
	t.Parallel()

	fs, _ := newTestStorage(t)
	key := mustSave(t, fs, pngBytes(t, 10, 10))[0]

	tests := []struct {
		name    string
		key     string
		size    string
		wantErr error
	}{
		{name: "con un size desconocido devuelve ErrInvalidInput", key: key, size: "otro", wantErr: domain.ErrInvalidInput},
		{name: "con el size vacío devuelve ErrInvalidInput", key: key, size: "", wantErr: domain.ErrInvalidInput},
		{name: "si no existe devuelve ErrNotFound", key: uuid.NewString(), size: SizeFull, wantErr: domain.ErrNotFound},
		{name: "con una key no válida devuelve ErrInvalidInput", key: "../otra", size: SizeFull, wantErr: domain.ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f, err := fs.Open(tt.key, tt.size)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, f)
		})
	}

	t.Run("si falla el disco devuelve ErrFileSystem", func(t *testing.T) {
		t.Parallel()

		f, err := NewFileSystem(unusableRoot).Open(uuid.NewString(), SizeFull)
		assert.ErrorIs(t, err, domain.ErrFileSystem)
		assert.Nil(t, f)
	})
}

func TestDeleteAttachmentFolders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// Key que se intenta borrar antes que las existentes
		extra []string
	}{
		{name: "borra solo las keys indicadas"},
		{name: "si una key no existe borra el resto", extra: []string{uuid.NewString()}},
		{name: "si una key no es válida borra el resto", extra: []string{"no-es-un-uuid"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs, root := newTestStorage(t)
			img := pngBytes(t, 10, 10)
			keys := mustSave(t, fs, img, img, img)

			fs.DeleteAttachmentFolders(append(tt.extra, keys[0], keys[1]))
			assertStored(t, root, keys[2])
		})
	}
}

func TestDeleteAttachmentFolderInvalidKey(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"", ".", "..", tempDir, "../otra"} {
		t.Run(fmt.Sprintf("con la key %q devuelve ErrInvalidInput y no borra nada", key), func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			root := filepath.Join(parent, "media")
			fs := NewFileSystem(root)
			keys := mustSave(t, fs, pngBytes(t, 10, 10))

			// Fuera de la raíz, al alcance de ".." y "../otra"
			outside := filepath.Join(parent, "otra", "archivo")
			require.NoError(t, os.Mkdir(filepath.Dir(outside), 0o700))
			require.NoError(t, os.WriteFile(outside, nil, 0o600))

			err := fs.deleteAttachmentFolder(key)
			assert.ErrorIs(t, err, domain.ErrInvalidInput)
			assert.FileExists(t, outside)
			assert.DirExists(t, filepath.Join(root, tempDir))
			assertStored(t, root, keys...)
		})
	}
}
