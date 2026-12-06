package oidclab

import (
	"context"
	"testing"
	"time"
)

func TestReplicaDeliveryAppliesOnlyEnrolledCommittedVersion(t *testing.T) {
	target, control := sessionKey{id: "target"}, sessionKey{id: "control"}
	at := time.Now().UTC()
	local := map[sessionKey]storedSession{target: {run: "target"}, control: {run: "control"}}
	stored := map[sessionKey]storedSession{target: {run: "target", invalidated: at}, control: {run: "control", invalidated: at}}
	if installCommittedSession(local, stored, "target", at.Add(time.Second)) || !local[target].invalidated.IsZero() {
		t.Fatal("an unconfirmed notification changed local state")
	}
	if installCommittedSession(local, map[sessionKey]storedSession{{id: "unknown"}: stored[target]}, "target", at) {
		t.Fatal("an unenrolled session changed local state")
	}
	if !installCommittedSession(local, stored, "target", at) || !local[target].invalidated.Equal(at) || !local[control].invalidated.IsZero() {
		t.Fatal("delivery did not apply exactly its enrolled session and version")
	}
}

func TestReplicaBarrierRequiresReleaseAndRespectsCancellation(t *testing.T) {
	gate := make(chan struct{})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if awaitReplicaRelease(canceled, gate) {
		t.Fatal("an unreleased canceled delivery crossed the barrier")
	}
	close(gate)
	if !awaitReplicaRelease(t.Context(), gate) || awaitReplicaRelease(canceled, gate) {
		t.Fatal("only an active delivery may cross the released barrier")
	}
}

func TestReplicaWindowRequiresIndependentMonotoneObservations(t *testing.T) {
	sample := func(id int, outcome, reason string, effect *bool) Checkpoint {
		return Checkpoint{ID: id, Probes: map[string][]Probe{"target": {{Decision: Decision{Outcome: outcome, Reason: reason}, Effect: effect}}}}
	}
	yes, no := true, false
	success := sample(0, allowed, "signature_and_restored_session_valid", &yes)
	stale := sample(1, allowed, "signature_and_restored_session_valid", &yes)
	confirm := sample(2, denied, "durable_session_invalidated", &no)
	if bounds, ok := observedReplicaWindow([]Checkpoint{success, stale, confirm}); !ok || bounds.LastSuccess.ID != 1 || bounds.FirstDenial.ID != 2 {
		t.Fatal("bounds lost the committed effect observed during the hold")
	}
	for _, missing := range []Checkpoint{
		sample(1, unavailable, "resource_process_unavailable", &no),
		sample(1, denied, "durable_session_invalidated", nil),
		sample(1, denied, "local_signature_or_claims_invalid", &no),
	} {
		if _, ok := observedReplicaWindow([]Checkpoint{success, missing, confirm}); ok {
			t.Fatal("missing or unrelated evidence produced a confirmed boundary")
		}
	}
	if _, ok := observedReplicaWindow([]Checkpoint{success, confirm, stale}); ok {
		t.Fatal("nonmonotone effects produced a transition bound")
	}
}
