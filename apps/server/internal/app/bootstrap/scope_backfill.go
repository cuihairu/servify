package bootstrap

import (
	"fmt"

	"gorm.io/gorm"
)

// V1.0 convergence B2-4 (docs/v1-convergence-plan.md §9.4/§10 P2): backfill tenant_id/workspace_id on core business tables —
// default workspace semantics. Rows written by historical versions
// may carry empty scope (created before tenant filtering was wired, or written without tenant context); after backfill
// these rows get definite ownership and can be hit by default tenant/workspace filtered queries.
//
// Two execution paths; the table list must stay identical:
//   - PostgreSQL：migrations/000017_scope_backfill.up.sql（versioned SQL）；
//   - sqlite / AutoMigrate path: BackfillDefaultScope (this file; runs at startup and
//     during cmd/migrate -auto-migrate).
//
// Idempotent: only touches NULL/'' rows; reruns make zero changes; an empty DB is a natural no-op (both the empty and
// existing states are runnable). tenant_id and workspace_id are backfilled independently, preserving
// already-present scope values (e.g. a row missing only workspace does not get its tenant rewritten).

// DefaultScopeTenantID / DefaultScopeWorkspaceID are the backfill target values (default
// workspace semantics, consistent with plan §9.4).
const (
	DefaultScopeTenantID    = "default"
	DefaultScopeWorkspaceID = "default"
)

// ScopeBackfillTables lists the core business tables covered by the backfill (plan §10 P2 scope:
// conversation / ticket / customer / knowledge / routing). Only tables that actually
// carry scope columns are included: ticket_comments/ticket_files have no tenant_id/workspace_id
// (their scope travels via the owning ticket), so they are not listed.
var ScopeBackfillTables = []string{
	// conversation
	"sessions",
	"messages",
	"conversation_events",
	// ticket
	"tickets",
	// customer
	"customers",
	// knowledge (document table)
	"knowledge_docs",
	// routing
	"transfer_records",
	"waiting_records",
	"routing_assignments",
}

// BackfillDefaultScope fills default tenant/workspace for existing rows whose scope fields are empty.
// Returns the changed row count per table (both columns summed); all zeros on an empty DB.
func BackfillDefaultScope(db *gorm.DB) (map[string]int64, error) {
	result := make(map[string]int64, len(ScopeBackfillTables))
	if db == nil {
		return result, nil
	}
	for _, table := range ScopeBackfillTables {
		var total int64
		for _, column := range []string{"tenant_id", "workspace_id"} {
			value := DefaultScopeTenantID
			if column == "workspace_id" {
				value = DefaultScopeWorkspaceID
			}
			res := db.Table(table).
				Where(fmt.Sprintf("%s IS NULL OR %s = ''", column, column)).
				Update(column, value)
			if res.Error != nil {
				return nil, fmt.Errorf("backfill %s.%s: %w", table, column, res.Error)
			}
			total += res.RowsAffected
		}
		result[table] = total
	}
	return result, nil
}

// sumScopeBackfillCounts sums the changed row counts across tables (for logging).
func sumScopeBackfillCounts(counts map[string]int64) int64 {
	var total int64
	for _, n := range counts {
		total += n
	}
	return total
}
