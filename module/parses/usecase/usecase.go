package usecase

import (
	document "github.com/moeghifar/hawkeye/module/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/parses/repository"
	"github.com/moeghifar/hawkeye/module/parses/service"
	"github.com/moeghifar/hawkeye/module/parses/usecase/parse"
)

type Usecases struct {
	Parse parse.ParseUsecase
}

func Init(
	repos repository.Repositories,
	svcs service.Services,
	docs document.DocumentUsecase,
	queue parse.Queue,
	opts parse.Options,
) Usecases {
	return Usecases{
		Parse: parse.Init(svcs.Parse, repos.Parser, repos.Object, docs, queue, opts),
	}
}
