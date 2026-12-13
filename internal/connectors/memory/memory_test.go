package memory

import (
	"errors"
	"fmt"
	"testing"

	"github.com/HalxDocs/reflow/internal/connectors"
)

func intRecs(n int) []connectors.Record {
	var recs []connectors.Record
	for i := 1; i <= n; i++ {
		recs = append(recs, connectors.Record{"id": int64(i), "name": "rec"})
	}
	return recs
}

func TestSourceKeysetPagination(t *testing.T) {
	src := NewSource(intRecs(250), "id", connectors.KeyTypeInteger)
	var got []int64
	cursor := connectors.Cursor{}
	for {
		page, err := src.ReadBatch(t.Context(), cursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) == 0 {
			break
		}
		for _, rec := range page.Records {
			id, _ := rec["id"].(int64)
			got = append(got, id)
		}
		cursor = page.NextCursor
	}
	if len(got) != 250 {
		t.Fatalf("got %d records", len(got))
	}
	for i, v := range got {
		if v != int64(i+1) {
			t.Fatalf("out of order at %d: %d", i, v)
		}
	}
}

func TestDestinationAppendReplaySafe(t *testing.T) {
	d := NewDestination("append", nil)
	batch := connectors.Batch{ID: "b1", SourceCount: 2, Records: []connectors.Record{{"id": 1}, {"id": 2}}}
	if _, err := d.WriteBatch(t.Context(), batch, "b1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteBatch(t.Context(), batch, "b1"); err != nil {
		t.Fatal(err)
	} // retry
	if d.AppendedCount() != 2 {
		t.Fatalf("appended %d; retry duplicated", d.AppendedCount())
	}
	if d.CommittedCount() != 1 {
		t.Fatalf("committed %d", d.CommittedCount())
	}
	recon, _ := d.Reconcile(t.Context(), "b1")
	if !recon.Committed {
		t.Fatal("not reconciled")
	}
	recon, _ = d.Reconcile(t.Context(), "nope")
	if recon.Committed {
		t.Fatal("phantom commit")
	}
}

func TestDestinationMergeUpsertReplaySafe(t *testing.T) {
	d := NewDestination("merge_upsert", []string{"id"})
	b1 := connectors.Batch{ID: "b1", Records: []connectors.Record{{"id": 1, "name": "a"}}}
	if _, err := d.WriteBatch(t.Context(), b1, "b1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteBatch(t.Context(), b1, "b1"); err != nil {
		t.Fatal(err)
	} // retry
	if d.MergedCount() != 1 {
		t.Fatalf("merged %d", d.MergedCount())
	}
}

func TestDestinationMergeUpsertLastWriteWinsWithinBatchReplay(t *testing.T) {
	d := NewDestination("merge_upsert", []string{"id"})
	b := connectors.Batch{ID: "b1", Records: []connectors.Record{{"id": 1, "name": "a"}}}
	_, _ = d.WriteBatch(t.Context(), b, "b1")
	if got := d.Merged["1"]["name"]; got != "a" {
		t.Fatalf("name %v", got)
	}
}

func TestFaultInjectionCommittedButResponseLost(t *testing.T) {
	d := NewDestination("merge_upsert", []string{"id"})
	b := connectors.Batch{ID: "b1", Records: []connectors.Record{{"id": 1}}}
	d.FailAfterCommitOnce["b1"] = true
	_, err := d.WriteBatch(t.Context(), b, "b1")
	if err == nil {
		t.Fatal("expected injected error")
	}
	recon, _ := d.Reconcile(t.Context(), "b1")
	if !recon.Committed {
		t.Fatal("destination should have committed despite lost response")
	}
	// Retry finds replay; no duplicate.
	if _, err := d.WriteBatch(t.Context(), b, "b1"); err != nil {
		t.Fatal(err)
	}
	if d.MergedCount() != 1 {
		t.Fatalf("duplicate after retry; merged=%d", d.MergedCount())
	}
}

func TestDestinationReplacePartitionIsExplicitlyUnsupported(t *testing.T) {
	d := NewDestination("replace_partition", nil)
	b := connectors.Batch{ID: "b1", Records: []connectors.Record{{"id": 1}}}
	_, err := d.WriteBatch(t.Context(), b, "b1")
	if !errors.Is(err, connectors.ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestSourceBoundsExclusiveStartEnd(t *testing.T) {
	start, end := "10", "15"
	src := NewSource(intRecs(20), "id", connectors.KeyTypeInteger).WithBounds(&start, &end)
	b, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Records) != 4 {
		t.Fatalf("bounded records = %d, want 4 (11..14)", len(b.Records))
	}
	if fmt.Sprint(b.Records[0]["id"]) != "11" || fmt.Sprint(b.Records[3]["id"]) != "14" {
		t.Fatalf("range = %v..%v", b.Records[0]["id"], b.Records[3]["id"])
	}
}

func TestSourceHighWaterBoundInclusive(t *testing.T) {
	hw := "12"
	src := NewSource(intRecs(20), "id", connectors.KeyTypeInteger)
	src.HighWaterKey = &hw
	b, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Records) != 12 {
		t.Fatalf("records = %d, want 12 (<=12 inclusive)", len(b.Records))
	}
}

func TestSourcePlanHighWaterAndSnapshot(t *testing.T) {
	src := NewSource(intRecs(20), "id", connectors.KeyTypeInteger)
	plan, err := src.Plan(t.Context(), connectors.ReadSpec{
		KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "high_water_mark",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ConsistencyModel != "high_water_mark" || plan.HighWaterKey == nil || *plan.HighWaterKey != "20" {
		t.Fatalf("plan = %+v hw=%v", plan.ConsistencyModel, plan.HighWaterKey)
	}
	// Start bound: high-water is still the max in range.
	start := "15"
	plan, err = src.Plan(t.Context(), connectors.ReadSpec{
		KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "high_water_mark", StartKey: &start,
	})
	if err != nil || plan.HighWaterKey == nil || *plan.HighWaterKey != "20" {
		t.Fatalf("bounded plan hw=%v err=%v", plan.HighWaterKey, err)
	}
	// Immutable captures nothing.
	plan, err = src.Plan(t.Context(), connectors.ReadSpec{KeyColumn: "id", KeyType: connectors.KeyTypeInteger})
	if err != nil || plan.HighWaterKey != nil || plan.ConsistencyModel != "immutable_range" {
		t.Fatalf("immutable plan = %+v err=%v", plan, err)
	}
	// Snapshot is rejected, not silently ignored.
	if _, err := src.Plan(t.Context(), connectors.ReadSpec{
		KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "snapshot",
	}); !errors.Is(err, connectors.ErrUnsupported) {
		t.Fatalf("snapshot err = %v, want ErrUnsupported", err)
	}
	// Empty source: no bound.
	empty := NewSource(nil, "id", connectors.KeyTypeInteger)
	plan, err = empty.Plan(t.Context(), connectors.ReadSpec{
		KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "high_water_mark",
	})
	if err != nil || plan.HighWaterKey != nil {
		t.Fatalf("empty plan hw=%v err=%v", plan.HighWaterKey, err)
	}
}
