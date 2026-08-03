package parses

import (
	"context"
	"time"

	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/integrations/liteparse"
	document "github.com/moeghifar/hawkeye/module/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/parses/repository"
	"github.com/moeghifar/hawkeye/module/parses/repository/parser"
	"github.com/moeghifar/hawkeye/module/parses/service"
	"github.com/moeghifar/hawkeye/module/parses/usecase"
	parseuc "github.com/moeghifar/hawkeye/module/parses/usecase/parse"
	"github.com/moeghifar/hawkeye/module/parses/worker"
)

type Module struct {
	Repositories repository.Repositories
	Services     service.Services
	Usecases     usecase.Usecases
	Worker       *worker.Worker
}

// Init wires the parses module. The worker and the usecase know about each
// other — the usecase queues jobs, the worker runs them — so the worker is
// created first with a callback that closes over the finished usecase.
func Init(deps *infra.Dependencies, conf config.Config, docs document.DocumentUsecase) Module {
	client := liteparse.New(conf.Liteparse.URL, time.Duration(conf.Liteparse.TimeoutSeconds)*time.Second)

	repos := repository.Init(deps, client, repository.Options{
		Parser: parser.Options{
			OCRServerURL:  conf.Liteparse.OCRServerURL,
			OCRLanguage:   conf.Liteparse.OCRLanguage,
			NumWorkers:    conf.Liteparse.NumWorkers,
			ParseDPI:      conf.Liteparse.ParseDPI,
			ScreenshotDPI: conf.Liteparse.ScreenshotDPI,
		},
	})
	svcs := service.Init(repos)

	var ucs usecase.Usecases
	w := worker.New(queueSize, func(ctx context.Context, docID string) error {
		return ucs.Parse.Run(ctx, docID)
	})

	ucs = usecase.Init(repos, svcs, docs, w, parseuc.Options{BatchSize: conf.Liteparse.BatchSize})

	return Module{
		Repositories: repos,
		Services:     svcs,
		Usecases:     ucs,
		Worker:       w,
	}
}

// queueSize bounds documents waiting to be parsed. Small on purpose: a full
// queue is reported to the caller rather than growing without limit.
const queueSize = 128
