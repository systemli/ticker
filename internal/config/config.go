package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/sethvargo/go-password/password"
	"github.com/spf13/afero"
	"github.com/systemli/ticker/internal/logger"
	"gopkg.in/yaml.v3"
)

var log = logger.GetWithPackage("config")

type Config struct {
	Listen        string   `yaml:"listen"`
	LogLevel      string   `yaml:"log_level"`
	LogFormat     string   `yaml:"log_format"`
	Secret        string   `yaml:"secret"`
	Database      Database `yaml:"database"`
	MetricsListen string   `yaml:"metrics_listen"`
	Upload        Upload   `yaml:"upload"`
	FileBackend   afero.Fs
}

type Database struct {
	Type string `yaml:"type"`
	DSN  string `yaml:"dsn"`
}

type Upload struct {
	Path string `yaml:"path"`
}

func defaultConfig() Config {
	return Config{
		Listen:        ":8080",
		LogLevel:      "debug",
		LogFormat:     "json",
		Database:      Database{Type: "sqlite", DSN: "ticker.db"},
		MetricsListen: ":8181",
		Upload: Upload{
			Path: "uploads",
		},
		FileBackend: afero.NewOsFs(),
	}
}

// LoadConfig loads config from file.
func LoadConfig(path string) Config {
	c := defaultConfig()
	c.FileBackend = afero.NewOsFs()

	if path != "" {
		bytes, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			log.WithError(err).Error("unable to load config")
		}
		if err := yaml.Unmarshal(bytes, &c); err != nil {
			log.WithError(err).Error("unable to load config")
		}
	}

	if os.Getenv("TICKER_LISTEN") != "" {
		c.Listen = os.Getenv("TICKER_LISTEN")
	}
	if os.Getenv("TICKER_LOG_LEVEL") != "" {
		c.LogLevel = os.Getenv("TICKER_LOG_LEVEL")
	}
	if os.Getenv("TICKER_LOG_FORMAT") != "" {
		c.LogFormat = os.Getenv("TICKER_LOG_FORMAT")
	}
	if os.Getenv("TICKER_SECRET") != "" {
		c.Secret = os.Getenv("TICKER_SECRET")
	}
	if os.Getenv("TICKER_DATABASE_TYPE") != "" {
		c.Database.Type = os.Getenv("TICKER_DATABASE_TYPE")
	}
	if os.Getenv("TICKER_DATABASE_DSN") != "" {
		c.Database.DSN = os.Getenv("TICKER_DATABASE_DSN")
	}
	if os.Getenv("TICKER_METRICS_LISTEN") != "" {
		c.MetricsListen = os.Getenv("TICKER_METRICS_LISTEN")
	}
	if os.Getenv("TICKER_UPLOAD_PATH") != "" {
		c.Upload.Path = os.Getenv("TICKER_UPLOAD_PATH")
	}
	if os.Getenv("TICKER_UPLOAD_URL") != "" {
		log.Warn("TICKER_UPLOAD_URL is no longer used and can be removed, attachment links are relative to the site serving them")
	}

	// Anyone can sign valid tokens if the secret is empty
	if strings.TrimSpace(c.Secret) == "" {
		log.Warn("no secret configured, using a random one: all sessions end when the API restarts")
		c.Secret = password.MustGenerate(64, 12, 12, false, true)
	}

	return c
}
