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

	Liteparse struct {
		URL string `env:"LITEPARSE_URL" default:"http://localhost:5707"`
		// OCRServerURL is passed through to liteparse, which dials it itself.
		// Leaving it empty means liteparse falls back to bundled Tesseract.
		OCRServerURL string `env:"LITEPARSE_OCR_SERVER_URL" default:"http://hawkeye-paddleocr:8829/ocr"`
		OCRLanguage  string `env:"LITEPARSE_OCR_LANGUAGE" default:"en"`
		// TimeoutSeconds covers a whole batch: OCR of five pages can take
		// minutes, so this is deliberately large.
		TimeoutSeconds int `env:"LITEPARSE_TIMEOUT_SECONDS" default:"3600"`
		// NumWorkers caps liteparse's per-request OCR fan-out. The upstream
		// default (CPU cores - 1) saturates a single OCR sidecar and fails the
		// whole request.
		NumWorkers int `env:"LITEPARSE_NUM_WORKERS" default:"4"`
		BatchSize  int `env:"LITEPARSE_BATCH_SIZE" default:"5"`
		// ParseDPI renders the raster OCR reads. Measured: at 100 and below,
		// OCR returns nothing at all for a scanned page — 120 is the lowest
		// value that produced text, so 150 keeps a margin. Lowering this to
		// save space silently empties raw_txt.
		ParseDPI int `env:"LITEPARSE_PARSE_DPI" default:"150"`
		// ScreenshotDPI renders the stored page image, which is never OCR'd,
		// so it can be lower: area scales with the square of DPI.
		ScreenshotDPI int `env:"LITEPARSE_SCREENSHOT_DPI" default:"100"`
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
