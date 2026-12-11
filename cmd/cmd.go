package cmd

import (
	"github.com/moeghifar/libgo/pkg/climd"

	"github.com/moeghifar/hawkeye/config"
)

func Init(conf config.Config) {
	app := climd.AppConfig{
		Name:        conf.App.Name,
		Version:     conf.AppVersion,
		Description: "hawkeye document parsing service",
		Commands: []climd.Command{
			serveCommand(conf),
			migrationCommand(conf),
		},
	}

	climd.Execute(app)
}
