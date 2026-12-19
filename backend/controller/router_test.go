package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

type fakeModule struct{}

func (fakeModule) RegisterRoutes(r fiber.Router) {
	r.Get("/error", func(c *fiber.Ctx) error { return errors.New("detalle interno") })
	r.Get("/panic", func(c *fiber.Ctx) error { panic("detalle interno") })
}

func TestCreateApp(t *testing.T) {
	t.Run("health devuelve 200", func(t *testing.T) {
		res, _ := send(t, CreateApp(), httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusOK, res.StatusCode)
	})

	t.Run("una ruta desconocida devuelve 404 en JSON", func(t *testing.T) {
		res, body := send(t, CreateApp(), httptest.NewRequest(http.MethodGet, "/null", nil))
		assert.Equal(t, http.StatusNotFound, res.StatusCode)
		assert.JSONEq(t, `{"error": "Cannot GET /null"}`, body)
	})

	for _, path := range []string{"/error", "/panic"} {
		t.Run(path+" devuelve 500 sin filtrar el detalle", func(t *testing.T) {
			res, body := send(t, CreateApp(fakeModule{}), httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil))
			assert.Equal(t, http.StatusInternalServerError, res.StatusCode)
			assert.JSONEq(t, `{"error": "Error interno"}`, body)
		})
	}
}
