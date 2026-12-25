// Package testdb holds the deployed-database guard shared by every test
// package that writes to a real PostgreSQL.
package testdb

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

// deployedURL is the long-lived database the dev stack uses. Tests must never
// write to it: they create cards, tenants and boards.
const deployedURL = "postgres://kanbanos:kanbanos@127.0.0.1:5432/kanbanos?sslmode=disable"

// URL returns the explicit database (DATABASE_URL) the calling test may use.
// It refuses the deployed database (by name) unless the caller deliberately
// overrides the guard, and it never silently falls back to it.
func URL(tb testing.TB) string {
	tb.Helper()
	raw := os.Getenv("DATABASE_URL")
	allowDeployed := os.Getenv("KANBANOS_ALLOW_DEPLOYED_DB") == "1"
	if raw == "" {
		if allowDeployed {
			return deployedURL
		}
		tb.Fatalf("DATABASE_URL is required for integration tests; point it at a throwaway database "+
			"(the default %q is the deployed database). Set KANBANOS_ALLOW_DEPLOYED_DB=1 only when that database is disposable.",
			deployedURL)
	}
	if !allowDeployed && databaseName(raw) == "kanbanos" {
		tb.Fatalf("refusing DATABASE_URL %q: it points at the deployed %q database; use a throwaway database "+
			"or set KANBANOS_ALLOW_DEPLOYED_DB=1 when it is disposable", raw, "kanbanos")
	}
	return raw
}

// databaseName extracts the database path from a PostgreSQL URL.
func databaseName(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(parsed.Path, "/")
}
