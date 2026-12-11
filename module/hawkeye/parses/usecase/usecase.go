package usecase

import (
	document "github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/service"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/usecase/parse"
)

type Usecases struct {
	Parse parse.ParseUsecase
}

func Init(
	repos repository.Repositories,
	svcs service.Services,
	docs document.DocumentUsecase,
	queues parse.Queues,
	opts parse.Options,
) Usecases {
	return Usecases{
		Parse: parse.Init(svcs.Parse, repos.Parser, repos.Object, docs, queues, opts),
	}
}
