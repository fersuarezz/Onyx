package diary

import (
	"context"
	"errors"
	"fmt"
	"io"
	"onyx/domain"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Plazo propio para escribir en la BD tras guardar adjuntos: procesar las fotos
// no atiende a ctx y puede haber agotado el suyo.
const dbTimeout = 5 * time.Second

type Service struct {
	db      Repository
	storage Storage
}

func NewService(db Repository, storage Storage) *Service {
	return &Service{db: db, storage: storage}
}

func (d *Service) Insert(ctx context.Context, date domain.Date, text string, srcs []io.ReadSeeker) (int, error) {
	if text == "" && len(srcs) == 0 {
		return -1, fmt.Errorf("%w: entry inválido", domain.ErrInvalidInput)
	}

	datePointer := &date
	if date.IsZero() {
		datePointer = nil
	}

	keys, err := d.storage.SaveAttachments(srcs)
	if err != nil {
		return -1, err
	}

	entry := Entry{
		Date: datePointer,
		Text: text,
		Keys: keys,
	}

	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()

	id, err := d.db.Insert(dbCtx, entry)
	if err != nil {
		if !errors.Is(err, domain.ErrCommit) {
			d.storage.DeleteAttachmentFolders(keys)
		}
		return -1, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return id, nil
}

func (d *Service) GetByDate(ctx context.Context, date domain.Date, ignoreYear bool) ([]Entry, error) {
	if date.IsZero() {
		return nil, fmt.Errorf("%w: fecha inválida", domain.ErrInvalidInput)
	}

	entries, err := d.db.GetByDate(ctx, date, ignoreYear)

	if err != nil {
		return nil, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return entries, nil
}

func (d *Service) Search(ctx context.Context, text string, limit int, offset int) ([]Entry, bool, error) {
	err := validatePage(limit, offset)
	if err != nil {
		return nil, false, err
	}

	entries, hasMore, err := d.db.Search(ctx, text, limit, offset)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return entries, hasMore, nil
}

func (d *Service) Delete(ctx context.Context, id int) error {
	keys, err := d.db.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrNotFound
		}

		return fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	d.storage.DeleteAttachmentFolders(keys)

	return nil
}

func (d *Service) UpdateEntry(ctx context.Context, id int, date *domain.Date, text string) error {
	if text == "" {
		entry, err := d.GetById(ctx, id)
		if err != nil {
			return err
		}
		if len(entry.Keys) == 0 {
			return fmt.Errorf("%w: la entrada quedaría vacía", domain.ErrInvalidInput)
		}
	}

	err := d.db.UpdateEntry(ctx, id, date, text)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrNotFound
		}

		return fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return nil
}

func (d *Service) ModifyAttachments(ctx context.Context, id int, srcs []io.ReadSeeker, removeKeys []string) error {
	entry, err := d.GetById(ctx, id)
	if err != nil {
		return err
	}

	for _, key := range removeKeys {
		if !slices.Contains(entry.Keys, key) {
			return fmt.Errorf("%w: el adjunto no pertenece a la entrada", domain.ErrInvalidInput)
		}
	}

	anyLeft := slices.ContainsFunc(entry.Keys,
		func(key string) bool {
			return !slices.Contains(removeKeys, key)
		})

	if entry.Text == "" && len(srcs) == 0 && !anyLeft {
		return fmt.Errorf("%w: la entrada quedaría vacía", domain.ErrInvalidInput)
	}

	addKeys, err := d.storage.SaveAttachments(srcs)
	if err != nil {
		return err
	}

	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()

	orphans, err := d.db.ModifyAttachments(dbCtx, id, addKeys, removeKeys)
	if err != nil {
		if !errors.Is(err, domain.ErrCommit) {
			d.storage.DeleteAttachmentFolders(addKeys)
		}
		return fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	d.storage.DeleteAttachmentFolders(orphans)

	return nil
}

func (d *Service) AllAttachments(ctx context.Context, limit int, offset int) ([]string, bool, error) {
	err := validatePage(limit, offset)
	if err != nil {
		return nil, false, err
	}

	keys, hasMore, err := d.db.AllAttachments(ctx, limit, offset)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return keys, hasMore, nil
}

func (d *Service) GetAtemporal(ctx context.Context, limit int, offset int) ([]Entry, bool, error) {
	err := validatePage(limit, offset)
	if err != nil {
		return nil, false, err
	}

	entries, hasMore, err := d.db.GetAtemporal(ctx, limit, offset)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return entries, hasMore, nil
}

func (d *Service) GetById(ctx context.Context, id int) (Entry, error) {
	entry, err := d.db.GetById(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return Entry{}, domain.ErrNotFound
		}

		return Entry{}, fmt.Errorf("%w: %w", domain.ErrDatabase, err)
	}

	return entry, nil
}

func (d *Service) GetAttachment(key string, size string) (io.ReadSeekCloser, error) {
	k, err := uuid.Parse(key)
	if err != nil {
		return nil, fmt.Errorf("%w: key inválida", domain.ErrInvalidInput)
	}

	file, err := d.storage.Open(k.String(), size)
	if err != nil {
		return nil, err
	}

	return file, nil
}

func validatePage(limit int, offset int) error {
	if limit < 1 || limit > 100 {
		return fmt.Errorf("%w: limit debe estar entre 1 y 100", domain.ErrInvalidInput)
	}
	if offset < 0 {
		return fmt.Errorf("%w: offset debe ser positivo", domain.ErrInvalidInput)
	}
	return nil
}
