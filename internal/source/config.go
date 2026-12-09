package source

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"

	"github.com/0cloud-ai/database-change/internal/model"
)

type Config struct {
	Dialect    model.Dialect `json:"dialect"`
	DisableDML bool          `json:"disableDml,omitempty"`
}

func ReadConfig(fsys fs.FS, dir string) (Config, error) {
	config := &Config{Dialect: model.Postgres}
	file, err := fsys.Open(path.Join(dir, "group.json"))
	if errors.Is(err, fs.ErrNotExist) {
		file, err = fsys.Open(path.Join(dir, "collection.json"))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return *config, nil
	}
	if err != nil {
		return Config{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("group configuration: %w", err)
	}
	if err := decoder.Decode(new(any)); config == nil || !errors.Is(err, io.EOF) {
		return Config{}, errors.New("group configuration must contain one JSON object")
	}
	if !config.Dialect.Valid() {
		return Config{}, fmt.Errorf("unsupported SQL dialect %q", config.Dialect)
	}
	return *config, nil
}

func Dialect(fsys fs.FS, dir string) (model.Dialect, error) {
	config, err := ReadConfig(fsys, dir)
	return config.Dialect, err
}
