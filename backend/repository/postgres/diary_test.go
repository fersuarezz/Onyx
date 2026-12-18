package postgres

import (
	"context"
	"errors"
	"onyx/domain"
	"onyx/service/diary"
	"slices"
	"testing"
)

func newTestRepo(t *testing.T) *DiaryRepository {
	t.Helper()

	tx, err := testPool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}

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
			name:  "con fecha y sin adjuntos",
			entry: diary.Entry{Date: &date, Text: "hola"},
		},
		{
			name:     "sin fecha y con adjuntos",
			entry:    diary.Entry{Text: "hola", Keys: []string{"a"}},
			wantKeys: []string{"a"},
		},
		{
			name:  "sin fecha ni adjuntos",
			entry: diary.Entry{Text: "hola"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := newTestRepo(t)

			id, err := repo.Insert(t.Context(), tt.entry)
			if err != nil {
				t.Fatalf("insert: %v", err)
			}

			got, err := repo.GetById(t.Context(), id)
			if err != nil {
				t.Fatalf("get by id: %v", err)
			}

			if got.ID != id {
				t.Errorf("ID = %d, quiero %d", got.ID, id)
			}
			if got.Text != tt.entry.Text {
				t.Errorf("Text = %q, quiero %q", got.Text, tt.entry.Text)
			}
			if !equalDates(got.Date, tt.entry.Date) {
				t.Errorf("Date = %v, quiero %v", got.Date, tt.entry.Date)
			}
			if !slices.Equal(got.Keys, tt.wantKeys) {
				t.Errorf("Keys = %v, quiero %v", got.Keys, tt.wantKeys)
			}
		})
	}

	t.Run("con adjuntos duplicados falla y no guarda la entrada", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.Insert(t.Context(), diary.Entry{Text: "hola", Keys: []string{"a", "a"}})
		if err == nil {
			t.Fatal("esperaba un error")
		}

		entries, _, err := repo.GetAtemporal(t.Context(), 10, 0)
		if err != nil {
			t.Fatalf("get atemporal: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("entries = %v, quiero ninguna", entries)
		}
	})
}

func TestGetById(t *testing.T) {
	t.Parallel()

	t.Run("devuelve solo la entrada pedida", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "una", Keys: []string{"a"}})
		mustInsert(t, repo, diary.Entry{Text: "otra", Keys: []string{"b"}})

		got := mustGet(t, repo, id)
		if got.ID != id || got.Text != "una" {
			t.Errorf("entry = %+v, quiero ID %d y Text %q", got, id, "una")
		}
		if !slices.Equal(got.Keys, []string{"a"}) {
			t.Errorf("Keys = %v, quiero [a]", got.Keys)
		}
	})

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.GetById(t.Context(), missingID)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, quiero ErrNotFound", err)
		}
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
		},
	}

	// Comparten repo, y una transacción no admite uso concurrente: sin t.Parallel
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entries, err := repo.GetByDate(t.Context(), tt.date, tt.ignoreYear)
			if err != nil {
				t.Fatalf("get by date: %v", err)
			}
			if got := entryIDs(entries); !slices.Equal(got, tt.want) {
				t.Errorf("IDs = %v, quiero %v", got, tt.want)
			}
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
				if err != nil {
					t.Fatalf("search: %v", err)
				}

				var got []string
				for _, entry := range entries {
					got = append(got, entry.Text)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("textos = %q, quiero %q", got, tt.want)
				}
				if hasMore {
					t.Error("hasMore = true, quiero false")
				}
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
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		want := []int{newer, sameDay, atemporal, older}
		if got := entryIDs(entries); !slices.Equal(got, want) {
			t.Errorf("IDs = %v, quiero %v", got, want)
		}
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
		if err != nil {
			t.Fatalf("delete: %v", err)
		}

		slices.Sort(keys) // Delete no garantiza el orden
		if !slices.Equal(keys, []string{"a", "b"}) {
			t.Errorf("keys = %v, quiero [a b]", keys)
		}

		_, err = repo.GetById(t.Context(), id)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("get by id: err = %v, quiero ErrNotFound", err)
		}

		if got := mustGet(t, repo, other); !slices.Equal(got.Keys, []string{"c"}) {
			t.Errorf("Keys de la otra entrada = %v, quiero [c]", got.Keys)
		}
	})

	t.Run("sin adjuntos no devuelve keys", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "hola"})

		keys, err := repo.Delete(t.Context(), id)
		if err != nil {
			t.Fatalf("delete: %v", err)
		}
		if len(keys) != 0 {
			t.Errorf("keys = %v, quiero ninguna", keys)
		}
	})

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.Delete(t.Context(), missingID)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, quiero ErrNotFound", err)
		}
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
			if err != nil {
				t.Fatalf("update entry: %v", err)
			}

			got := mustGet(t, repo, id)
			if got.Text != "después" {
				t.Errorf("Text = %q, quiero %q", got.Text, "después")
			}
			if !equalDates(got.Date, tt.newDate) {
				t.Errorf("Date = %v, quiero %v", got.Date, tt.newDate)
			}
			if !slices.Equal(got.Keys, []string{"a"}) {
				t.Errorf("Keys = %v, quiero [a]", got.Keys)
			}

			gotOther := mustGet(t, repo, other)
			if gotOther.Text != "otra" || !equalDates(gotOther.Date, tt.oldDate) {
				t.Errorf("la otra entrada ha cambiado: %+v", gotOther)
			}
		})
	}

	t.Run("si no existe devuelve ErrNotFound", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		err := repo.UpdateEntry(t.Context(), missingID, &date, "hola")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("err = %v, quiero ErrNotFound", err)
		}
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
			if err != nil {
				t.Fatalf("modify attachments: %v", err)
			}

			slices.Sort(orphans) // RETURNING no garantiza el orden
			if !slices.Equal(orphans, tt.wantOrphans) {
				t.Errorf("orphans = %v, quiero %v", orphans, tt.wantOrphans)
			}
			if got := mustGet(t, repo, id); !slices.Equal(got.Keys, tt.wantKeys) {
				t.Errorf("Keys = %v, quiero %v", got.Keys, tt.wantKeys)
			}
			if got := mustGet(t, repo, other); !slices.Equal(got.Keys, []string{"a", "z"}) {
				t.Errorf("Keys de la otra entrada = %v, quiero [a z]", got.Keys)
			}
		})
	}

	t.Run("si falla al añadir no quita nada", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		id := mustInsert(t, repo, diary.Entry{Text: "hola", Keys: []string{"a", "b"}})

		_, err := repo.ModifyAttachments(t.Context(), id, []string{"b"}, []string{"a"})
		if err == nil {
			t.Fatal("esperaba un error")
		}

		if got := mustGet(t, repo, id); !slices.Equal(got.Keys, []string{"a", "b"}) {
			t.Errorf("Keys = %v, quiero [a b]", got.Keys)
		}
	})

	t.Run("añadir a una entrada que no existe falla", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		_, err := repo.ModifyAttachments(t.Context(), missingID, []string{"a"}, nil)
		if err == nil {
			t.Fatal("esperaba un error")
		}
	})
}

func TestAllAttachments(t *testing.T) {
	t.Parallel()

	t.Run("sin adjuntos", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		mustInsert(t, repo, diary.Entry{Text: "hola"})

		keys, hasMore, err := repo.AllAttachments(t.Context(), 10, 0)
		if err != nil {
			t.Fatalf("all attachments: %v", err)
		}
		if len(keys) != 0 || hasMore {
			t.Errorf("keys = %v, hasMore = %t, quiero ninguna y false", keys, hasMore)
		}
	})

	t.Run("orden y paginación", func(t *testing.T) {
		t.Parallel()
		repo := newTestRepo(t)

		// Las keys van en orden contrario al esperado para que no acierte ordenando solo por key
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

// missingID nunca existe: los ids generados empiezan en 1
const missingID = -1

func mustInsert(t *testing.T, repo *DiaryRepository, entry diary.Entry) int {
	t.Helper()

	id, err := repo.Insert(t.Context(), entry)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	return id
}

func mustGet(t *testing.T, repo *DiaryRepository, id int) diary.Entry {
	t.Helper()

	entry, err := repo.GetById(t.Context(), id)
	if err != nil {
		t.Fatalf("get by id: %v", err)
	}
	return entry
}

// setCreatedAt hace falta porque now() devuelve siempre lo mismo dentro de una transacción
func setCreatedAt(t *testing.T, repo *DiaryRepository, id int, createdAt string) {
	t.Helper()

	_, err := repo.pool.Exec(t.Context(),
		`UPDATE diary_entries SET created_at = $1::text::timestamptz WHERE id = $2`, createdAt, id)
	if err != nil {
		t.Fatalf("set created_at: %v", err)
	}
}

func entryIDs(entries []diary.Entry) []int {
	var ids []int
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

// checkPagination comprueba que fetch pagina sobre want, que debe tener al menos dos elementos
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
		{name: "offset fuera de rango", limit: n, offset: n},
	}

	for _, tt := range tests {
		got, hasMore, err := fetch(tt.limit, tt.offset)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got = %v, quiero %v", tt.name, got, tt.want)
		}
		if hasMore != tt.wantHasMore {
			t.Errorf("%s: hasMore = %t, quiero %t", tt.name, hasMore, tt.wantHasMore)
		}
	}
}

func equalDates(a, b *domain.Date) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
