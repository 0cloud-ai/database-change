package store

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/0cloud-ai/database-change/internal/model"
	"github.com/0cloud-ai/database-change/internal/source"
)

func TestPlanningUsesVersionOrderAndBaseline(t *testing.T) {
	group := &source.Group{Changes: []source.Change{{Version: 1}, {Version: 8}, {Version: 21}}}
	for _, test := range []struct {
		name, direction string
		applied, steps  int
		baseline        int64
		want            []int64
		wantError       string
	}{
		{name: "pending", direction: "up", applied: 1, want: []int64{8, 21}},
		{name: "limit", direction: "up", applied: 1, steps: 1, want: []int64{8}},
		{name: "reverse", direction: "down", applied: 3, steps: 2, baseline: 1, want: []int64{21, 8}},
		{name: "below baseline", direction: "down", applied: 3, steps: 3, baseline: 1, wantError: "baseline"},
		{name: "too many", direction: "down", applied: 1, steps: 2, wantError: "exceed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := State{Applied: make([]History, test.applied), Baseline: test.baseline}
			selected, err := selectChanges(group, state, test.direction, test.steps)
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("expected %q, got %v", test.wantError, err)
				}
				return
			}
			got := make([]int64, 0, len(selected))
			for _, c := range selected {
				got = append(got, c.Version)
			}
			if err != nil || !slices.Equal(got, test.want) {
				t.Fatalf("plan = %v, %v, want %v", got, err, test.want)
			}
		})
	}
}

func TestHistoryRequiresExactAppliedPrefix(t *testing.T) {
	first := source.Change{Version: 1, Name: "initial", Up: source.Script{SHA: "u"}, Down: source.Script{SHA: "d"}}
	third := source.Change{Version: 3, Name: "final", Up: source.Script{SHA: "u3"}, Down: source.Script{SHA: "d3"}}
	group := &source.Group{Changes: []source.Change{first, third, {Version: 7}}}
	state := State{Applied: []History{
		{Version: 1, Name: "initial", UpSHA: "u", DownSHA: "d"},
		{Version: 3, Name: "final", UpSHA: "u3", DownSHA: "d3"},
	}}
	if err := checkPlanHistory(state, group); err != nil {
		t.Fatal(err)
	}
	group.Changes[1].Down.SHA = "edited"
	if err := checkPlanHistory(state, group); err == nil {
		t.Fatal("accepted a changed down file")
	}
	group.Changes[1] = third
	group.Changes = slices.Insert(group.Changes, 1, source.Change{Version: 2, Name: "inserted"})
	if err := checkPlanHistory(state, group); err == nil {
		t.Fatal("accepted a version inserted into applied history")
	}
	group.Changes = []source.Change{first}
	if err := checkHistory(state, group, true); err != nil {
		t.Fatal(err)
	}
	if err := checkPlanHistory(state, group); err == nil {
		t.Fatal("accepted old source for a regular online plan")
	}
	state.Journal = &Journal{Version: 7}
	if err := checkPlanHistory(state, group); err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("journal did not block the plan: %v", err)
	}
}

func TestArchiveVerifiesOriginalBytes(t *testing.T) {
	const sql = "DROP TABLE invoices;\n"
	sum := sha256.Sum256([]byte(sql))
	digest := hex.EncodeToString(sum[:])
	script, err := archived(model.Postgres, 2, "down", sql, digest)
	if err != nil || script.Text != sql || script.Path != "archive/2.down.sql" {
		t.Fatalf("archive = %+v, %v", script, err)
	}
	if _, err := archived(model.Postgres, 2, "down", sql+"-- changed", digest); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("accepted a modified archive: %v", err)
	}
}
