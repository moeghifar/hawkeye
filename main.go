package main

import (
	"github.com/moeghifar/hawkeye/cmd"
	"github.com/moeghifar/hawkeye/config"
)

// AppVersion is injected at build time:
//
// go build -ldflags "-X main.AppVersion=$(git describe --tags --always)" -o hawkeye .
var AppVersion string = "local"

func main() {
	conf := config.Load()
	conf.AppVersion = AppVersion
	cmd.Init(conf)
}
