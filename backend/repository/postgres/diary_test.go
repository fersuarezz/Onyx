package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"

	"onyx/domain"
	"onyx/service/diary"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Códigos de error de Postgres
const (
	foreignKeyViolation = "23503"
	uniqueViolation     = "23505"
)

func newTestRepo(t *testing.T) *DiaryRepository {
	t.Helper()

	tx, err := testPool.Begin(t.Context())
	require.NoError(t, err)

	t.Cleanup(func() {
		tx.Rollback(context.Background())
	})

	return NewDiaryRepository(tx)
}

func TestInsert(t *testing.T) {
	t.Parallel()

	date := domain.Date{Day: 5, Month: 3, Year: 2024}

	tests := []struct {
		name     string
		entry    diary.Entry
		wantKeys []string
	}{
		{
			name:     "con fecha y adjuntos",
			entry:    diary.Entry{Date: &date, Text: "hola", Keys: []string{"b", "a"}},
			wantKeys: []string{"a", "b"},
		},
		{
			name:     "con fecha y sin adjuntos",
			entry:    diary.Entry{Date: &date, Text: "hola"},
			wantKeys: []string{},
		},
		{
			name:     "sin fecha y con adjuntos",
			entry:    diary.Entry{Text: "hola", Keys: []string{"a"}},
			wantKeys: []string{"a"},
		},
		{
			name:     "sin fecha ni adjuntos",
			entry:    diary.Entry{Text: "hola"},
			wantKeys: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := newTestRepo(t)

			id := mustInsert(t, repo, tt.entry)

			want := diary.Entry{ID: id, Date: tt.entry.Date, Text: tt.entry.Text, Keys: tt.wantKeys}
			assert.Equal(t, want, mustGet(t, repo, id))
		})
	}

	t.Run("con adjuntos duplicados falla y no guarda la entrada", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.Insert(t.Context(), diary.Entry{Text: "hola", Keys: []string{"a", "a"}})
		requirePgError(t, err, uniqueViolation)

		entries, _, err := repo.GetAtemporal(t.Context(), 10, 0)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})
}

func TestGetById(t *testing.T) {
	t.Parallel()

	t.Run("devuelve solo la entrada pedida", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "una", Keys: []string{"a"}})
		mustInsert(t, repo, diary.Entry{Text: "otra", Keys: []string{"b"}})

		want := diary.Entry{ID: id, Text: "una", Keys: []string{"a"}}
		assert.Equal(t, want, mustGet(t, repo, id))
	})

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.GetById(t.Context(), missingID)
		assert.ErrorIs(t, err, domain.ErrNotFound)
	})
}

func TestGetByDate(t *testing.T) {
	t.Parallel()

	repo := newTestRepo(t)

	insert := func(date *domain.Date) int {
		return mustInsert(t, repo, diary.Entry{Date: date, Text: "hola"})
	}

	first := insert(&domain.Date{Day: 5, Month: 3, Year: 2024})
	newer := insert(&domain.Date{Day: 5, Month: 3, Year: 2025})
	second := insert(&domain.Date{Day: 5, Month: 3, Year: 2024})
	insert(&domain.Date{Day: 6, Month: 3, Year: 2024}) // otro día
	insert(&domain.Date{Day: 5, Month: 4, Year: 2024}) // otro mes
	insert(nil)
	leap := insert(&domain.Date{Day: 29, Month: 2, Year: 2024})

	tests := []struct {
		name       string
		date       domain.Date
		ignoreYear bool
		want       []int
	}{
		{
			name: "fecha exacta, la última insertada primero",
			date: domain.Date{Day: 5, Month: 3, Year: 2024},
			want: []int{second, first},
		},
		{
			name:       "ignorando el año, la más reciente primero",
			date:       domain.Date{Day: 5, Month: 3, Year: 2000},
			ignoreYear: true,
			want:       []int{newer, second, first},
		},
		{
			name:       "29 de febrero ignorando el año",
			date:       domain.Date{Day: 29, Month: 2, Year: 2020},
			ignoreYear: true,
			want:       []int{leap},
		},
		{
			name: "sin coincidencias",
			date: domain.Date{Day: 5, Month: 3, Year: 2000},
			want: []int{},
		},
	}

	// Comparten repo, y una transacción no admite uso concurrente: sin t.Parallel
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entries, err := repo.GetByDate(t.Context(), tt.date, tt.ignoreYear)
			require.NoError(t, err)
			assert.Equal(t, tt.want, entryIDs(entries))
		})
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()

	t.Run("coincidencias", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		texts := []string{"Hola mundo", "100% real", "100 euros", "snake_case", "snakeXcase", `ruta C:\temp`, "ruta C:temp"}
		for _, text := range texts {
			mustInsert(t, repo, diary.Entry{Text: text})
		}

		tests := []struct {
			name   string
			search string
			want   []string
		}{
			{name: "subcadena", search: "la mun", want: []string{"Hola mundo"}},
			{name: "ignora mayúsculas", search: "hOLA", want: []string{"Hola mundo"}},
			{name: "% es literal", search: "100%", want: []string{"100% real"}},
			{name: "_ es literal", search: "snake_case", want: []string{"snake_case"}},
			{name: "barra invertida es literal", search: `C:\temp`, want: []string{`ruta C:\temp`}},
			{name: "sin coincidencias", search: "adiós"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				entries, hasMore, err := repo.Search(t.Context(), tt.search, 10, 0)
				require.NoError(t, err)

				var got []string
				for _, entry := range entries {
					got = append(got, entry.Text)
				}
				assert.Equal(t, tt.want, got)
				assert.False(t, hasMore)
			})
		}
	})

	t.Run("ordena por fecha y usa la de creación en las atemporales", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		atemporal := mustInsert(t, repo, diary.Entry{Text: "hola"})
		setCreatedAt(t, repo, atemporal, "2024-06-15 12:00:00")
		older := mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 1, Month: 1, Year: 2024}, Text: "hola"})
		newer := mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 31, Month: 12, Year: 2024}, Text: "hola"})
		sameDay := mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 15, Month: 6, Year: 2024}, Text: "hola"})

		entries, _, err := repo.Search(t.Context(), "hola", 10, 0)
		require.NoError(t, err)

		want := []int{newer, sameDay, atemporal, older}
		assert.Equal(t, want, entryIDs(entries))
	})

	t.Run("paginación", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		// Con dos adjuntos por entrada, el límite debe contar entradas y no filas del JOIN
		var ids []int
		for range 3 {
			ids = append(ids, mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}}))
		}
		slices.Reverse(ids)

		checkPagination(t, ids, func(limit, offset int) ([]int, bool, error) {
			entries, hasMore, err := repo.Search(t.Context(), "hola", limit, offset)
			return entryIDs(entries), hasMore, err
		})
	})
}

func TestDelete(t *testing.T) {
	t.Parallel()

	t.Run("borra la entrada y devuelve sus adjuntos", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})
		other := mustInsert(t, repo, diary.Entry{Text: "otra", Keys: []string{"c"}})

		keys, err := repo.Delete(t.Context(), id)
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{"a", "b"}, keys) // Delete no garantiza el orden

		_, err = repo.GetById(t.Context(), id)
		assert.ErrorIs(t, err, domain.ErrNotFound)

		assert.Equal(t, []string{"c"}, mustGet(t, repo, other).Keys, "keys de la otra entrada")
	})

	t.Run("sin adjuntos no devuelve keys", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "hola"})

		keys, err := repo.Delete(t.Context(), id)
		require.NoError(t, err)
		assert.Empty(t, keys)
	})

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.Delete(t.Context(), missingID)
		assert.ErrorIs(t, err, domain.ErrNotFound)
	})
}

func TestUpdateEntry(t *testing.T) {
	t.Parallel()

	date := domain.Date{Day: 5, Month: 3, Year: 2024}
	newDate := domain.Date{Day: 6, Month: 4, Year: 2025}

	tests := []struct {
		name    string
		oldDate *domain.Date
		newDate *domain.Date
	}{
		{name: "cambia la fecha", oldDate: &date, newDate: &newDate},
		{name: "quita la fecha", oldDate: &date, newDate: nil},
		{name: "añade la fecha", oldDate: nil, newDate: &newDate},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := newTestRepo(t)

			id := mustInsert(t, repo, diary.Entry{Date: tt.oldDate, Text: "antes", Keys: []string{"a"}})
			other := mustInsert(t, repo, diary.Entry{Date: tt.oldDate, Text: "otra"})

			err := repo.UpdateEntry(t.Context(), id, tt.newDate, "después")
			require.NoError(t, err)

			want := diary.Entry{ID: id, Date: tt.newDate, Text: "después", Keys: []string{"a"}}
			assert.Equal(t, want, mustGet(t, repo, id))

			wantOther := diary.Entry{ID: other, Date: tt.oldDate, Text: "otra", Keys: []string{}}
			assert.Equal(t, wantOther, mustGet(t, repo, other), "la otra entrada no debe cambiar")
		})
	}

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		err := repo.UpdateEntry(t.Context(), missingID, &date, "hola")
		assert.ErrorIs(t, err, domain.ErrNotFound)
	})
}

func TestModifyAttachments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		add         []string
		remove      []string
		wantOrphans []string
		wantKeys    []string
	}{
		{
			name:     "solo añade",
			add:      []string{"d", "c"},
			wantKeys: []string{"a", "b", "c", "d"},
		},
		{
			name:        "solo quita",
			remove:      []string{"a", "b"},
			wantOrphans: []string{"a", "b"},
			wantKeys:    []string{},
		},
		{
			name:        "añade y quita",
			add:         []string{"c"},
			remove:      []string{"a"},
			wantOrphans: []string{"a"},
			wantKeys:    []string{"b", "c"},
		},
		{
			name:     "sin cambios",
			wantKeys: []string{"a", "b"},
		},
		{
			name:     "quitar una key de otra entrada no hace nada",
			remove:   []string{"z"},
			wantKeys: []string{"a", "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := newTestRepo(t)

			id := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})
			other := mustInsert(t, repo, diary.Entry{Text: "otra", Keys: []string{"a", "z"}})

			orphans, err := repo.ModifyAttachments(t.Context(), id, tt.add, tt.remove)
			require.NoError(t, err)

			assert.ElementsMatch(t, tt.wantOrphans, orphans) // RETURNING no garantiza el orden
			assert.Equal(t, tt.wantKeys, mustGet(t, repo, id).Keys)
			assert.Equal(t, []string{"a", "z"}, mustGet(t, repo, other).Keys, "keys de la otra entrada")
		})
	}

	t.Run("si falla al añadir no quita nada", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})

		_, err := repo.ModifyAttachments(t.Context(), id, []string{"b"}, []string{"a"})
		requirePgError(t, err, uniqueViolation)
		assert.Equal(t, []string{"a", "b"}, mustGet(t, repo, id).Keys)
	})

	t.Run("añadir a una entrada que no existe falla", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.ModifyAttachments(t.Context(), missingID, []string{"a"}, nil)
		requirePgError(t, err, foreignKeyViolation)
	})
}

func TestAllAttachments(t *testing.T) {
	t.Parallel()

	t.Run("sin adjuntos", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		mustInsert(t, repo, diary.Entry{Text: "hola"})

		keys, hasMore, err := repo.AllAttachments(t.Context(), 10, 0)
		require.NoError(t, err)
		assert.Empty(t, keys)
		assert.False(t, hasMore)
	})

	t.Run("orden y paginación", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		atemporal := mustInsert(t, repo, diary.Entry{Keys: []string{"c"}})
		setCreatedAt(t, repo, atemporal, "2024-06-15 12:00:00")
		mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 1, Month: 1, Year: 2024}, Keys: []string{"b", "a"}})
		mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 31, Month: 12, Year: 2024}, Keys: []string{"e"}})
		mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 15, Month: 6, Year: 2024}, Keys: []string{"d"}})

		want := []string{"e", "d", "c", "a", "b"}
		checkPagination(t, want, func(limit, offset int) ([]string, bool, error) {
			return repo.AllAttachments(t.Context(), limit, offset)
		})
	})
}

func TestGetAtemporal(t *testing.T) {
	t.Parallel()

	repo := newTestRepo(t)

	newest := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})
	oldest := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})
	middle1 := mustInsert(t, repo, diary.Entry{Text: "hola"})
	middle2 := mustInsert(t, repo, diary.Entry{Text: "hola"})
	mustInsert(t, repo, diary.Entry{Date: &domain.Date{Day: 5, Month: 3, Year: 2024}, Text: "con fecha"})

	setCreatedAt(t, repo, newest, "2024-03-03 12:00:00")
	setCreatedAt(t, repo, oldest, "2024-03-01 12:00:00")
	setCreatedAt(t, repo, middle1, "2024-03-02 12:00:00")
	setCreatedAt(t, repo, middle2, "2024-03-02 12:00:00")

	want := []int{newest, middle2, middle1, oldest}
	checkPagination(t, want, func(limit, offset int) ([]int, bool, error) {
		entries, hasMore, err := repo.GetAtemporal(t.Context(), limit, offset)
		return entryIDs(entries), hasMore, err
	})
}

var errCommitFailed = errors.New("fallo en el commit")

// Abre transacciones en las que solo falla el commit
type failingCommitPool struct{ Querier }

func (p failingCommitPool) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := p.Querier.Begin(ctx)
	return failingCommitTx{tx}, err
}

type failingCommitTx struct{ pgx.Tx }

func (failingCommitTx) Commit(context.Context) error { return errCommitFailed }

func TestCommitFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		call func(ctx context.Context, repo *DiaryRepository, id int) error
	}{
		{
			name: "Insert",
			call: func(ctx context.Context, repo *DiaryRepository, _ int) error {
				_, err := repo.Insert(ctx, diary.Entry{Text: "hola", Keys: []string{"a"}})
				return err
			},
		},
		{
			name: "Delete",
			call: func(ctx context.Context, repo *DiaryRepository, id int) error {
				_, err := repo.Delete(ctx, id)
				return err
			},
		},
		{
			name: "ModifyAttachments",
			call: func(ctx context.Context, repo *DiaryRepository, id int) error {
				_, err := repo.ModifyAttachments(ctx, id, []string{"b"}, []string{"a"})
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+" devuelve ErrCommit", func(t *testing.T) {
			t.Parallel()
			repo := newTestRepo(t)
			id := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a"}})

			err := tt.call(t.Context(), NewDiaryRepository(failingCommitPool{repo.pool}), id)
			assert.ErrorIs(t, err, domain.ErrCommit)
			assert.ErrorIs(t, err, errCommitFailed)
		})
	}
}

const missingID = -1

func mustInsert(t *testing.T, repo *DiaryRepository, entry diary.Entry) int {
	t.Helper()

	id, err := repo.Insert(t.Context(), entry)
	require.NoError(t, err)
	return id
}

func mustGet(t *testing.T, repo *DiaryRepository, id int) diary.Entry {
	t.Helper()

	entry, err := repo.GetById(t.Context(), id)
	require.NoError(t, err)
	return entry
}

func setCreatedAt(t *testing.T, repo *DiaryRepository, id int, createdAt string) {
	t.Helper()

	_, err := repo.pool.Exec(t.Context(),
		`UPDATE diary_entries SET created_at = $1::text::timestamptz WHERE id = $2`, createdAt, id)
	require.NoError(t, err)
}

func entryIDs(entries []diary.Entry) []int {
	ids := []int{}
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

// Comprueba que fetch pagina sobre want, que debe tener al menos dos elementos
func checkPagination[T comparable](t *testing.T, want []T, fetch func(limit, offset int) ([]T, bool, error)) {
	t.Helper()

	n := len(want)
	tests := []struct {
		name        string
		limit       int
		offset      int
		want        []T
		wantHasMore bool
	}{
		{name: "límite mayor que el total", limit: n + 1, want: want},
		{name: "límite igual al total", limit: n, want: want},
		{name: "primera página", limit: n - 1, want: want[:n-1], wantHasMore: true},
		{name: "última página", limit: n - 1, offset: n - 1, want: want[n-1:]},
		{name: "offset fuera de rango", limit: n, offset: n, want: []T{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, hasMore, err := fetch(tt.limit, tt.offset)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantHasMore, hasMore)
		})
	}
}

// Comprueba que Postgres ha rechazado la operación con ese código
func requirePgError(t *testing.T, err error, code string) {
	t.Helper()

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, code, pgErr.Code)
}
