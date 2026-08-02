package cmd

import (
	"context"

	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib"
	"github.com/moeghifar/hawkeye/module/docs"
	docspresenter "github.com/moeghifar/hawkeye/module/docs/presenter"
	"github.com/moeghifar/libgo/pkg/climd"
)

func serveCommand(conf config.Config) climd.Command {
	return climd.Command{
		Name:  "serve",
		Short: "Start the service",
		Long:  "Boots infra and modules, then serves the selected presenters.",
		Flags: []climd.Flag{
			{Name: "http", Usage: "enable the HTTP presenter"},
		},
		Run: func(ctx context.Context, args []string, flags map[string]string) error {
			lib.Init(lib.LogOptions{Level: conf.Log.Level, Format: conf.Log.Format})

			deps, err := infra.Init(ctx, conf)
			if err != nil {
				return err
			}
			defer deps.DB.Close()

			docsModule := docs.Init(deps, conf)

			// Default to HTTP when no transport flag is given, so `serve`
			// alone does the obvious thing.
			_, http := flags["http"]
			if len(flags) == 0 {
				http = true
			}

			return docspresenter.Init(ctx, conf, docsModule.Usecases, docspresenter.Enable{
				HTTP: http,
			})
		},
	}
}
