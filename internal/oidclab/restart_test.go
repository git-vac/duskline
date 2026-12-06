package oidclab

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRestartResourceWithholdsEffectsUntilRecovery(t *testing.T) {
	ctx := t.Context()
	resource := restartResource{}
	req := resourceRequest{Op: "probe", Token: "unread-before-recovery"}
	if got := resource.probe(ctx, req); got.Decision.Outcome != unavailable || got.Decision.Reason != "session_recovery_unavailable" {
		t.Fatalf("startup returned %+v", got.Decision)
	}
	resource.sessions = map[sessionKey]storedSession{{id: "previous-session"}: {run: "previous-run"}}
	if got := resource.recover(ctx, resourceRequest{Provider: "invalid-fixture-origin"}); got.ReadyAt != nil || got.Problem == "" {
		t.Fatal("failed recovery reported readiness")
	}
	if got := resource.probe(ctx, req); got.Decision.Outcome != unavailable || got.Decision.Reason != "session_recovery_unavailable" {
		t.Fatalf("failed recovery kept serving from prior state: %+v", got.Decision)
	}
}

func TestRestartStorePreservesTargetAndRequiresCompleteState(t *testing.T) {
	dbURL := os.Getenv("DUSKLINE_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("DUSKLINE_TEST_DATABASE_URL is required for PostgreSQL integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	writer, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal("invalid test writer configuration")
	}
	defer writer.Close()
	reader, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal("invalid test reader configuration")
	}
	defer reader.Close()
	cohort := RunPrefix + "restart-test-" + strings.ToLower(rand.Text())
	issuer := "http://127.0.0.1:8080/realms/fixture"
	target, control := sessionKey{issuer, "target", "session-a"}, sessionKey{issuer, "control", "session-b"}
	if err := prepareResource(ctx, writer, cohort); err != nil {
		t.Fatal("could not prepare test schema")
	}
	store := restartStore{db: writer, cohort: cohort}
	if err := store.seed(ctx, []enrolledSubject{{run: cohort + "-target", key: target}, {run: cohort + "-control", key: control}}); err != nil {
		t.Fatal("could not seed test state")
	}
	state := restartStore{db: reader, cohort: cohort}
	before, err := state.load(ctx, issuer)
	if err != nil || !before[target].invalidated.IsZero() || !before[control].invalidated.IsZero() {
		t.Fatal("expected both subjects to start active")
	}
	if _, err := store.invalidate(ctx, sessionKey{issuer, control.subject, target.id}); err == nil {
		t.Fatal("accepted an invalidation that crossed session bindings")
	}
	first, err := store.invalidate(ctx, target)
	if err != nil || first.CommitAck.IsZero() {
		t.Fatal("target invalidation did not commit")
	}
	second, err := store.invalidate(ctx, target)
	if err != nil || !first.RecordedAt.Equal(second.RecordedAt) {
		t.Fatal("duplicate invalidation changed durable state")
	}
	after, err := state.load(ctx, issuer)
	if err != nil || !after[target].invalidated.Equal(first.RecordedAt) || !after[control].invalidated.IsZero() {
		t.Fatal("independent reader did not observe target-only invalidation")
	}
	if _, err := writer.Exec(ctx, `DELETE FROM duskline.oidc_restart_sessions WHERE cohort = $1 AND run_id = $2`, cohort, cohort+"-control"); err != nil {
		t.Fatal("could not exercise the missing-session case")
	}
	if partial, err := state.load(ctx, issuer); err == nil || partial != nil {
		t.Fatal("partial database state was published as ready")
	}
}
