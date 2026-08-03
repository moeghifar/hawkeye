// Package httpsrv owns the shared HTTP server: one app, one error envelope,
// one shutdown path. Modules register their own routes onto the app returned by
// New, so the API answers with the same shape whichever module served it.
package httpsrv

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/gofiber/fiber/v3"
)

type Options struct {
	AppName     string
	Port        int
	BodyLimitMB int
}

// ErrorResponse is the only error body the API returns.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// Fail writes an error response. Handlers use this instead of hand-rolling a
// body so clients never have to parse two shapes.
func Fail(c fiber.Ctx, status int, code, message string) error {
	return c.Status(status).JSON(ErrorResponse{Error: code, Message: message})
}

func New(o Options) *fiber.App {
	return fiber.New(fiber.Config{
		AppName:      o.AppName,
		BodyLimit:    o.BodyLimitMB * 1024 * 1024,
		ErrorHandler: errorHandler,
	})
}

// Run serves until the context is cancelled or a signal arrives, then shuts
// the server down gracefully.
func Run(ctx context.Context, app *fiber.App, port int) error {
	shutdownCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		addr := fmt.Sprintf(":%d", port)
		slog.InfoContext(ctx, "http server listening", "addr", addr)

		if err := app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true}); err != nil {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)

	case <-shutdownCtx.Done():
		slog.InfoContext(ctx, "shutting down http server")
		if err := app.Shutdown(); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return nil
	}
}

// errorHandler is the single place an unexpected error becomes a response.
// Domain errors are mapped by handlers; anything reaching here is a 500.
func errorHandler(c fiber.Ctx, err error) error {
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		return c.Status(fiberErr.Code).JSON(ErrorResponse{
			Error:   http.StatusText(fiberErr.Code),
			Message: fiberErr.Message,
		})
	}

	slog.ErrorContext(c.Context(), "unhandled request error",
		"method", c.Method(), "path", c.Path(), "error", err)

	return c.Status(fiber.StatusInternalServerError).JSON(ErrorResponse{
		Error:   "internal_error",
		Message: "an unexpected error occurred",
	})
}
