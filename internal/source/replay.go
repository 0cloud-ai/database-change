package source

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/0cloud-ai/database-change/internal/model"
)

func Load(ctx context.Context, fsys fs.FS, dir string) (*Group, error) {
	id := path.Base(dir)
	if !model.Identifier(id) {
		return nil, fmt.Errorf("invalid group directory %q", dir)
	}
	config, err := ReadConfig(fsys, dir)
	if err != nil {
		return nil, err
	}
	target, err := Snapshot(fsys, dir, config.Dialect)
	if err != nil {
		return nil, err
	}
	changes, err := Changes(fsys, dir, config.Dialect)
	if err != nil {
		return nil, err
	}
	current, names, err := Replay(ctx, config, changes)
	if err != nil {
		return nil, err
	}
	if err := current.Diff(target); err != nil {
		return nil, fmt.Errorf("changes and ddl disagree: %w", err)
	}
	return &Group{ID: id, Config: config, Changes: changes, Target: target, Owned: names}, nil
}

func Replay(ctx context.Context, config Config, changes []Change) (model.Schema, []model.Name, error) {
	current := model.Schema{}
	owned := map[model.Name]bool{}
	apply := func(schema model.Schema, script *Script, up bool) error {
		script.Effects = make([]*model.Effect, 0, len(script.Statements))
		data := 0
		for _, stmt := range script.Statements {
			if err := ctx.Err(); err != nil {
				return err
			}
			if config.DisableDML && !stmt.IsDDL() {
				return fmt.Errorf("%s:%d: disableDml allows only DDL", script.Path, stmt.Line)
			}
			effect, err := schema.Apply(config.Dialect, stmt)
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
		if config.Dialect == model.MySQL && data != 0 && data != len(script.Statements) {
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
