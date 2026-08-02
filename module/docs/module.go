package docs

import (
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/module/docs/repository"
	"github.com/moeghifar/hawkeye/module/docs/service"
	docsvc "github.com/moeghifar/hawkeye/module/docs/service/doc"
	"github.com/moeghifar/hawkeye/module/docs/usecase"
)

type Module struct {
	Repositories repository.Repositories
	Services     service.Services
	Usecases     usecase.Usecases
}

func Init(deps *infra.Dependencies, conf config.Config) Module {
	repos := repository.Init(deps)
	svcs := service.Init(repos, service.Options{
		Doc: docsvc.Options{AllowedExt: conf.Upload.AllowedExt},
	})
	ucs := usecase.Init(svcs)

	return Module{
		Repositories: repos,
		Services:     svcs,
		Usecases:     ucs,
	}
}
