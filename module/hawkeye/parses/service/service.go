package service

import (
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/repository"
	"github.com/moeghifar/hawkeye/module/hawkeye/parses/service/parse"
)

type Services struct {
	Parse parse.ParseService
}

func Init(repos repository.Repositories) Services {
	return Services{
		Parse: parse.Init(repos.Parse, repos.Object),
	}
}
