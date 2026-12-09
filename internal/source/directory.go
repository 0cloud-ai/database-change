package source

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
)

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
