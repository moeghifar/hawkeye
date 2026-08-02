package cmd

import (
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/libgo/pkg/climd"
)

func Init(conf config.Config) {
	app := climd.AppConfig{
		Name:        conf.App.Name,
		Version:     conf.AppVersion,
		Description: "document scanning and parsing orchestrator",
		Commands: []climd.Command{
			serveCommand(conf),
			migrationCommand(conf),
		},
	}

	climd.Execute(app)
}
