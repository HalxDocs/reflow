package temporal

import (
	"context"
	"testing"

	"go.temporal.io/sdk/testsuite"

	"github.com/HalxDocs/reflow/internal/checkpoint"
	"github.com/HalxDocs/reflow/internal/connectors"
	memoryconn "github.com/HalxDocs/reflow/internal/connectors/memory"
	"github.com/HalxDocs/reflow/internal/jobs"
)

// hwSource wraps the memory source: its Plan reports a fixed high-water key
// (simulating rows inserted after planning), while ReadBatch delegates to the
// memory source, which honors the bound the factory applied from the spec.
type hwSource struct {
	*memoryconn.Source
	hw string
}

func (s hwSource) Plan(ctx context.Context, spec connectors.ReadSpec) (connectors.Plan, error) {
	p, err := s.Source.Plan(ctx, spec)
	if err != nil {
		return p, err
	}
	// Mimic real sources: only high_water_mark captures a bound.
	if spec.ConsistencyModel == jobs.ConsistencyHighWaterMark {
		hw := s.hw
		p.HighWaterKey = &hw
	}
	return p, nil
}

func highWaterInput(runID string) BackfillInput {
	in := workflowInput(runID, 100)
	in.ConfigSnapshot.ConsistencyModel = jobs.ConsistencyHighWaterMark
	in.ConfigSnapshot.Destination.Table = "customers"
	return in
}

func TestWorkflowHighWaterMarkBoundsReads(t *testing.T) {
	var recs []connectors.Record
	for i := 1; i <= 20; i++ {
		recs = append(recs, connectors.Record{"id": int64(i)})
	}

	run := func(t *testing.T, in BackfillInput) (*memoryconn.Destination, BackfillResult) {
		t.Helper()
		var ts testsuite.WorkflowTestSuite
		env := ts.NewTestWorkflowEnvironment()
		dest := memoryconn.NewDestination("merge_upsert", []string{"id"})
		a := &Activities{Checkpoints: checkpoint.NewMemory(), Runs: newFakeRunsRepo()}
		a.NewSource = func(_ context.Context, _ ConnectionSnapshot, spec connectors.ReadSpec) (connectors.Source, error) {
			src := memoryconn.NewSource(recs, "id", connectors.KeyTypeInteger).
				WithBounds(spec.StartKey, spec.EndKey)
			src.HighWaterKey = spec.HighWaterKey
			return hwSource{Source: src, hw: "10"}, nil
		}
		a.NewDestination = func(_ context.Context, _ ConnectionSnapshot, _ connectors.WriteSpec) (connectors.Destination, error) {
			return dest, nil
		}
		registerWorkflowActivities(env, a)
		env.ExecuteWorkflow(BackfillWorkflowName, in)
		if !env.IsWorkflowCompleted() {
			t.Fatal("workflow not completed")
		}
		if err := env.GetWorkflowError(); err != nil {
			t.Fatalf("workflow error: %v", err)
		}
		var result BackfillResult
		if err := env.GetWorkflowResult(&result); err != nil {
			t.Fatal(err)
		}
		return dest, result
	}

	// high_water_mark: Plan reports key 10 as the bound; records 11..20
	// (inserted after planning) must be excluded from the run.
	dest, result := run(t, highWaterInput("run-hw"))
	if result.Status != "completed" {
		t.Fatalf("status %q", result.Status)
	}
	if result.SourceCount != 10 || result.DestinationCount != 10 {
		t.Fatalf("counts source=%d dest=%d, want 10/10", result.SourceCount, result.DestinationCount)
	}
	if result.CheckpointPosition != "10" {
		t.Fatalf("checkpoint %q, want 10", result.CheckpointPosition)
	}
	if dest.MergedCount() != 10 {
		t.Fatalf("merged %d, want 10", dest.MergedCount())
	}

	// Control: same source, immutable_range — no bound, all 20 rows flow.
	in := workflowInput("run-imm", 100)
	in.ConfigSnapshot.ConsistencyModel = jobs.ConsistencyImmutableRange
	dest, result = run(t, in)
	if result.SourceCount != 20 || dest.MergedCount() != 20 {
		t.Fatalf("immutable control source=%d merged=%d, want 20/20", result.SourceCount, dest.MergedCount())
	}
}
