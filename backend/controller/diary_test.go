package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"onyx/domain"
	"onyx/service/diary"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	diaryPath     = "/api/v1/diary"
	attachmentKey = "f47ac10b-58cc-4372-a567-0e02b2c3d479"
)

func newTestApp() (*fiber.App, *DiaryServiceMock) {
	mock := &DiaryServiceMock{}
	return CreateApp(NewDiaryHandler(mock)), mock
}

// Lanza la petición y devuelve la respuesta junto con su body ya leído
func send(t *testing.T, app *fiber.App, req *http.Request) (*http.Response, string) {
	t.Helper()
	res, err := app.Test(req, -1) // Sin timeout
	require.NoError(t, err)
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res, string(body)
}

// Crea una petición multipart con los campos y un fichero en "files" por cada contenido
func multipartRequest(t *testing.T, method string, path string, fields url.Values, files ...string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)

	for name, values := range fields {
		for _, value := range values {
			require.NoError(t, w.WriteField(name, value))
		}
	}
	for i, content := range files {
		part, err := w.CreateFormFile("files", fmt.Sprintf("foto%d.jpg", i))
		require.NoError(t, err)
		_, err = io.WriteString(part, content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())

	req := httptest.NewRequest(method, path, &body)
	req.Header.Set(fiber.HeaderContentType, w.FormDataContentType())
	return req
}

// Crea una petición con un formulario que no es multipart
func urlEncodedRequest(method string, path string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader("text=hola"))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationForm)
	return req
}

func readContents(t *testing.T, srcs []io.ReadSeeker) []string {
	t.Helper()
	var contents []string
	for _, src := range srcs {
		content, err := io.ReadAll(src)
		assert.NoError(t, err)
		contents = append(contents, string(content))
	}
	return contents
}

// Comprueba que hay exactamente una llamada y la devuelve
func onlyCall[T any](t *testing.T, calls []T) T {
	t.Helper()
	require.Len(t, calls, 1, "número de llamadas")
	return calls[0]
}

func TestInsert(t *testing.T) {
	date := domain.Date{Day: 5, Month: 3, Year: 2024}

	tests := []struct {
		name     string
		fields   url.Values
		files    []string
		wantDate domain.Date
		wantText string
	}{
		{
			name:     "con fecha, texto y ficheros",
			fields:   url.Values{"date": {"2024-03-05"}, "text": {"hola"}},
			files:    []string{"foto 1", "foto 2"},
			wantDate: date,
			wantText: "hola",
		},
		{
			name:     "sin fecha pasa la fecha vacía",
			fields:   url.Values{"text": {"hola"}},
			wantText: "hola",
		},
		{
			name:     "sin texto pasa el texto vacío",
			fields:   url.Values{"date": {"2024-03-05"}},
			files:    []string{"foto 1"},
			wantDate: date,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, svc := newTestApp()
			var contents []string
			svc.InsertFunc = func(ctx context.Context, date domain.Date, text string, srcs []io.ReadSeeker) (int, error) {
				contents = readContents(t, srcs)
				return 7, nil
			}

			res, body := send(t, app, multipartRequest(t, http.MethodPost, diaryPath, tt.fields, tt.files...))
			assert.Equal(t, http.StatusCreated, res.StatusCode)
			assert.JSONEq(t, `{"created_id": 7}`, body)

			call := onlyCall(t, svc.InsertCalls())
			assert.Equal(t, tt.wantDate, call.Date)
			assert.Equal(t, tt.wantText, call.Text)
			assert.Equal(t, tt.files, contents)
		})
	}
}

func TestGetByDate(t *testing.T) {
	date := domain.Date{Day: 5, Month: 3, Year: 2024}

	tests := []struct {
		name           string
		query          string
		wantIgnoreYear bool
	}{
		{name: "sin ignore_year lo pasa como false", query: "?date=2024-03-05"},
		{name: "con ignore_year lo pasa como true", query: "?date=2024-03-05&ignore_year=true", wantIgnoreYear: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, svc := newTestApp()
			svc.GetByDateFunc = func(ctx context.Context, date domain.Date, ignoreYear bool) ([]diary.Entry, error) {
				return []diary.Entry{{ID: 1, Date: &date, Text: "hola", Keys: []string{"a"}}}, nil
			}

			res, body := send(t, app, httptest.NewRequest(http.MethodGet, diaryPath+tt.query, nil))
			assert.Equal(t, http.StatusOK, res.StatusCode)
			assert.JSONEq(t, `{"entries": [{"id": 1, "date": "2024-03-05", "text": "hola", "keys": ["a"]}]}`, body)

			call := onlyCall(t, svc.GetByDateCalls())
			assert.Equal(t, date, call.Date)
			assert.Equal(t, tt.wantIgnoreYear, call.IgnoreYear)
		})
	}
}

func TestSearch(t *testing.T) {
	app, svc := newTestApp()
	svc.SearchFunc = func(ctx context.Context, text string, limit, offset int) ([]diary.Entry, bool, error) {
		return []diary.Entry{{ID: 1, Text: "un café", Keys: []string{"a"}}}, true, nil
	}

	query := url.Values{"text": {"un café"}, "limit": {"10"}, "offset": {"5"}}
	res, body := send(t, app, httptest.NewRequest(http.MethodGet, diaryPath+"/search?"+query.Encode(), nil))
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.JSONEq(t, `{"entries": [{"id": 1, "date": null, "text": "un café", "keys": ["a"]}], "has_more": true}`, body)

	call := onlyCall(t, svc.SearchCalls())
	assert.Equal(t, "un café", call.Text)
	assert.Equal(t, 10, call.Limit)
	assert.Equal(t, 5, call.Offset)
}

func TestDelete(t *testing.T) {
	app, svc := newTestApp()
	svc.DeleteFunc = func(ctx context.Context, id int) error { return nil }

	res, body := send(t, app, httptest.NewRequest(http.MethodDelete, diaryPath+"/7", nil))
	assert.Equal(t, http.StatusNoContent, res.StatusCode)
	assert.Empty(t, body)
	assert.Equal(t, 7, onlyCall(t, svc.DeleteCalls()).ID)
}

func TestUpdateEntry(t *testing.T) {
	tests := []struct {
		name     string
		fields   url.Values
		wantDate *domain.Date
		wantText string
	}{
		{
			name:     "con fecha y texto",
			fields:   url.Values{"date": {"2024-03-05"}, "text": {"hola"}},
			wantDate: &domain.Date{Day: 5, Month: 3, Year: 2024},
			wantText: "hola",
		},
		{
			name:     "sin fecha pasa nil",
			fields:   url.Values{"text": {"hola"}},
			wantText: "hola",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, svc := newTestApp()
			svc.UpdateEntryFunc = func(ctx context.Context, id int, date *domain.Date, text string) error {
				return nil
			}

			res, body := send(t, app, multipartRequest(t, http.MethodPut, diaryPath+"/7", tt.fields))
			assert.Equal(t, http.StatusNoContent, res.StatusCode)
			assert.Empty(t, body)

			call := onlyCall(t, svc.UpdateEntryCalls())
			assert.Equal(t, 7, call.ID)
			assert.Equal(t, tt.wantDate, call.Date)
			assert.Equal(t, tt.wantText, call.Text)
		})
	}
}

func TestModifyAttachments(t *testing.T) {
	tests := []struct {
		name       string
		files      []string
		removeKeys []string
	}{
		{name: "añade y quita adjuntos", files: []string{"foto 1", "foto 2"}, removeKeys: []string{"a", "b"}},
		{name: "solo añade adjuntos", files: []string{"foto 1"}},
		{name: "solo quita adjuntos", removeKeys: []string{"a"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, svc := newTestApp()
			var contents []string
			svc.ModifyAttachmentsFunc = func(ctx context.Context, id int, srcs []io.ReadSeeker, removeKeys []string) error {
				contents = readContents(t, srcs)
				return nil
			}

			fields := url.Values{"remove_keys": tt.removeKeys}
			res, body := send(t, app, multipartRequest(t, http.MethodPatch, diaryPath+"/7/attachments", fields, tt.files...))
			assert.Equal(t, http.StatusNoContent, res.StatusCode)
			assert.Empty(t, body)

			call := onlyCall(t, svc.ModifyAttachmentsCalls())
			assert.Equal(t, 7, call.ID)
			assert.Equal(t, tt.removeKeys, call.RemoveKeys)
			assert.Equal(t, tt.files, contents)
		})
	}
}

func TestAllAttachments(t *testing.T) {
	app, svc := newTestApp()
	svc.AllAttachmentsFunc = func(ctx context.Context, limit, offset int) ([]string, bool, error) {
		return []string{"a", "b"}, true, nil
	}

	res, body := send(t, app, httptest.NewRequest(http.MethodGet, diaryPath+"/attachments?limit=10&offset=5", nil))
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.JSONEq(t, `{"keys": ["a", "b"], "has_more": true}`, body)

	call := onlyCall(t, svc.AllAttachmentsCalls())
	assert.Equal(t, 10, call.Limit)
	assert.Equal(t, 5, call.Offset)
}

func TestGetAtemporal(t *testing.T) {
	app, svc := newTestApp()
	svc.GetAtemporalFunc = func(ctx context.Context, limit, offset int) ([]diary.Entry, bool, error) {
		return []diary.Entry{{ID: 1, Text: "hola", Keys: []string{"a"}}}, true, nil
	}

	res, body := send(t, app, httptest.NewRequest(http.MethodGet, diaryPath+"/atemporal?limit=10&offset=5", nil))
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.JSONEq(t, `{"entries": [{"id": 1, "date": null, "text": "hola", "keys": ["a"]}], "has_more": true}`, body)

	call := onlyCall(t, svc.GetAtemporalCalls())
	assert.Equal(t, 10, call.Limit)
	assert.Equal(t, 5, call.Offset)
}

func TestGetById(t *testing.T) {
	app, svc := newTestApp()
	svc.GetByIdFunc = func(ctx context.Context, id int) (diary.Entry, error) {
		date := domain.Date{Day: 5, Month: 3, Year: 2024}
		return diary.Entry{ID: 7, Date: &date, Text: "hola", Keys: []string{"a"}}, nil
	}

	res, body := send(t, app, httptest.NewRequest(http.MethodGet, diaryPath+"/7", nil))
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.JSONEq(t, `{"entry": {"id": 7, "date": "2024-03-05", "text": "hola", "keys": ["a"]}}`, body)
	assert.Equal(t, 7, onlyCall(t, svc.GetByIdCalls()).ID)
}

// Adjunto que registra si se ha cerrado y puede fallar al hacer Seek
type fakeFile struct {
	io.ReadSeeker
	seekErr error
	closed  bool
}

func (f *fakeFile) Seek(offset int64, whence int) (int64, error) {
	if f.seekErr != nil {
		return 0, f.seekErr
	}
	return f.ReadSeeker.Seek(offset, whence)
}

func (f *fakeFile) Close() error {
	f.closed = true
	return nil
}

func TestGetAttachment(t *testing.T) {
	path := diaryPath + "/attachments/" + attachmentKey + "/thumbnail"

	t.Run("envía el fichero completo como JPEG cacheable y lo cierra", func(t *testing.T) {
		app, svc := newTestApp()
		file := &fakeFile{ReadSeeker: strings.NewReader("foto")}
		svc.GetAttachmentFunc = func(key, size string) (io.ReadSeekCloser, error) {
			return file, nil
		}

		res, body := send(t, app, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, res.StatusCode)
		assert.Equal(t, "foto", body)
		assert.Equal(t, int64(len("foto")), res.ContentLength)
		assert.Equal(t, "image/jpeg", res.Header.Get(fiber.HeaderContentType))
		assert.Equal(t, "public, max-age=31536000, immutable", res.Header.Get(fiber.HeaderCacheControl))
		assert.True(t, file.closed, "el fichero debe cerrarse")

		call := onlyCall(t, svc.GetAttachmentCalls())
		assert.Equal(t, attachmentKey, call.Key)
		assert.Equal(t, "thumbnail", call.Size)
	})

	t.Run("si falla el Seek devuelve 500 sin cachear y cierra el fichero", func(t *testing.T) {
		app, svc := newTestApp()
		file := &fakeFile{seekErr: errors.New("fallo de disco")}
		svc.GetAttachmentFunc = func(key, size string) (io.ReadSeekCloser, error) {
			return file, nil
		}

		res, body := send(t, app, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusInternalServerError, res.StatusCode)
		assert.JSONEq(t, `{"error": "Error interno"}`, body)
		assert.Empty(t, res.Header.Get(fiber.HeaderCacheControl))
		assert.True(t, file.closed, "el fichero debe cerrarse")
	})
}

func TestInvalidRequests(t *testing.T) {
	badDate := url.Values{"date": {"05/03/2024"}, "text": {"hola"}}
	text := url.Values{"text": {"hola"}}

	tests := []struct {
		name string
		req  *http.Request
	}{
		{"Insert con fecha inválida", multipartRequest(t, http.MethodPost, diaryPath, badDate)},
		{"Insert sin multipart", urlEncodedRequest(http.MethodPost, diaryPath)},
		{"GetByDate con fecha inválida", httptest.NewRequest(http.MethodGet, diaryPath+"?date=05/03/2024", nil)},
		{"Search con limit no numérico", httptest.NewRequest(http.MethodGet, diaryPath+"/search?limit=abc", nil)},
		{"Delete con id no numérico", httptest.NewRequest(http.MethodDelete, diaryPath+"/abc", nil)},
		{"UpdateEntry con id no numérico", multipartRequest(t, http.MethodPut, diaryPath+"/abc", text)},
		{"UpdateEntry con fecha inválida", multipartRequest(t, http.MethodPut, diaryPath+"/7", badDate)},
		{"ModifyAttachments con id no numérico", multipartRequest(t, http.MethodPatch, diaryPath+"/abc/attachments", nil, "foto")},
		{"ModifyAttachments sin body", httptest.NewRequest(http.MethodPatch, diaryPath+"/7/attachments", nil)},
		{"ModifyAttachments sin multipart", urlEncodedRequest(http.MethodPatch, diaryPath+"/7/attachments")},
		{"AllAttachments con limit no numérico", httptest.NewRequest(http.MethodGet, diaryPath+"/attachments?limit=abc", nil)},
		{"GetAtemporal con offset no numérico", httptest.NewRequest(http.MethodGet, diaryPath+"/atemporal?offset=abc", nil)},
		{"GetById con id no numérico", httptest.NewRequest(http.MethodGet, diaryPath+"/abc", nil)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, _ := newTestApp()

			res, body := send(t, app, tt.req)
			assert.Equal(t, http.StatusBadRequest, res.StatusCode)
			assert.JSONEq(t, `{"error": "Datos de entrada inválidos"}`, body)
		})
	}
}

func TestServiceErrors(t *testing.T) {
	svcErr := domain.ErrNotFound
	svc := &DiaryServiceMock{
		InsertFunc: func(ctx context.Context, date domain.Date, text string, srcs []io.ReadSeeker) (int, error) {
			return -1, svcErr
		},
		GetByDateFunc: func(ctx context.Context, date domain.Date, ignoreYear bool) ([]diary.Entry, error) {
			return nil, svcErr
		},
		SearchFunc: func(ctx context.Context, text string, limit, offset int) ([]diary.Entry, bool, error) {
			return nil, false, svcErr
		},
		DeleteFunc: func(ctx context.Context, id int) error {
			return svcErr
		},
		UpdateEntryFunc: func(ctx context.Context, id int, date *domain.Date, text string) error {
			return svcErr
		},
		ModifyAttachmentsFunc: func(ctx context.Context, id int, srcs []io.ReadSeeker, removeKeys []string) error {
			return svcErr
		},
		AllAttachmentsFunc: func(ctx context.Context, limit, offset int) ([]string, bool, error) {
			return nil, false, svcErr
		},
		GetAtemporalFunc: func(ctx context.Context, limit, offset int) ([]diary.Entry, bool, error) {
			return nil, false, svcErr
		},
		GetByIdFunc: func(ctx context.Context, id int) (diary.Entry, error) {
			return diary.Entry{}, svcErr
		},
		GetAttachmentFunc: func(key, size string) (io.ReadSeekCloser, error) {
			return nil, svcErr
		},
	}
	text := url.Values{"text": {"hola"}}

	tests := []struct {
		name string
		req  *http.Request
	}{
		{"Insert", multipartRequest(t, http.MethodPost, diaryPath, text)},
		{"GetByDate", httptest.NewRequest(http.MethodGet, diaryPath+"?date=2024-03-05", nil)},
		{"Search", httptest.NewRequest(http.MethodGet, diaryPath+"/search?limit=10", nil)},
		{"Delete", httptest.NewRequest(http.MethodDelete, diaryPath+"/7", nil)},
		{"UpdateEntry", multipartRequest(t, http.MethodPut, diaryPath+"/7", text)},
		{"ModifyAttachments", multipartRequest(t, http.MethodPatch, diaryPath+"/7/attachments", nil, "foto")},
		{"AllAttachments", httptest.NewRequest(http.MethodGet, diaryPath+"/attachments?limit=10", nil)},
		{"GetAtemporal", httptest.NewRequest(http.MethodGet, diaryPath+"/atemporal?limit=10", nil)},
		{"GetById", httptest.NewRequest(http.MethodGet, diaryPath+"/7", nil)},
		{"GetAttachment", httptest.NewRequest(http.MethodGet, diaryPath+"/attachments/"+attachmentKey+"/full", nil)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, body := send(t, CreateApp(NewDiaryHandler(svc)), tt.req)
			assert.Equal(t, http.StatusNotFound, res.StatusCode)
			assert.JSONEq(t, `{"error": "Archivo no encontrado"}`, body)
		})
	}
}

func TestHandleError(t *testing.T) {
	wrap := func(kind error, cause error) error {
		return fmt.Errorf("%w: %w", kind, cause)
	}
	cause := errors.New("detalle interno")

	tests := []struct {
		name     string
		err      error
		wantCode int
		wantMsg  string
	}{
		{"entrada inválida", wrap(domain.ErrInvalidInput, cause), http.StatusBadRequest, "Datos de entrada inválidos"},
		{"no encontrado", wrap(domain.ErrNotFound, cause), http.StatusNotFound, "Archivo no encontrado"},
		{"error de BD", wrap(domain.ErrDatabase, cause), http.StatusInternalServerError, "Error interno"},
		{"error de BD por timeout", wrap(domain.ErrDatabase, context.DeadlineExceeded), http.StatusGatewayTimeout, "La petición tardó demasiado"},
		{"error de file system", wrap(domain.ErrFileSystem, cause), http.StatusInternalServerError, "Error interno"},
		{"error desconocido", cause, http.StatusInternalServerError, "Error interno"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *fiber.Error
			require.ErrorAs(t, HandleError(tt.err), &got)
			assert.Equal(t, tt.wantCode, got.Code)
			assert.Equal(t, tt.wantMsg, got.Message)
		})
	}
}
