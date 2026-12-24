package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"
	httpSwagger "github.com/swaggo/http-swagger/v2"
	"go.uber.org/zap"

	geopulseapi "github.com/neofyis/geopulse/api"
	"github.com/neofyis/geopulse/internal/app"
	"github.com/neofyis/geopulse/internal/config"
	"github.com/neofyis/geopulse/internal/generated"
	"github.com/neofyis/geopulse/internal/handler"
	"github.com/neofyis/geopulse/internal/metro"
	mw "github.com/neofyis/geopulse/internal/middleware"
	"github.com/neofyis/geopulse/internal/store"
	"github.com/neofyis/geopulse/migrations"
)

func main() {
	logger, _ := zap.NewProduction()
	defer func() { _ = logger.Sync() }()

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("failed to load config", zap.Error(err))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	var (
		querier store.Store
		pinger  app.Pinger
		pool    *pgxpool.Pool
	)

	if cfg.DatabaseURL != "" {
		if err := runMigrations(cfg.DatabaseURL, logger); err != nil {
			logger.Fatal("failed to run migrations", zap.Error(err))
		}

		poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
		if err != nil {
			logger.Fatal("failed to configure db pool", zap.Error(err))
		}
		if poolConfig.MaxConns > 6 {
			poolConfig.MaxConns = 6
		}
		pool, err = pgxpool.NewWithConfig(ctx, poolConfig)
		if err != nil {
			logger.Fatal("failed to create db pool", zap.Error(err))
		}
		defer pool.Close()
		querier = store.New(pool)
		pinger = pool
		logger.Info("database connected")
	} else {
		logger.Warn("DATABASE_URL not set, running without database")
	}

	a := app.New(querier, pinger, cfg, logger)
	h := handler.NewHandler(a, logger)

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.Recoverer)
	r.Use(mw.ZapLogger(logger))

	generated.HandlerWithOptions(generated.NewStrictHandler(h, nil), generated.ChiServerOptions{
		BaseRouter: r,
	})
	r.Get("/api/sofiaplan/neighborhoods", h.GetNeighborhoods)
	r.Get("/api/places/export", h.ExportPlaces)
	r.Get("/api/places/export-simple", h.ExportPlacesSimple)
	r.Post("/api/places/import", h.ImportPlaces)
	r.Get("/api/metro/transit-stops", h.GetTransitStops)
	r.Get("/api/adres-locations", h.ListAdresLocations)
	if pool != nil {
		r.Get("/api/metro/surface", metro.SurfaceHandler(pool))
		if os.Getenv("METRO_REFRESH") == "1" {
			go metro.Run(ctx, pool, logger)
			a.StartBoundaryReview(pool)
		}
		if os.Getenv("COLLECT_GALLERIES") == "1" {
			handler.CollectGalleries(ctx, pool, logger)
		}
		sales := handler.SaleOffers(pool, logger)
		rentals := handler.RentalOffers(pool, logger, false)
		r.Get("/api/sale-offers", sales)
		r.Post("/api/sale-offers", sales)
		r.Get("/api/rental-offers", rentals)
		r.Post("/api/rental-offers", rentals)
		handler.RegisterRetailSites(r, pool)
		if os.Getenv("CADASTRE_ENABLED") == "1" {
			handler.RegisterCadastre(r, pool, logger)
			if os.Getenv("LOCAL_MAP") == "1" && os.Getenv("LOCAL_RENTAL_REVIEW") == "1" {
				if err := handler.RegisterLocalReviews(r, pool, logger); err != nil {
					logger.Fatal("start local reviews", zap.Error(err))
				}
			}
		}
	}
	if pool != nil && os.Getenv("LOCAL_MAP") == "1" {
		r.Get("/api/local/address-offers", handler.RentalOffers(pool, logger, true))
		r.Get("/api/local/sale-offers", handler.SaleOffers(pool, logger))
		r.Get("/api/local/rental-offers", handler.RentalOffers(pool, logger, false))
	}
	r.Get("/api/bgproperties-locations", h.ListBgPropertiesLocations)

	// OpenAPI spec + Swagger UI
	r.Get("/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(geopulseapi.Spec)
	})
	r.Get("/swagger/*", httpSwagger.Handler(
		httpSwagger.URL("/openapi.yaml"),
	))

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		logger.Info("shutting down server")
		a.Shutdown() // cancel and wait for background goroutines
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("server shutdown failed", zap.Error(err))
		}
	}()

	logger.Info("starting server", zap.String("addr", srv.Addr))
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Fatal("server failed", zap.Error(err))
	}
	logger.Info("server stopped")
}

// runMigrations applies all pending SQL migrations embedded in the binary.
// It is a no-op when the database is already at the latest version.
func runMigrations(databaseURL string, logger *zap.Logger) error {
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}

	// golang-migrate pgx5 driver expects "pgx5://" scheme.
	pgxURL := "pgx5://" + stripScheme(databaseURL)
	m, err := migrate.NewWithSourceInstance("iofs", source, pgxURL)
	if err != nil {
		return fmt.Errorf("create migrate instance: %w", err)
	}

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return fmt.Errorf("apply migrations: %w", err)
	}

	logger.Info("migrations applied")
	return nil
}

func stripScheme(url string) string {
	for _, prefix := range []string{"postgresql://", "postgres://"} {
		if len(url) > len(prefix) && url[:len(prefix)] == prefix {
			return url[len(prefix):]
		}
	}
	return url
}
