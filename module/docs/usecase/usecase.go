package usecase

import (
	"github.com/moeghifar/hawkeye/module/docs/service"
	"github.com/moeghifar/hawkeye/module/docs/usecase/document"
)

type Usecases struct {
	Document document.DocumentUsecase
}

func Init(svcs service.Services) Usecases {
	return Usecases{
		Document: document.Init(svcs.Doc),
	}
}
