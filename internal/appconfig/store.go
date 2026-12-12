package appconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/steipete/sonoscli/internal/jsonfile"
)

type Config struct {
	DefaultRoom    string `json:"defaultRoom,omitempty"`
	DefaultTimeout string `json:"defaultTimeout,omitempty"`
	Format         string `json:"format,omitempty"`
}

func (c Config) Normalize() Config {
	out := Config{
		DefaultRoom:    strings.TrimSpace(c.DefaultRoom),
		DefaultTimeout: normalizeDuration(c.DefaultTimeout),
		Format:         strings.ToLower(strings.TrimSpace(c.Format)),
	}
	if out.Format == "" {
		out.Format = "plain"
	}
	if !isValidFormat(out.Format) {
		out.Format = "plain"
	}
	return out
}

func normalizeDuration(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return ""
	}
	return d.String()
}

func isValidFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "plain", "json", "tsv":
		return true
	default:
		return false
	}
}

type Store interface {
	Path() string
	Load() (Config, error)
	Save(cfg Config) error
}

type FileStore struct {
	path string
}

func NewFileStore(path string) (*FileStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("path is required")
	}
	return &FileStore{path: path}, nil
}

func NewDefaultStore() (*FileStore, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return &FileStore{path: filepath.Join(dir, "sonoscli", "config.json")}, nil
}

func (s *FileStore) Path() string { return s.path }

type fileFormat struct {
	Version int    `json:"version"`
	Config  Config `json:"config"`
}

func (s *FileStore) Load() (Config, error) {
	var ff fileFormat
	if err := jsonfile.Read(s.path, &ff, 0); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}.Normalize(), nil
		}
		return Config{}, err
	}
	return ff.Config.Normalize(), nil
}

func (s *FileStore) Save(cfg Config) error {
	return jsonfile.Write(s.path, fileFormat{Version: 1, Config: cfg.Normalize()}, "  ")
}
