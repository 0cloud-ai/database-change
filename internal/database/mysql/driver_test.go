package mysql

import "testing"

func TestParseDSN(t *testing.T) {
	conf, err := parseDSN("mysql://operator:p%40ss@[::1]/billing?tls=true")
	if err != nil {
		t.Fatal(err)
	}
	if conf.User != "operator" || conf.Passwd != "p@ss" || conf.Addr != "[::1]:3306" || conf.DBName != "billing" || conf.TLSConfig != "true" || !conf.ParseTime {
		t.Fatal("MySQL URL lost its connection options")
	}
	for _, dsn := range []string{
		"mysql://operator@localhost/",
		"mysql://operator@localhost/billing?multiStatements=true",
		"mysql://operator@localhost/billing?tls=true&tls=false",
		"operator@tcp(localhost:3306)/billing?multiStatements=true",
		"operator@tcp(localhost:3306)/billing?foreign_key_checks=0",
	} {
		if _, err := parseDSN(dsn); err == nil {
			t.Fatalf("accepted invalid or unsupported DSN %s", dsn)
		}
	}
}
