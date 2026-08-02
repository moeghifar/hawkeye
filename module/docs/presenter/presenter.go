package presenter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/module/docs/usecase"
)

// Enable selects which transports to start.
type Enable struct {
	HTTP bool
}

// Init boots the selected presenters and blocks until shutdown.
func Init(ctx context.Context, conf config.Config, ucs usecase.Usecases, enable Enable) error {
	if !enable.HTTP {
		slog.WarnContext(ctx, "no presenter enabled, nothing to serve")
		return nil
	}
	return startHTTP(ctx, conf, ucs)
}

func startHTTP(ctx context.Context, conf config.Config, ucs usecase.Usecases) error {
	app := fiber.New(fiber.Config{
		AppName:      conf.App.Name,
		BodyLimit:    conf.Upload.MaxSizeMB * 1024 * 1024,
		ErrorHandler: errorHandler,
	})

	app.Get("/health", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "version": conf.AppVersion})
	})

	registerAPI(app, ucs.Document)

	// Shut down on SIGINT/SIGTERM, or when the parent context is cancelled.
	shutdownCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		addr := fmt.Sprintf(":%d", conf.App.Port)
		slog.InfoContext(ctx, "http presenter listening", "addr", addr, "app", conf.App.Name)

		if err := app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true}); err != nil {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http presenter: %w", err)

	case <-shutdownCtx.Done():
		slog.InfoContext(ctx, "shutting down http presenter")
		if err := app.Shutdown(); err != nil {
			return fmt.Errorf("shutdown http presenter: %w", err)
		}
		return nil
	}
}

// errorHandler is the single place unexpected errors become responses. Domain
// errors are mapped by the handlers; anything reaching here is a 500.
func errorHandler(c fiber.Ctx, err error) error {
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		return c.Status(fiberErr.Code).JSON(errorResponse{
			Error:   http.StatusText(fiberErr.Code),
			Message: fiberErr.Message,
		})
	}

	slog.ErrorContext(c.Context(), "unhandled request error",
		"method", c.Method(), "path", c.Path(), "error", err)

	return c.Status(fiber.StatusInternalServerError).JSON(errorResponse{
		Error:   "internal_error",
		Message: "an unexpected error occurred",
	})
}
