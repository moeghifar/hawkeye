package cmd

import (
	"context"
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib"
	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/module/docs"
	docspresenter "github.com/moeghifar/hawkeye/module/docs/presenter"
	"github.com/moeghifar/hawkeye/module/parses"
	parsespresenter "github.com/moeghifar/hawkeye/module/parses/presenter"
	"github.com/moeghifar/libgo/pkg/climd"
)

func serveCommand(conf config.Config) climd.Command {
	return climd.Command{
		Name:  "serve",
		Short: "Start the service",
		Long:  "Boots infra and modules, then serves the selected presenters.",
		Run: func(ctx context.Context, args []string, flags map[string]string) error {
			lib.Init(lib.LogOptions{Level: conf.Log.Level, Format: conf.Log.Format})

			deps, err := infra.Init(ctx, conf)
			if err != nil {
				return err
			}
			defer deps.DB.Close()

			docsModule := docs.Init(deps, conf)
			parsesModule := parses.Init(deps, conf, docsModule.Usecases.Document)

			// A parse can outlive a deploy, so anything left mid-parse by a
			// previous process is released before new work starts.
			if n, err := docsModule.Usecases.Document.ResetStuckParsing(ctx); err != nil {
				return err
			} else if n > 0 {
				slog.InfoContext(ctx, "released documents stuck in PARSING", "count", n)
			}

			parsesModule.Worker.Start(ctx)

			app := httpsrv.New(httpsrv.Options{
				AppName:     conf.App.Name,
				Port:        conf.App.Port,
				BodyLimitMB: conf.Upload.MaxSizeMB,
			})
			app.Get("/health", func(c fiber.Ctx) error {
				return c.JSON(fiber.Map{"status": "ok", "version": conf.AppVersion})
			})

			docspresenter.Register(app, docsModule.Usecases)
			parsespresenter.Register(app, parsesModule.Usecases, docsModule.Usecases.Document)

			return httpsrv.Run(ctx, app, conf.App.Port)
		},
	}
}
