package repository

import (
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/doc"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/object"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/repository/taxonomy"
)

type Repositories struct {
	Doc      doc.DocRepository
	Object   object.ObjectRepository
	Taxonomy taxonomy.TaxonomyRepository
}

func Init(deps *infra.Dependencies) Repositories {
	return Repositories{
		Doc:      doc.Init(deps),
		Object:   object.Init(deps),
		Taxonomy: taxonomy.Init(deps),
	}
}
