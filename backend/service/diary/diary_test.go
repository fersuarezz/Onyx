package diary

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"onyx/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestService() (*Service, *RepositoryMock, *StorageMock) {
	repo := &RepositoryMock{}
	storage := &StorageMock{}
	return NewService(repo, storage), repo, storage
}

// Comprueba que hay exactamente una llamada y la devuelve
func onlyCall[T any](t *testing.T, calls []T) T {
	t.Helper()
	require.Len(t, calls, 1, "número de llamadas")
	return calls[0]
}

// Devuelve las keys de cada llamada a DeleteAttachmentFolders, nil si no hay ninguna
func deletedFolders(storage *StorageMock) [][]string {
	var deleted [][]string
	for _, call := range storage.DeleteAttachmentFoldersCalls() {
		deleted = append(deleted, call.Keys)
	}
	return deleted
}

type repoFailure struct {
	name    string
	repoErr error
	wantErr error
}

// Fallos comunes a las operaciones sobre una entrada por ID
func repoFailures() []repoFailure {
	return []repoFailure{
		{
			name:    "si no existe devuelve ErrNotFound",
			repoErr: domain.ErrNotFound,
			wantErr: domain.ErrNotFound,
		},
		{
			name:    "si falla la BD devuelve ErrDatabase",
			repoErr: errors.New("fallo de conexión"),
			wantErr: domain.ErrDatabase,
		},
	}
}

func TestInsert(t *testing.T) {
	date := domain.Date{Day: 5, Month: 3, Year: 2024}
	srcs := []io.ReadSeeker{strings.NewReader("foto 1"), strings.NewReader("foto 2")}
	keys := []string{"a", "b"}

	valid := []struct {
		name     string
		date     domain.Date
		text     string
		srcs     []io.ReadSeeker
		keys     []string
		wantDate *domain.Date
	}{
		{name: "con fecha guarda la fecha y las keys del storage", date: date, text: "hola", srcs: srcs, keys: keys, wantDate: &date},
		{name: "con fecha vacía guarda una entrada atemporal", text: "hola", srcs: srcs, keys: keys},
		{name: "sin texto pero con adjuntos guarda la entrada", date: date, srcs: srcs, keys: keys, wantDate: &date},
		{name: "con texto y sin adjuntos guarda la entrada", date: date, text: "hola", wantDate: &date},
	}

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, storage := newTestService()
			storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
				return tt.keys, nil
			}
			repo.InsertFunc = func(ctx context.Context, entry Entry) (int, error) {
				return 7, nil
			}

			id, err := svc.Insert(t.Context(), tt.date, tt.text, tt.srcs)
			require.NoError(t, err)
			assert.Equal(t, 7, id)

			assert.Equal(t, tt.srcs, onlyCall(t, storage.SaveAttachmentsCalls()).Srcs)
			want := Entry{Date: tt.wantDate, Text: tt.text, Keys: tt.keys}
			assert.Equal(t, want, onlyCall(t, repo.InsertCalls()).Entry)
		})
	}

	t.Run("sin texto ni adjuntos devuelve ErrInvalidInput", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, err := svc.Insert(t.Context(), date, "", nil)
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla el storage devuelve su error y no guarda la entrada", func(t *testing.T) {
		svc, _, storage := newTestService()
		storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
			return nil, domain.ErrFileSystem
		}

		_, err := svc.Insert(t.Context(), date, "hola", srcs)
		assert.ErrorIs(t, err, domain.ErrFileSystem)
	})

	failures := []struct {
		name        string
		repoErr     error
		wantDeletes [][]string
	}{
		{
			name:        "si falla la BD borra los adjuntos guardados",
			repoErr:     errors.New("fallo de conexión"),
			wantDeletes: [][]string{keys},
		},
		{
			name:    "si falla el commit no borra los adjuntos",
			repoErr: domain.ErrCommit,
		},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, storage := newTestService()
			storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
				return keys, nil
			}
			repo.InsertFunc = func(ctx context.Context, entry Entry) (int, error) {
				return -1, tt.repoErr
			}
			storage.DeleteAttachmentFoldersFunc = func(keys []string) {}

			_, err := svc.Insert(t.Context(), date, "hola", srcs)
			assert.ErrorIs(t, err, domain.ErrDatabase)
			assert.ErrorIs(t, err, tt.repoErr)
			assert.Equal(t, tt.wantDeletes, deletedFolders(storage))
		})
	}
}

func TestDelete(t *testing.T) {
	t.Run("borra la entrada y sus adjuntos", func(t *testing.T) {
		svc, repo, storage := newTestService()
		keys := []string{"a", "b"}
		repo.DeleteFunc = func(ctx context.Context, id int) ([]string, error) {
			return keys, nil
		}
		storage.DeleteAttachmentFoldersFunc = func(keys []string) {}

		require.NoError(t, svc.Delete(t.Context(), 7))
		assert.Equal(t, 7, onlyCall(t, repo.DeleteCalls()).ID)
		assert.Equal(t, [][]string{keys}, deletedFolders(storage))
	})

	for _, tt := range repoFailures() {
		t.Run(tt.name+" y no borra adjuntos", func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.DeleteFunc = func(ctx context.Context, id int) ([]string, error) {
				return nil, tt.repoErr
			}

			err := svc.Delete(t.Context(), 7)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, tt.repoErr)
		})
	}
}

func TestModifyAttachments(t *testing.T) {
	newSrcs := []io.ReadSeeker{strings.NewReader("foto nueva")}

	valid := []struct {
		name       string
		entry      Entry
		srcs       []io.ReadSeeker
		addKeys    []string
		removeKeys []string
	}{
		{
			name:       "añade y quita adjuntos",
			entry:      Entry{ID: 7, Text: "hola", Keys: []string{"a", "b"}},
			srcs:       newSrcs,
			addKeys:    []string{"c"},
			removeKeys: []string{"a"},
		},
		{
			name:       "con texto permite quitar todos los adjuntos",
			entry:      Entry{ID: 7, Text: "hola", Keys: []string{"a", "b"}},
			removeKeys: []string{"a", "b"},
		},
		{
			name:       "sin texto permite quitar adjuntos si queda alguno",
			entry:      Entry{ID: 7, Keys: []string{"a", "b"}},
			removeKeys: []string{"a"},
		},
		{
			name:       "sin texto permite reemplazar todos los adjuntos",
			entry:      Entry{ID: 7, Keys: []string{"a", "b"}},
			srcs:       newSrcs,
			addKeys:    []string{"c"},
			removeKeys: []string{"a", "b"},
		},
	}

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, storage := newTestService()
			orphans := []string{"huérfano"}
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return tt.entry, nil
			}
			storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
				return tt.addKeys, nil
			}
			repo.ModifyAttachmentsFunc = func(ctx context.Context, id int, add, remove []string) ([]string, error) {
				return orphans, nil
			}
			storage.DeleteAttachmentFoldersFunc = func(keys []string) {}

			require.NoError(t, svc.ModifyAttachments(t.Context(), 7, tt.srcs, tt.removeKeys))

			assert.Equal(t, 7, onlyCall(t, repo.GetByIdCalls()).ID)
			assert.Equal(t, tt.srcs, onlyCall(t, storage.SaveAttachmentsCalls()).Srcs)

			got := onlyCall(t, repo.ModifyAttachmentsCalls())
			assert.Equal(t, 7, got.ID)
			assert.Equal(t, tt.addKeys, got.Add)
			assert.Equal(t, tt.removeKeys, got.Remove)

			assert.Equal(t, [][]string{orphans}, deletedFolders(storage))
		})
	}

	for _, tt := range repoFailures() {
		t.Run("al leer la entrada, "+tt.name, func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return Entry{}, tt.repoErr
			}

			err := svc.ModifyAttachments(t.Context(), 7, newSrcs, nil)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, tt.repoErr)
		})
	}

	rejected := []struct {
		name       string
		entry      Entry
		removeKeys []string
	}{
		{
			name:       "si un adjunto no pertenece a la entrada devuelve ErrInvalidInput",
			entry:      Entry{ID: 7, Text: "hola", Keys: []string{"a"}},
			removeKeys: []string{"a", "ajena"},
		},
		{
			name:       "si la entrada quedaría vacía devuelve ErrInvalidInput",
			entry:      Entry{ID: 7, Keys: []string{"a", "b"}},
			removeKeys: []string{"a", "b"},
		},
	}

	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return tt.entry, nil
			}

			err := svc.ModifyAttachments(t.Context(), 7, nil, tt.removeKeys)
			assert.ErrorIs(t, err, domain.ErrInvalidInput)
		})
	}

	t.Run("si falla el storage devuelve su error y no modifica la entrada", func(t *testing.T) {
		svc, repo, storage := newTestService()
		repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
			return Entry{ID: 7, Text: "hola"}, nil
		}
		storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
			return nil, domain.ErrFileSystem
		}

		err := svc.ModifyAttachments(t.Context(), 7, newSrcs, nil)
		assert.ErrorIs(t, err, domain.ErrFileSystem)
	})

	failures := []struct {
		name        string
		repoErr     error
		wantDeletes [][]string
	}{
		{
			name:        "si falla la BD borra solo los adjuntos nuevos",
			repoErr:     errors.New("fallo de conexión"),
			wantDeletes: [][]string{{"c"}},
		},
		{
			name:    "si falla el commit no borra ningún adjunto",
			repoErr: domain.ErrCommit,
		},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, storage := newTestService()
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return Entry{ID: 7, Text: "hola", Keys: []string{"a"}}, nil
			}
			storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
				return []string{"c"}, nil
			}
			repo.ModifyAttachmentsFunc = func(ctx context.Context, id int, add, remove []string) ([]string, error) {
				return nil, tt.repoErr
			}
			storage.DeleteAttachmentFoldersFunc = func(keys []string) {}

			err := svc.ModifyAttachments(t.Context(), 7, newSrcs, []string{"a"})
			assert.ErrorIs(t, err, domain.ErrDatabase)
			assert.ErrorIs(t, err, tt.repoErr)
			assert.Equal(t, tt.wantDeletes, deletedFolders(storage))
		})
	}
}

func TestUpdateEntry(t *testing.T) {
	date := domain.Date{Day: 5, Month: 3, Year: 2024}

	valid := []struct {
		name string
		date *domain.Date
		text string
		keys []string
	}{
		{name: "con texto actualiza la entrada", date: &date, text: "hola"},
		{name: "sin fecha la convierte en atemporal", text: "hola"},
		{name: "sin texto pero con adjuntos actualiza la entrada", date: &date, keys: []string{"a"}},
	}

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return Entry{ID: id, Keys: tt.keys}, nil
			}
			repo.UpdateEntryFunc = func(ctx context.Context, id int, date *domain.Date, text string) error {
				return nil
			}

			require.NoError(t, svc.UpdateEntry(t.Context(), 7, tt.date, tt.text))

			got := onlyCall(t, repo.UpdateEntryCalls())
			assert.Equal(t, 7, got.ID)
			assert.Equal(t, tt.date, got.Date)
			assert.Equal(t, tt.text, got.Text)
		})
	}

	t.Run("sin texto ni adjuntos devuelve ErrInvalidInput y no actualiza", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
			return Entry{ID: 7, Text: "texto anterior"}, nil
		}

		err := svc.UpdateEntry(t.Context(), 7, &date, "")
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
		assert.Equal(t, 7, onlyCall(t, repo.GetByIdCalls()).ID)
	})

	t.Run("sin texto, si la entrada no existe devuelve ErrNotFound", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
			return Entry{}, domain.ErrNotFound
		}

		err := svc.UpdateEntry(t.Context(), 7, &date, "")
		assert.ErrorIs(t, err, domain.ErrNotFound)
	})

	for _, tt := range repoFailures() {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.UpdateEntryFunc = func(ctx context.Context, id int, date *domain.Date, text string) error {
				return tt.repoErr
			}

			err := svc.UpdateEntry(t.Context(), 7, &date, "hola")
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, tt.repoErr)
		})
	}
}

func TestValidatePage(t *testing.T) {
	tests := []struct {
		name          string
		limit, offset int
		wantErr       error
	}{
		{name: "limit 0 es inválido", limit: 0, wantErr: domain.ErrInvalidInput},
		{name: "limit 1 es válido", limit: 1},
		{name: "limit 100 es válido", limit: 100},
		{name: "limit 101 es inválido", limit: 101, wantErr: domain.ErrInvalidInput},
		{name: "offset -1 es inválido", limit: 10, offset: -1, wantErr: domain.ErrInvalidInput},
		{name: "offset positivo es válido", limit: 10, offset: 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePage(tt.limit, tt.offset)
			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestSearch(t *testing.T) {
	t.Run("devuelve la página pedida", func(t *testing.T) {
		svc, repo, _ := newTestService()
		want := []Entry{{ID: 1, Text: "hola"}}
		repo.SearchFunc = func(ctx context.Context, text string, limit, offset int) ([]Entry, bool, error) {
			return want, true, nil
		}

		got, hasMore, err := svc.Search(t.Context(), "hola", 10, 5)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		assert.True(t, hasMore)

		call := onlyCall(t, repo.SearchCalls())
		assert.Equal(t, "hola", call.Text)
		assert.Equal(t, 10, call.Limit)
		assert.Equal(t, 5, call.Offset)
	})

	t.Run("con una página inválida devuelve ErrInvalidInput", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, _, err := svc.Search(t.Context(), "hola", 0, 0)
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla la BD devuelve ErrDatabase", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repoErr := errors.New("fallo de conexión")
		repo.SearchFunc = func(ctx context.Context, text string, limit, offset int) ([]Entry, bool, error) {
			return nil, false, repoErr
		}

		_, _, err := svc.Search(t.Context(), "hola", 10, 0)
		assert.ErrorIs(t, err, domain.ErrDatabase)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestAllAttachments(t *testing.T) {
	t.Run("devuelve la página pedida", func(t *testing.T) {
		svc, repo, _ := newTestService()
		want := []string{"a", "b"}
		repo.AllAttachmentsFunc = func(ctx context.Context, limit, offset int) ([]string, bool, error) {
			return want, true, nil
		}

		got, hasMore, err := svc.AllAttachments(t.Context(), 10, 5)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		assert.True(t, hasMore)

		call := onlyCall(t, repo.AllAttachmentsCalls())
		assert.Equal(t, 10, call.Limit)
		assert.Equal(t, 5, call.Offset)
	})

	t.Run("con una página inválida devuelve ErrInvalidInput", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, _, err := svc.AllAttachments(t.Context(), 0, 0)
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla la BD devuelve ErrDatabase", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repoErr := errors.New("fallo de conexión")
		repo.AllAttachmentsFunc = func(ctx context.Context, limit, offset int) ([]string, bool, error) {
			return nil, false, repoErr
		}

		_, _, err := svc.AllAttachments(t.Context(), 10, 0)
		assert.ErrorIs(t, err, domain.ErrDatabase)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestGetAtemporal(t *testing.T) {
	t.Run("devuelve la página pedida", func(t *testing.T) {
		svc, repo, _ := newTestService()
		want := []Entry{{ID: 1, Text: "hola"}}
		repo.GetAtemporalFunc = func(ctx context.Context, limit, offset int) ([]Entry, bool, error) {
			return want, true, nil
		}

		got, hasMore, err := svc.GetAtemporal(t.Context(), 10, 5)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		assert.True(t, hasMore)

		call := onlyCall(t, repo.GetAtemporalCalls())
		assert.Equal(t, 10, call.Limit)
		assert.Equal(t, 5, call.Offset)
	})

	t.Run("con una página inválida devuelve ErrInvalidInput", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, _, err := svc.GetAtemporal(t.Context(), 0, 0)
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla la BD devuelve ErrDatabase", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repoErr := errors.New("fallo de conexión")
		repo.GetAtemporalFunc = func(ctx context.Context, limit, offset int) ([]Entry, bool, error) {
			return nil, false, repoErr
		}

		_, _, err := svc.GetAtemporal(t.Context(), 10, 0)
		assert.ErrorIs(t, err, domain.ErrDatabase)
		assert.ErrorIs(t, err, repoErr)
	})
}

type readSeekNopCloser struct{ io.ReadSeeker }

func (readSeekNopCloser) Close() error { return nil }

func TestGetAttachment(t *testing.T) {
	const key = "f47ac10b-58cc-4372-a567-0e02b2c3d479"

	valid := []struct {
		name string
		key  string
	}{
		{name: "abre el adjunto con la key y el tamaño pedidos", key: key},
		{name: "normaliza la key antes de abrir el adjunto", key: strings.ToUpper(key)},
	}

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			svc, _, storage := newTestService()
			want := &readSeekNopCloser{strings.NewReader("foto")}
			storage.OpenFunc = func(key, size string) (io.ReadSeekCloser, error) {
				return want, nil
			}

			got, err := svc.GetAttachment(tt.key, "thumbnail")
			require.NoError(t, err)
			assert.Same(t, want, got)

			call := onlyCall(t, storage.OpenCalls())
			assert.Equal(t, key, call.Key)
			assert.Equal(t, "thumbnail", call.Size)
		})
	}

	t.Run("con una key inválida devuelve ErrInvalidInput y no abre nada", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, err := svc.GetAttachment("../../etc/passwd", "full")
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla el storage devuelve su error", func(t *testing.T) {
		svc, _, storage := newTestService()
		storage.OpenFunc = func(key, size string) (io.ReadSeekCloser, error) {
			return nil, domain.ErrFileSystem
		}

		_, err := svc.GetAttachment(key, "full")
		assert.ErrorIs(t, err, domain.ErrFileSystem)
	})
}

func TestGetByDate(t *testing.T) {
	date := domain.Date{Day: 5, Month: 3, Year: 2024}

	for _, ignoreYear := range []bool{false, true} {
		t.Run(fmt.Sprintf("devuelve las entradas con ignoreYear=%t", ignoreYear), func(t *testing.T) {
			svc, repo, _ := newTestService()
			want := []Entry{{ID: 1, Date: &date, Text: "hola"}}
			repo.GetByDateFunc = func(ctx context.Context, date domain.Date, ignoreYear bool) ([]Entry, error) {
				return want, nil
			}

			got, err := svc.GetByDate(t.Context(), date, ignoreYear)
			require.NoError(t, err)
			assert.Equal(t, want, got)

			call := onlyCall(t, repo.GetByDateCalls())
			assert.Equal(t, date, call.Date)
			assert.Equal(t, ignoreYear, call.IgnoreYear)
		})
	}

	t.Run("con fecha vacía devuelve ErrInvalidInput", func(t *testing.T) {
		svc, _, _ := newTestService()

		_, err := svc.GetByDate(t.Context(), domain.Date{}, false)
		assert.ErrorIs(t, err, domain.ErrInvalidInput)
	})

	t.Run("si falla la BD devuelve ErrDatabase", func(t *testing.T) {
		svc, repo, _ := newTestService()
		repoErr := errors.New("fallo de conexión")
		repo.GetByDateFunc = func(ctx context.Context, date domain.Date, ignoreYear bool) ([]Entry, error) {
			return nil, repoErr
		}

		_, err := svc.GetByDate(t.Context(), date, false)
		assert.ErrorIs(t, err, domain.ErrDatabase)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestGetById(t *testing.T) {
	t.Run("devuelve la entrada", func(t *testing.T) {
		svc, repo, _ := newTestService()
		want := Entry{ID: 7, Text: "hola", Keys: []string{"a"}}
		repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
			return want, nil
		}

		got, err := svc.GetById(t.Context(), 7)
		require.NoError(t, err)
		assert.Equal(t, want, got)
		assert.Equal(t, 7, onlyCall(t, repo.GetByIdCalls()).ID)
	})

	for _, tt := range repoFailures() {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, _ := newTestService()
			repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) {
				return Entry{}, tt.repoErr
			}

			_, err := svc.GetById(t.Context(), 7)
			assert.ErrorIs(t, err, tt.wantErr)
			assert.ErrorIs(t, err, tt.repoErr)
		})
	}
}

func TestSlowStorageKeepsDBTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // Reloj simulado
		svc, repo, storage := newTestService()
		storage.SaveAttachmentsFunc = func(srcs []io.ReadSeeker) ([]string, error) {
			time.Sleep(time.Minute)
			return []string{"a"}, nil
		}
		storage.DeleteAttachmentFoldersFunc = func(keys []string) {}
		repo.GetByIdFunc = func(ctx context.Context, id int) (Entry, error) { return Entry{Text: "hola"}, nil }
		repo.InsertFunc = func(ctx context.Context, entry Entry) (int, error) { return 7, ctx.Err() }
		repo.ModifyAttachmentsFunc = func(ctx context.Context, id int, add, remove []string) ([]string, error) { return nil, ctx.Err() }

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := svc.Insert(ctx, domain.Date{}, "hola", nil)
		assert.NoError(t, err)
		assert.NoError(t, svc.ModifyAttachments(ctx, 7, nil, nil))
	})
}
