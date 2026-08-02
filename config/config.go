package config

import "github.com/moeghifar/libgo/pkg/envy"

// Config is the whole runtime configuration, loaded once at boot.
//
// AppVersion deliberately carries no env tag — envy skips it, and main.go
// fills it from the linker.
type Config struct {
	AppVersion string

	App struct {
		Name string `env:"APP_NAME" default:"hawkeye"`
		Env  string `env:"APP_ENV" default:"local"`
		Port int    `env:"APP_PORT" default:"8080"`
	}

	Database struct {
		// Driver switches the whole persistence layer: sqlite | postgres.
		Driver      string `env:"DB_DRIVER" default:"sqlite"`
		DSN         string `env:"DB_DSN" default:"file:hawkeye.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"`
		MaxPoolSize int    `env:"DB_MAX_POOL" default:"10"`
	}

	Storage struct {
		// Type switches the object backend: local | s3.
		// s3 covers GarageFS, MinIO, AWS S3, Alibaba OSS and GCS.
		Type      string `env:"STORAGE_TYPE" default:"local"`
		LocalPath string `env:"STORAGE_LOCAL_PATH" default:"./storage"`
	}

	Upload struct {
		MaxSizeMB  int      `env:"UPLOAD_MAX_SIZE_MB" default:"64"`
		AllowedExt []string `env:"UPLOAD_ALLOWED_EXT" default:"pdf,xlsx,docx,txt,pptx,csv,png,jpg,jpeg"`
	}

	Log struct {
		Level  string `env:"LOG_LEVEL" default:"info"`
		Format string `env:"LOG_FORMAT" default:"json"`
	}
}

func Load() Config {
	var c Config
	if err := envy.Load(&c); err != nil {
		panic("config: " + err.Error())
	}
	return c
}
