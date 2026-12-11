package service

import (
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/repository"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/service/doc"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/service/taxonomy"
)

type Services struct {
	Doc      doc.DocService
	Taxonomy taxonomy.TaxonomyService
}

// Options carries per-service configuration down from the module.
type Options struct {
	Doc doc.Options
}

func Init(repos repository.Repositories, opts Options) Services {
	taxonomies := taxonomy.Init(repos.Taxonomy)

	return Services{
		Doc:      doc.Init(repos.Doc, repos.Object, taxonomies, repos.Taxonomy, opts.Doc),
		Taxonomy: taxonomies,
	}
}
