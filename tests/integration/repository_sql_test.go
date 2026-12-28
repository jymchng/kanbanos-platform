package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestRepositorySQLIsAcceptedByPostgres calls every exported repository method
// once with placeholder arguments, inside a transaction that is rolled back,
// and fails when the server rejects a statement as malformed: SQLSTATE class
// 42 (unknown column, no such operator, syntax error). Data errors are
// expected with placeholders and ignored. It is a smoke test for SQL that no
// other test runs, not a behavior test: a method that stops at "not found"
// does not reach its later statements.
func TestRepositorySQLIsAcceptedByPostgres(t *testing.T) {
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	errRollback := errors.New("roll back")
	for _, repo := range repositories(store) {
		value := reflect.ValueOf(repo)
		for i := range value.NumMethod() {
			method := value.Type().Method(i)
			name := value.Type().Elem().Name() + "." + method.Name
			call := value.Method(i)
			if call.Type().NumIn() == 0 || call.Type().In(0) != reflect.TypeFor[context.Context]() {
				continue
			}
			t.Run(name, func(t *testing.T) {
				recorder.take()
				err := store.InTx(ctx, func(txCtx context.Context) error {
					args := []reflect.Value{reflect.ValueOf(txCtx)}
					for n := 1; n < call.Type().NumIn(); n++ {
						args = append(args, placeholder(call.Type().In(n), 0))
					}
					if call.Type().IsVariadic() {
						call.CallSlice(args)
					} else {
						call.Call(args)
					}
					return errRollback
				})
				if !errors.Is(err, errRollback) {
					t.Fatalf("transaction: %v", err)
				}
				statements := 0
				for _, q := range recorder.take() {
					if q.sql == "begin" || q.sql == "rollback" {
						continue
					}
					statements++
					var pgErr *pgconn.PgError
					if errors.As(q.err, &pgErr) && strings.HasPrefix(pgErr.Code, "42") {
						t.Errorf("%s (SQLSTATE %s) in:\n%s", pgErr.Message, pgErr.Code, q.sql)
					}
				}
				if statements == 0 {
					t.Log("no statement reached the database")
				}
			})
		}
	}
}

// repositories returns one of every repository.
func repositories(store *postgres.Store) []any {
	return []any{
		postgres.NewActivityRepo(store), postgres.NewAgentEventRepo(store), postgres.NewAgentMessageRepo(store),
		postgres.NewAgentRepo(store), postgres.NewAnalyticsRepo(store), postgres.NewAutomationRepo(store),
		postgres.NewNotificationRepo(store), postgres.NewAuditRepo(store), postgres.NewBoardRepo(store),
		postgres.NewConfigRepo(store), postgres.NewCycleRepo(store), postgres.NewEntityRepo(store), postgres.NewEventStepRepo(store),
		postgres.NewFeatureFlagRepo(store), postgres.NewHierarchyRepo(store), postgres.NewIdentityRepo(store),
		postgres.NewPolicyRepo(store), postgres.NewSavedSearchRepo(store), postgres.NewTagRepo(store),
		postgres.NewTaskRepo(store), postgres.NewTaskTypeRepo(store), postgres.NewTaskVersionRepo(store),
		postgres.NewTenantRepo(store), postgres.NewWorkflowRepo(store),
	}
}

// placeholder builds a value that lets most statements reach the server:
// every string is a uuid, collections hold one element, times are now.
func placeholder(typ reflect.Type, depth int) reflect.Value {
	value := reflect.New(typ).Elem()
	switch typ {
	case reflect.TypeFor[time.Time]():
		value.Set(reflect.ValueOf(time.Now()))
		return value
	case reflect.TypeFor[json.RawMessage]():
		value.SetBytes([]byte(`{}`))
		return value
	}
	switch typ.Kind() {
	case reflect.String:
		value.SetString(id.NewID())
	case reflect.Int, reflect.Int32, reflect.Int64:
		value.SetInt(1)
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Pointer:
		if depth < 4 {
			value.Set(reflect.New(typ.Elem()))
			value.Elem().Set(placeholder(typ.Elem(), depth+1))
		}
	case reflect.Slice:
		if depth < 4 {
			value.Set(reflect.Append(value, placeholder(typ.Elem(), depth+1)))
		}
	case reflect.Struct:
		for i := range typ.NumField() {
			if typ.Field(i).IsExported() {
				value.Field(i).Set(placeholder(typ.Field(i).Type, depth+1))
			}
		}
	case reflect.Func:
		value.Set(reflect.MakeFunc(typ, func([]reflect.Value) []reflect.Value {
			out := make([]reflect.Value, typ.NumOut())
			for i := range out {
				out[i] = reflect.Zero(typ.Out(i))
			}
			return out
		}))
	case reflect.Interface, reflect.Map, reflect.Uint8, reflect.Float64:
	default:
		panic(fmt.Sprintf("placeholder: unsupported type %s", typ))
	}
	return value
}
