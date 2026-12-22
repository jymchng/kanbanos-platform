package automation

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

// RoutingAuditCSV renders the filtered audit as a downloadable CSV. The
// before/after snapshots stay JSON so the diff is machine-readable too.
func RoutingAuditCSV(entries []dautomation.RoutingAudit) []byte {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	_ = writer.Write([]string{
		"id", "tenant_id", "automation_id", "actor_id", "actor_type",
		"changed_at", "before", "after",
	})
	for _, entry := range entries {
		before, _ := json.Marshal(entry.Before)
		after, _ := json.Marshal(entry.After)
		_ = writer.Write([]string{
			entry.ID, entry.TenantID, entry.AutomationID, entry.ActorID, entry.ActorType,
			entry.ChangedAt.UTC().Format(time.RFC3339), string(before), string(after),
		})
	}
	writer.Flush()
	return buf.Bytes()
}

// RoutingExportFilename is the download name for one automation and format.
func RoutingExportFilename(automationID, format string) string {
	return "routing-audit-" + automationID + "." + format
}
