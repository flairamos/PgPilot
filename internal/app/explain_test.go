package app

import (
	"strings"
	"testing"

	"github.com/pgpilot/pgpilot/internal/driver"
)

func TestValidateExplainSQL(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		ok   bool
	}{
		{"single select", "SELECT 1", true},
		{"single with semicolon", "SELECT 1;", true},
		{"trimmed", "  \n SELECT 1 \n", true},
		{"empty", "   ", false},
		{"two statements", "SELECT 1; SELECT 2", false},
		{"dollar quote", "CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateExplainSQL(c.sql)
			if c.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !c.ok {
				if err == nil {
					t.Fatal("want error, got nil")
				}
				info, isInfo := err.(*driver.ErrorInfo)
				if !isInfo || info.Kind != "syntax" {
					t.Fatalf("want syntax ErrorInfo, got %#v", err)
				}
			}
		})
	}
}

func TestValidateExplainSQLEmptyMessage(t *testing.T) {
	err := validateExplainSQL("")
	if err == nil || !strings.Contains(err.Error(), "一条 SQL") {
		t.Fatalf("unexpected error: %v", err)
	}
}
