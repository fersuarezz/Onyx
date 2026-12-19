package controller

import (
	"context"
	"io"
	"onyx/domain"
	"onyx/service/diary"
)

//go:generate go tool moq -out diary_mocks_test.go . DiaryService

type DiaryService interface {
	Insert(ctx context.Context, date domain.Date, text string, srcs []io.ReadSeeker) (int, error)
	GetByDate(ctx context.Context, date domain.Date, ignoreYear bool) ([]diary.Entry, error)
	Search(ctx context.Context, text string, limit int, offset int) ([]diary.Entry, bool, error)
	Delete(ctx context.Context, id int) error
	UpdateEntry(ctx context.Context, id int, date *domain.Date, text string) error
	ModifyAttachments(ctx context.Context, id int, srcs []io.ReadSeeker, removeKeys []string) error
	AllAttachments(ctx context.Context, limit int, offset int) ([]string, bool, error)
	GetAtemporal(ctx context.Context, limit int, offset int) ([]diary.Entry, bool, error)
	GetById(ctx context.Context, id int) (diary.Entry, error)
	GetAttachment(key string, size string) (io.ReadSeekCloser, error)
}
