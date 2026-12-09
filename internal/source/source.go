// Package source reads and validates migration groups from an fs.FS.
package source

import "github.com/0cloud-ai/database-change/internal/model"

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
	ID string
	Config
	Changes []Change
	Target  model.Schema
	Owned   []model.Name
}
