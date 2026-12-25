// Command access-report lists who loses which access when roles stop counting
// outside the scope of their membership. Operators run it against the live
// database before upgrading. It only reads: PostgreSQL refuses writes on its
// connection. The output holds names, ids and actions, no card content, email
// addresses or credentials.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
)

func main() {
	// No default: the operator must say which database is read. The value is
	// not a flag default either, because -help would print its password.
	database := flag.String("database", "", "database URL (default: DATABASE_URL)")
	flag.Parse()
	if *database == "" {
		*database = os.Getenv("DATABASE_URL")
	}
	if *database == "" {
		fmt.Fprintln(os.Stderr, "set -database or DATABASE_URL")
		os.Exit(2)
	}
	if err := run(context.Background(), *database, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "access report failed, do not rely on a partial result:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, database string, out io.Writer) error {
	store, err := postgres.New(ctx, database, postgres.ReadOnly())
	if err != nil {
		return err
	}
	defer store.Close()
	repo := postgres.NewPolicyRepo(store)
	checked, lost, err := apppolicy.NewService(repo).AccessReport(ctx, repo)
	if err != nil {
		return err
	}
	return write(out, checked, lost)
}

// write prints one line per resource; tasks and entities that lose the same
// actions share a line.
func write(out io.Writer, checked int, lost []apppolicy.LostAccess) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Access that ends when roles count only inside their membership's scope.\n")
	fmt.Fprintf(&b, "Identities with a workspace, node or board membership: %d\n", checked)
	if len(lost) == 0 {
		b.WriteString("No identity loses access.\n")
	}
	identities, last := 0, ""
	for i := 0; i < len(lost); i++ {
		l := lost[i]
		if l.Identity.ID != last {
			last = l.Identity.ID
			identities++
			fmt.Fprintf(&b, "\n%s %q (%s, %s) in tenant %s\n", l.Identity.Type, l.Identity.Name, l.Identity.ID, l.Identity.Status, l.Identity.TenantID)
		}
		actions := strings.Join(l.Actions, ", ")
		kind, label := l.Resource.Kind, fmt.Sprintf("%q (%s)", l.Resource.Label, l.Resource.Res.ID)
		switch kind {
		case "workspace":
			label = fmt.Sprintf("%q (boards, and cards or entities on no board or node)", l.Resource.Label)
		case "task", "entity":
			labels := []string{l.Resource.Label}
			for i+1 < len(lost) && lost[i+1].Identity.ID == last && lost[i+1].Resource.Kind == kind &&
				strings.Join(lost[i+1].Actions, ", ") == actions {
				i++
				labels = append(labels, lost[i].Resource.Label)
			}
			label = strings.Join(labels, " ")
		}
		fmt.Fprintf(&b, "  %-9s %s: %s\n", kind, label, actions)
	}
	if identities > 0 {
		fmt.Fprintf(&b, "\n%d of %d identities lose access. To keep any of it, grant the role on that scope.\n", identities, checked)
	}
	_, err := io.WriteString(out, b.String())
	return err
}
