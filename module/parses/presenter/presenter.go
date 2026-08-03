package presenter

import (
	"github.com/gofiber/fiber/v3"
	document "github.com/moeghifar/hawkeye/module/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/parses/usecase"
)

// Register mounts the /parse routes onto the shared app. The docs usecase comes
// in because parse state and page counters live on the document — this module
// reaches it through the published interface, never its internals.
func Register(app *fiber.App, ucs usecase.Usecases, docs document.DocumentUsecase) {
	registerAPI(app, ucs.Parse, docs)
}
