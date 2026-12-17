package main

import (
	"context"
	"fmt"
	"onyx/controller"
	"onyx/repository/postgres"
	"onyx/repository/postgres/migrations"
	"onyx/repository/storage"
	"onyx/service/diary"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
)

func buildApp(pool postgres.Querier, mediaRoot string) *fiber.App {
	fileStorage := composeStorage(mediaRoot)
	diaryRepo := composeDiaryRepository(pool)

	diaryService := diary.NewService(diaryRepo, fileStorage)
	diaryHandler := controller.NewDiaryHandler(diaryService)

	return controller.CreateApp(diaryHandler)
}

// COMPOSERS: Añadir variable en .env en un futuro para elegir
func composeStorage(mediaRoot string) diary.Storage {
	return storage.NewFileSystem(mediaRoot)
}

func composeDatabase(ctx context.Context, databaseUrl string) (*pgxpool.Pool, error) {
	err := migrations.Run(databaseUrl)
	if err != nil {
		return nil, fmt.Errorf("aplicando migraciones iniciales: %w", err)
	}

	return postgres.NewPool(ctx, databaseUrl)
}

func composeDiaryRepository(pool postgres.Querier) diary.Repository {
	return postgres.NewDiaryRepository(pool)
}
