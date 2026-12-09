package postgres

import "testing"

func TestBindUsesNumberedPlaceholders(t *testing.T) {
	const query = "INSERT INTO dbchange.groups(group_id,baseline) VALUES(?,?)"
	const want = "INSERT INTO dbchange.groups(group_id,baseline) VALUES($1,$2)"
	if got := (Driver{}).Bind(query); got != want {
		t.Fatalf("Bind = %s, want %s", got, want)
	}
	if _, err := (Driver{}).Open("sqlite:///tmp/billing.db"); err == nil {
		t.Fatal("accepted the wrong connection scheme")
	}
}
