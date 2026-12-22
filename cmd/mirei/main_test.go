package main

import (
	"strings"
	"testing"
)

func TestRunMissingMySQLDSN(t *testing.T) {
	t.Setenv("MYSQL_DSN", "")
	if err := run(); err == nil || !strings.Contains(err.Error(), "MYSQL_DSN") {
		t.Fatalf("run() error = %v, want error mentioning MYSQL_DSN", err)
	}
}
