package service

import (
	"github.com/moeghifar/hawkeye/module/docs/repository"
	"github.com/moeghifar/hawkeye/module/docs/service/doc"
)

type Services struct {
	Doc doc.DocService
}

// Options carries per-service configuration down from the module.
type Options struct {
	Doc doc.Options
}

func Init(repos repository.Repositories, opts Options) Services {
	return Services{
		Doc: doc.Init(repos.Doc, repos.Object, opts.Doc),
	}
}
