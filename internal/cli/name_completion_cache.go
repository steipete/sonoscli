package cli

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/steipete/sonoscli/internal/jsonfile"
)

const nameCompletionCacheTTL = 30 * time.Second

type nameCompletionCacheFile struct {
	UpdatedAt time.Time `json:"updatedAt"`
	Names     []string  `json:"names"`
}

func readNameCompletionCacheFile() (nameCompletionCacheFile, bool) {
	path, err := nameCompletionCachePath()
	if err != nil {
		return nameCompletionCacheFile{}, false
	}

	var cache nameCompletionCacheFile
	if err := jsonfile.Read(path, &cache, 64*1024); err != nil {
		return nameCompletionCacheFile{}, false
	}
	if cache.UpdatedAt.IsZero() || len(cache.Names) == 0 {
		return nameCompletionCacheFile{}, false
	}

	return cache, true
}

func cachedNameCompletions(now time.Time) ([]string, bool) {
	cache, ok := readNameCompletionCacheFile()
	if !ok {
		return nil, false
	}
	if now.Sub(cache.UpdatedAt) > nameCompletionCacheTTL {
		return nil, false
	}
	return cache.Names, true
}

func storeNameCompletions(now time.Time, names []string) error {
	if len(names) == 0 {
		return errors.New("no names")
	}
	path, err := nameCompletionCachePath()
	if err != nil {
		return err
	}

	return jsonfile.Write(path, nameCompletionCacheFile{UpdatedAt: now, Names: names}, "")
}

func nameCompletionCachePath() (string, error) {
	if override := os.Getenv("SONOSCLI_COMPLETION_CACHE_DIR"); override != "" {
		return filepath.Join(override, "sonoscli", "name-completions.json"), nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sonoscli", "name-completions.json"), nil
}
