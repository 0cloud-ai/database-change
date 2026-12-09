package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/0cloud-ai/database-change"
	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
	"github.com/gofrs/flock"
)

func lockDirectory(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, ".dbchange.lock"))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	acquired, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, errors.New("could not lock the migration directory")
	}
	return func() { _ = lock.Unlock() }, nil
}

func create(ctx context.Context, dir, name string, requested int64) (int64, error) {
	if !model.Identifier(name) || !model.Identifier(filepath.Base(dir)) {
		return 0, usageError("group and migration names must be lowercase identifiers")
	}
	unlock, err := lockDirectory(ctx, dir)
	if err != nil {
		return 0, err
	}
	defer unlock()
	latest, err := source.Versions(os.DirFS(dir), ".")
	if err != nil {
		return 0, err
	}
	if requested == 0 {
		requested, err = dbchange.ParseVersion(time.Now().UTC().Format("20060102150405"))
		if err != nil {
			return 0, err
		}
	}
	if requested <= latest {
		return 0, errors.New("choose a version greater than all existing versions")
	}
	stem := fmt.Sprintf("changes/%d_%s", requested, name)
	err = publish(dir, map[string][]byte{
		stem + ".up.sql":   []byte("-- Add the forward migration here.\n"),
		stem + ".down.sql": []byte("-- Add its inverse migration here.\n"),
	})
	return requested, err
}

func initGroup(ctx context.Context, db *sql.DB, dialect model.Dialect, dir string, tables []string) error {
	id := filepath.Base(dir)
	if !model.Identifier(id) {
		return usageError("group directory must be a lowercase identifier")
	}
	temporary, err := os.MkdirTemp("", "dbchange-init-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	staging := filepath.Join(temporary, id)
	if err = os.Mkdir(staging, 0755); err != nil {
		return err
	}
	config, err := json.MarshalIndent(map[string]model.Dialect{"dialect": dialect}, "", "  ")
	if err != nil {
		return err
	}
	config = append(config, '\n')
	if err = os.WriteFile(filepath.Join(staging, "group.json"), config, 0644); err != nil {
		return err
	}
	r, err := dbchange.New(os.DirFS(temporary), db, dbchange.Options{Dir: id})
	if err != nil {
		return err
	}
	snapshot, err := r.Inspect(ctx, tables)
	if err != nil {
		return err
	}
	files := map[string][]byte{}
	var create, indexes, foreign []string
	schema := model.Schema{}
	for _, t := range snapshot.Tables {
		table, index, keys := dialect.TableSQL(t)
		create = append(create, table)
		indexes = append(indexes, index...)
		foreign = append(foreign, keys...)
		local := append([]string{table}, index...)
		local = append(local, keys...)
		files["ddl/"+t.Name.String()+".sql"] = []byte(strings.Join(local, "\n") + "\n")
		schema[t.Name] = t
	}
	up := append(append(create, indexes...), foreign...)
	down, err := dialect.DropSQL(schema)
	if err != nil {
		return err
	}
	files["changes/0001_baseline.up.sql"] = []byte(strings.Join(up, "\n") + "\n")
	files["changes/0001_baseline.down.sql"] = []byte(strings.Join(down, "\n") + "\n")
	if err := publish(staging, files); err != nil {
		return err
	}
	if err := r.Validate(ctx); err != nil {
		return fmt.Errorf("generated baseline failed offline validation: %w", err)
	}

	unlock, err := lockDirectory(ctx, dir)
	if err != nil {
		return err
	}
	defer unlock()
	fsys := os.DirFS(dir)
	configExists := false
	for _, p := range []string{"group.json", "collection.json"} {
		_, err := fs.Stat(fsys, p)
		if err == nil {
			configExists = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if configExists {
		existing, err := source.Dialect(fsys, ".")
		if err != nil {
			return err
		}
		if existing != dialect {
			return errors.New("the export dialect differs from the existing group configuration")
		}
	} else if dialect != model.Postgres {
		files["group.json"] = config
	}
	for _, p := range []string{"changes", "ddl"} {
		entries, err := source.ReadDir(fsys, p)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".sql") {
				return errors.New("init requires a group without existing migration files")
			}
		}
	}
	return publish(dir, files)
}

func publish(dir string, files map[string][]byte) error {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	var created []string
	for _, name := range names {
		p := filepath.Join(dir, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(p), 0755)
		var file *os.File
		if err == nil {
			file, err = os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		}
		if err == nil {
			created = append(created, p)
			_, err = file.Write(files[name])
			err = errors.Join(err, file.Close())
		}
		if err != nil {
			for _, p := range created {
				err = errors.Join(err, os.Remove(p))
			}
			return err
		}
	}
	return nil
}
