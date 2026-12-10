package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

// DownTo replays archived rollback scripts when the deploying image has only the target release's sources.
func (db DB) DownTo(ctx context.Context, g *source.Group, version int64, wait time.Duration) error {
	if version < 0 {
		return errors.New("target version must be non-negative")
	}
	return db.run(ctx, g, wait, func(ctx context.Context, q Queryer, state State) (Selection, error) {
		changes, err := db.PlanDownTo(ctx, q, g, state, version)
		return Selection{Direction: "down", Changes: changes}, err
	})
}

// PlanDownTo selects archived rollback scripts against a verified history prefix.
func (db DB) PlanDownTo(ctx context.Context, q Queryer, g *source.Group, state State, version int64) ([]source.Change, error) {
	if state.Journal != nil {
		return nil, errors.New("resolve interrupted migration before rollback")
	}
	if err := checkHistory(state, g, true); err != nil {
		return nil, err
	}
	if version < state.Baseline {
		return nil, fmt.Errorf("rollback would cross adoption baseline %d", state.Baseline)
	}
	start := 0
	if version > 0 {
		i := slices.IndexFunc(state.Applied, func(h History) bool { return h.Version == version })
		if i < 0 || i >= len(g.Changes) {
			return nil, errors.New("target version must be applied and present in the local group")
		}
		start = i + 1
	}
	if start == len(state.Applied) {
		return nil, nil
	}
	changes := make([]source.Change, 0, len(state.Applied))
	for _, record := range state.Applied {
		up, err := archived(g.Dialect, record.Version, "up", record.UpSQL, record.UpSHA)
		if err != nil {
			return nil, err
		}
		down, err := archived(g.Dialect, record.Version, "down", record.DownSQL, record.DownSHA)
		if err != nil {
			return nil, err
		}
		changes = append(changes, source.Change{Version: record.Version, Name: record.Name, Up: up, Down: down})
	}
	_, owned, err := source.Replay(ctx, g.Config, changes)
	if err != nil {
		return nil, fmt.Errorf("validate migration archive: %w", err)
	}
	recovered := *g
	recovered.Owned = owned
	if err = db.checkOwners(ctx, q, &recovered, true); err != nil {
		return nil, err
	}
	if err := db.checkOwners(ctx, q, g, false); err != nil {
		return nil, err
	}
	selected := changes[start:]
	slices.Reverse(selected)
	return selected, nil
}

func archived(d model.Dialect, version int64, direction, text, sha string) (source.Script, error) {
	sum := sha256.Sum256([]byte(text))
	if hex.EncodeToString(sum[:]) != sha {
		return source.Script{}, fmt.Errorf("archive checksum mismatch for %d %s", version, direction)
	}
	statements, err := model.Parse(d, text)
	if err != nil {
		return source.Script{}, err
	}
	if len(statements) == 0 {
		return source.Script{}, errors.New("empty archived script")
	}
	return source.Script{Path: fmt.Sprintf("archive/%d.%s.sql", version, direction), SHA: sha, Text: text, Statements: statements}, nil
}
