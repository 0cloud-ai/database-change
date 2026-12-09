package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/0cloud-ai/database-change/internal/model"
)

type Script struct {
	Path       string
	SHA        string
	Text       string
	Statements []model.Statement
	Effects    []*model.Effect
}

type Change struct {
	Version int64
	Name    string
	Up      Script
	Down    Script
	After   model.Schema
}

type Group struct {
	ID      string
	Dialect model.Dialect
	Changes []Change
	Target  model.Schema
	Owned   []model.Name
}

var filename = regexp.MustCompile("^([0-9]+)_([a-z][a-z0-9_]*)\\.(up|down)\\.sql$")

func Dialect(fsys fs.FS, dir string) (model.Dialect, error) {
	file, err := fsys.Open(path.Join(dir, "group.json"))
	if errors.Is(err, fs.ErrNotExist) {
		file, err = fsys.Open(path.Join(dir, "collection.json"))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return model.Postgres, nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	cfg := struct {
		Dialect model.Dialect `json:"dialect"`
	}{Dialect: model.Postgres}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return "", fmt.Errorf("group configuration: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return "", errors.New("group configuration must contain one JSON object")
	}
	if !cfg.Dialect.Valid() {
		return "", fmt.Errorf("unsupported SQL dialect %q", cfg.Dialect)
	}
	return cfg.Dialect, nil
}

func pathInfo(fsys fs.FS, p string) (bool, error) {
	info, err := fs.Stat(fsys, p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case !info.IsDir():
		return false, fmt.Errorf("%s must be a directory", p)
	default:
		return true, nil
	}
}

func markers(fsys fs.FS, dir string) (bool, error) {
	changes, err := pathInfo(fsys, path.Join(dir, "changes"))
	if err != nil {
		return false, err
	}
	ddl, err := pathInfo(fsys, path.Join(dir, "ddl"))
	return changes || ddl, err
}

// Discover resolves either a group directory or a root of immediate group directories.
func Discover(fsys fs.FS, dir string) ([]string, bool, error) {
	root, err := markers(fsys, dir)
	if err != nil {
		return nil, false, err
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, false, err
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() || root && (entry.Name() == "changes" || entry.Name() == "ddl") {
			continue
		}
		child := path.Join(dir, entry.Name())
		has, err := markers(fsys, child)
		if err != nil {
			return nil, false, err
		}
		if has {
			dirs = append(dirs, child)
		}
	}
	if root {
		if len(dirs) > 0 {
			return nil, false, errors.New("a group directory also contains child groups")
		}
		return []string{dir}, false, nil
	}
	if len(dirs) == 0 {
		return nil, false, fmt.Errorf("no migration group found under %s", dir)
	}
	return dirs, true, nil
}

func ReadDir(fsys fs.FS, dir string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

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

func Load(ctx context.Context, fsys fs.FS, dir string) (*Group, error) {
	id := path.Base(dir)
	if !model.Identifier(id) {
		return nil, fmt.Errorf("invalid group directory %q", dir)
	}
	dialect, err := Dialect(fsys, dir)
	if err != nil {
		return nil, err
	}
	target, err := Snapshot(fsys, dir, dialect)
	if err != nil {
		return nil, err
	}
	changes, err := Changes(fsys, dir, dialect)
	if err != nil {
		return nil, err
	}
	current, names, err := Replay(ctx, dialect, changes)
	if err != nil {
		return nil, err
	}
	if err := current.Diff(target); err != nil {
		return nil, fmt.Errorf("changes and ddl disagree: %w", err)
	}
	return &Group{id, dialect, changes, target, names}, nil
}

func Replay(ctx context.Context, dialect model.Dialect, changes []Change) (model.Schema, []model.Name, error) {
	current := model.Schema{}
	owned := map[model.Name]bool{}
	apply := func(schema model.Schema, script *Script, up bool) error {
		script.Effects = make([]*model.Effect, 0, len(script.Statements))
		data := 0
		for _, stmt := range script.Statements {
			if err := ctx.Err(); err != nil {
				return err
			}
			effect, err := schema.Apply(dialect, stmt)
			if err != nil {
				return fmt.Errorf("%s: %w", script.Path, err)
			}
			script.Effects = append(script.Effects, effect)
			if effect != nil {
				data++
				if effect.Insert != up {
					return fmt.Errorf("%s:%d: data operation must be a reversible up insert or down delete", script.Path, stmt.Line)
				}
			}
			for name := range schema {
				if !up && !owned[name] {
					return fmt.Errorf("%s:%d: rollback introduces unmanaged table %s", script.Path, stmt.Line, name)
				}
				owned[name] = true
			}
		}
		if dialect == model.MySQL && data != 0 && data != len(script.Statements) {
			return fmt.Errorf("%s: separate MySQL DDL and data changes into different versions", script.Path)
		}
		return schema.CheckReferences()
	}
	for i := range changes {
		c := &changes[i]
		if err := apply(current, &c.Up, true); err != nil {
			return nil, nil, err
		}
		c.After = current.Clone()
	}
	for i, c := range changes {
		rollback := c.After.Clone()
		if err := apply(rollback, &changes[i].Down, false); err != nil {
			return nil, nil, err
		}
		before := model.Schema{}
		if i > 0 {
			before = changes[i-1].After
		}
		if err := rollback.Diff(before); err != nil {
			return nil, nil, fmt.Errorf("%s does not restore the preceding schema: %w", c.Down.Path, err)
		}
		up := compact(c.Up.Effects)
		down := compact(changes[i].Down.Effects)
		if len(up) != len(down) {
			return nil, nil, fmt.Errorf("migration %d has unequal numbers of forward and reverse data operations", c.Version)
		}
		for i, effect := range up {
			if !effect.Opposite(down[len(down)-1-i]) {
				return nil, nil, fmt.Errorf("migration %d has non-inverse DML on %s", c.Version, effect.Table)
			}
		}
	}
	names := make([]model.Name, 0, len(owned))
	for n := range owned {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b model.Name) int { return strings.Compare(a.String(), b.String()) })
	return current, names, nil
}

func compact(effects []*model.Effect) []*model.Effect {
	var out []*model.Effect
	for _, effect := range effects {
		if effect != nil {
			out = append(out, effect)
		}
	}
	return out
}
