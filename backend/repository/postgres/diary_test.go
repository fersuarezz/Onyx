package postgres

import (
	"context"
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

func equalDates(a, b *domain.Date) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
