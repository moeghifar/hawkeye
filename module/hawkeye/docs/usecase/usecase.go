package usecase

import (
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/service"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/hawkeye/docs/usecase/taxonomy"
)

type Usecases struct {
	Document document.DocumentUsecase
	Taxonomy taxonomy.TaxonomyUsecase
}

func Init(svcs service.Services) Usecases {
	return Usecases{
		Document: document.Init(svcs.Doc),
		Taxonomy: taxonomy.Init(svcs.Taxonomy),
	}
}
