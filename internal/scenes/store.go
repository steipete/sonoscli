package scenes

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/steipete/sonoscli/internal/jsonfile"
)

type Store interface {
	List() ([]SceneMeta, error)
	Get(name string) (Scene, bool, error)
	Put(scene Scene) error
	Delete(name string) error
}

type FileStore struct {
	path string
}

func NewFileStore() (*FileStore, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	return &FileStore{path: filepath.Join(dir, "sonoscli", "scenes.json")}, nil
}

func (s *FileStore) List() ([]SceneMeta, error) {
	data, err := s.readAll()
	if err != nil {
		return nil, err
	}
	metas := make([]SceneMeta, 0, len(data))
	for _, sc := range data {
		metas = append(metas, SceneMeta{Name: sc.Name, CreatedAt: sc.CreatedAt})
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].Name < metas[j].Name })
	return metas, nil
}

func (s *FileStore) Get(name string) (Scene, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Scene{}, false, nil
	}
	data, err := s.readAll()
	if err != nil {
		return Scene{}, false, err
	}
	sc, ok := data[name]
	return sc, ok, nil
}

func (s *FileStore) Put(scene Scene) error {
	scene.Name = strings.TrimSpace(scene.Name)
	if scene.Name == "" {
		return errors.New("scene name is required")
	}
	if scene.CreatedAt.IsZero() {
		scene.CreatedAt = time.Now().UTC()
	}

	data, err := s.readAll()
	if err != nil {
		return err
	}
	data[scene.Name] = scene
	return s.writeAll(data)
}

func (s *FileStore) Delete(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("scene name is required")
	}
	data, err := s.readAll()
	if err != nil {
		return err
	}
	if _, ok := data[name]; !ok {
		return nil
	}
	delete(data, name)
	return s.writeAll(data)
}

type fileFormat struct {
	Scenes map[string]Scene `json:"scenes"`
}

func (s *FileStore) readAll() (map[string]Scene, error) {
	var ff fileFormat
	if err := jsonfile.Read(s.path, &ff, 0); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]Scene{}, nil
		}
		return nil, err
	}
	if ff.Scenes == nil {
		ff.Scenes = map[string]Scene{}
	}
	return ff.Scenes, nil
}

func (s *FileStore) writeAll(data map[string]Scene) error {
	return jsonfile.Write(s.path, fileFormat{Scenes: data}, "  ")
}
