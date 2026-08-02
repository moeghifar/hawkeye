package cmd

import (
	"context"
	"fmt"

	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib"
	"github.com/moeghifar/hawkeye/migrations"
	"github.com/moeghifar/libgo/pkg/climd"
)

func migrationCommand(conf config.Config) climd.Command {
	return climd.Command{
		Name:  "db",
		Short: "Database migrations",
		Long:  "Apply or scaffold schema migrations. Migrations never run on boot.",
		SubCommands: []climd.SubCommand{
			{
				Name:  "up",
				Short: "Apply all pending migrations",
				Run: func(ctx context.Context, args []string, flags map[string]string) error {
					lib.Init(lib.LogOptions{Level: conf.Log.Level, Format: conf.Log.Format})

					deps, err := infra.Init(ctx, conf)
					if err != nil {
						return err
					}
					defer deps.DB.Close()

					if err := migrations.Up(ctx, deps.DB, deps.Driver); err != nil {
						return err
					}

					fmt.Println("migrations applied")
					return nil
				},
			},
			{
				Name:  "create",
				Short: "Scaffold a new migration for both drivers",
				Run: func(ctx context.Context, args []string, flags map[string]string) error {
					if len(args) == 0 {
						return fmt.Errorf("usage: db create <name>")
					}
					return migrations.Create(ctx, args[0])
				},
			},
		},
	}
}
