package repository

import (
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/module/docs/repository/doc"
	"github.com/moeghifar/hawkeye/module/docs/repository/object"
)

type Repositories struct {
	Doc    doc.DocRepository
	Object object.ObjectRepository
}

func Init(deps *infra.Dependencies) Repositories {
	return Repositories{
		Doc:    doc.Init(deps),
		Object: object.Init(deps),
	}
}
