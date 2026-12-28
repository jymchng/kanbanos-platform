package postgres

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// schemaColumns lists every table and column that the migrations create, one
// "table column" per line. TestSchemaListMatchesTheMigrations compares it with a
// migrated database and writes it with UPDATE_SCHEMA_LIST=1.
//
//go:embed schema.txt
var schemaColumns string

// MissingSchema names the tables and columns that this version needs and the
// database lacks. What the database has in addition is fine: during an upgrade
// an old process meets the new schema.
//
// Once nothing is missing it does not ask again, so running the migrations
// clears the problem of a running server.
func (s *Store) MissingSchema(ctx context.Context) ([]string, error) {
	if s.schemaComplete.Load() {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.relname || ' ' || a.attname FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.oid = ANY(SELECT to_regclass(t) FROM unnest($1::text[]) t) AND a.attnum > 0 AND NOT a.attisdropped`, schemaTables())
	if err != nil {
		return nil, wrapQuery(err, "read the schema")
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, wrapQuery(err, "read the schema")
	}
	missing := missingSchema(strings.Split(strings.TrimSpace(schemaColumns), "\n"), found)
	s.schemaComplete.Store(len(missing) == 0)
	return missing, nil
}

func schemaTables() []string {
	var tables []string
	for line := range strings.Lines(schemaColumns) {
		if table, _, _ := strings.Cut(line, " "); !slices.Contains(tables, table) {
			tables = append(tables, table)
		}
	}
	return tables
}

func missingSchema(needed, found []string) []string {
	columns, tables := map[string]bool{}, map[string]bool{}
	for _, line := range found {
		table, _, _ := strings.Cut(line, " ")
		columns[line], tables[table] = true, true
	}
	var missing []string
	for _, line := range needed {
		table, column, _ := strings.Cut(line, " ")
		text := fmt.Sprintf("table %s", table)
		if tables[table] {
			text = fmt.Sprintf("column %s.%s", table, column)
		}
		if !columns[line] && !slices.Contains(missing, text) {
			missing = append(missing, text)
		}
	}
	return missing
}

// SchemaAdvice says what to do about a missing table or column.
const SchemaAdvice = "the database lacks tables or columns that this version needs: run the migrations (cmd/migrate up)"
