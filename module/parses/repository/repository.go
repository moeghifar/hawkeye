package repository

import (
	"github.com/moeghifar/hawkeye/infra"
	"github.com/moeghifar/hawkeye/integrations/liteparse"
	"github.com/moeghifar/hawkeye/module/parses/repository/object"
	"github.com/moeghifar/hawkeye/module/parses/repository/parse"
	"github.com/moeghifar/hawkeye/module/parses/repository/parser"
)

type Repositories struct {
	Parse  parse.ParseRepository
	Parser parser.ParserRepository
	Object object.ObjectRepository
}

// Options carries per-repository configuration down from the module.
type Options struct {
	Parser parser.Options
}

func Init(deps *infra.Dependencies, client *liteparse.Client, opts Options) Repositories {
	return Repositories{
		Parse:  parse.Init(deps),
		Parser: parser.Init(client, opts.Parser),
		Object: object.Init(deps),
	}
}
