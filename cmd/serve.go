package cmd

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/moeghifar/libgo/pkg/climd"

	"github.com/moeghifar/hawkeye/api"
	"github.com/moeghifar/hawkeye/config"
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/lib"
	"github.com/moeghifar/hawkeye/lib/httpsrv"
	"github.com/moeghifar/hawkeye/migrations"
	"github.com/moeghifar/hawkeye/module/hawkeye"
)

// Where hawkeye is mounted. The module knows nothing about this: it registers
// relative to the router it is handed, and the spec it publishes is merged
// under the same prefix, so the two cannot drift apart.
const hawkeyeGroup = "/hawkeye"

func serveCommand(conf config.Config) climd.Command {
	return climd.Command{
		Name:  "serve",
		Short: "Start the service",
		Long:  "Boots infra and modules, then serves the HTTP presenter.",
		Run: func(ctx context.Context, args []string, flags map[string]string) error {
			lib.Init(lib.LogOptions{Level: conf.Log.Level, Format: conf.Log.Format})

			deps, err := infra.Init(ctx, conf)
			if err != nil {
				return err
			}
			// Closes every handle infra opened, rather than naming them one at
			// a time here.
			defer deps.Close()

			// Before any module is wired: a module that boots against a schema
			// older than its code is worse than one that does not boot.
			if conf.FeatureFlag.RunMigration {
				slog.InfoContext(ctx, "applying migrations on boot", "flag", "FF_RUN_MIGRATION")
				if err := migrations.Up(ctx, deps.Postgres.Main()); err != nil {
					return err
				}
				slog.InfoContext(ctx, "migrations up to date")
			} else {
				slog.InfoContext(ctx, "skipping migrations on boot", "flag", "FF_RUN_MIGRATION")
			}

			// hawkeye wires over the handles infra already opened, so there is
			// nothing here to close. Start only releases parses stranded by a
			// previous process and starts the background pools.
			hawk := hawkeye.Init(deps, conf)
			if err := hawk.Start(ctx); err != nil {
				return err
			}

			app := newApp(conf, hawk)
			return httpsrv.Run(ctx, app, conf.App.Port)
		},
	}
}

// newApp builds the fiber app: probes, the API reference, and hawkeye under
// /api/hawkeye. Split out of serveCommand so the spec-coverage test can walk
// the same routes the server registers.
func newApp(conf config.Config, hawk *hawkeye.Hawkeye) *fiber.App {
	// Fiber's body limit is per-app, not per-route, so this app has to
	// accommodate its largest legitimate body — a hawkeye upload.
	bodyLimitMB := max(conf.App.BodyLimitMB, conf.Hawkeye.Upload.MaxSizeMB)

	app := httpsrv.New(httpsrv.Options{
		AppName:     conf.App.Name,
		Port:        conf.App.Port,
		BodyLimitMB: bodyLimitMB,
	})

	// /health is for probes and stays unauthenticated. /status reports the
	// build — AppVersion is injected at link time, so an unstamped build
	// answers "local", which is itself the useful answer.
	app.Get("/health", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok", "version": conf.AppVersion})
	})
	app.Get("/status", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"AppVersion": conf.AppVersion})
	})

	// /openapi.yaml and /docs — the whole service's contract, and the viewers
	// for it. Neither is under /api: the reference is not part of the API it
	// describes, and nor are the probes.
	api.Register(app, api.Options{Disabled: conf.FeatureFlag.DisableDocs})

	// Every module's routes live under /api, and each module mounts relative to
	// the router it is handed — the prefix is the host's decision, so a module
	// never hard-codes where it is served from.
	group := app.Group("/api").Group(hawkeyeGroup)
	if tokens := conf.APITokens(); len(tokens) > 0 {
		group.Use(requireBearer(tokens))
	}
	hawk.Register(group)

	return app
}

// requireBearer rejects a request unless it carries one of the configured
// tokens as an Authorization: Bearer credential.
//
// Every token is compared, in constant time, so no token can be recovered by
// timing the responses. It is only mounted when API_TOKEN names at least one
// token: a deployment that wants the gate configures it, and one that does not
// gets no half-enforced version of it.
func requireBearer(tokens []string) fiber.Handler {
	return func(c fiber.Ctx) error {
		got, ok := strings.CutPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ")
		var match int
		for _, want := range tokens {
			match |= subtle.ConstantTimeCompare([]byte(got), []byte(want))
		}
		if !ok || match != 1 {
			c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
			return httpsrv.Fail(c, fiber.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
		}
		return c.Next()
	}
}
