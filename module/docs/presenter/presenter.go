package presenter

import (
	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/module/docs/usecase"
)

// Register mounts the docs routes onto the shared app. The server itself is
// owned by lib/httpsrv, so several modules can serve from one process.
func Register(app *fiber.App, ucs usecase.Usecases) {
	registerAPI(app, ucs.Document)
}
