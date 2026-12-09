package source

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/0cloud-ai/database-change/internal/model"
)

var filename = regexp.MustCompile("^([0-9]+)_([a-z][a-z0-9_]*)\\.(up|down)\\.sql$")

func loadScript(fsys fs.FS, dialect model.Dialect, p string) (Script, error) {
	info, err := fs.Stat(fsys, p)
	if err != nil {
		return Script{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return Script{}, fmt.Errorf("%s must be a regular SQL file of at most 16 MiB", p)
	}
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return Script{}, err
	}
	statements, err := model.Parse(dialect, string(data))
	if err != nil {
		return Script{}, fmt.Errorf("%s: %w", p, err)
	}
	if len(statements) == 0 {
		return Script{}, fmt.Errorf("%s: empty SQL script", p)
	}
	sum := sha256.Sum256(data)
	return Script{Path: p, SHA: hex.EncodeToString(sum[:]), Text: string(data), Statements: statements}, nil
}

func Versions(fsys fs.FS, dir string) (int64, error) {
	entries, err := ReadDir(fsys, path.Join(dir, "changes"))
	if err != nil {
		return 0, err
	}
	var latest int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		match := filename.FindStringSubmatch(entry.Name())
		if match == nil {
			return 0, fmt.Errorf("invalid migration filename %s", entry.Name())
		}
		v, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil || v < 1 {
			return 0, fmt.Errorf("invalid migration version in %s", entry.Name())
		}
		latest = max(latest, v)
	}
	return latest, nil
}

func Changes(fsys fs.FS, dir string, dialect model.Dialect) ([]Change, error) {
	root := path.Join(dir, "changes")
	entries, err := ReadDir(fsys, root)
	if err != nil {
		return nil, err
	}
	byVersion := map[int64]*Change{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		m := filename.FindStringSubmatch(entry.Name())
		if m == nil || entry.Type()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid migration file %s", entry.Name())
		}
		version, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || version < 1 {
			return nil, fmt.Errorf("invalid migration version in %s", entry.Name())
		}
		c := byVersion[version]
		if c == nil {
			c = &Change{Version: version, Name: m[2]}
			byVersion[version] = c
		}
		script := &c.Up
		if m[3] == "down" {
			script = &c.Down
		}
		if c.Name != m[2] || script.Path != "" {
			return nil, fmt.Errorf("duplicate or mismatched migration %d", version)
		}
		*script, err = loadScript(fsys, dialect, path.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
	}
	changes := make([]Change, 0, len(byVersion))
	for _, c := range byVersion {
		if c.Up.Path == "" || c.Down.Path == "" {
			return nil, fmt.Errorf("migration %d requires an up and down file", c.Version)
		}
		changes = append(changes, *c)
	}
	slices.SortFunc(changes, func(a, b Change) int {
		if a.Version < b.Version {
			return -1
		}
		if a.Version > b.Version {
			return 1
		}
		return 0
	})
	return changes, nil
}

func Snapshot(fsys fs.FS, dir string, d model.Dialect) (model.Schema, error) {
	found, err := markers(fsys, dir)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s needs a ddl or changes directory", dir)
	}
	root := path.Join(dir, "ddl")
	entries, err := ReadDir(fsys, root)
	if err != nil {
		return nil, err
	}
	tables := make(map[model.Name][]model.Statement)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		name, err := d.Name(strings.Split(strings.TrimSuffix(entry.Name(), ".sql"), ".")...)
		if err != nil || tables[name] != nil || entry.Type()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid or duplicate DDL file %s", entry.Name())
		}
		script, err := loadScript(fsys, d, path.Join(root, entry.Name()))
		if err != nil {
			return nil, err
		}
		tables[name] = script.Statements
	}
	return model.ReadSnapshot(d, tables)
}
