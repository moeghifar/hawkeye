package presenter

import (
	document "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase"
	"github.com/gofiber/fiber/v3"
)

// Register mounts the /parse routes onto the shared app. The docs usecase comes
// in because parse state and page counters live on the document — this module
// reaches it through the published interface, never its internals.
func Register(router fiber.Router, ucs usecase.Usecases, docs document.DocumentUsecase) {
	registerAPI(router, ucs.Parse, docs)
}
