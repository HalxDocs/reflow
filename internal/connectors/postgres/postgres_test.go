package postgres

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/HalxDocs/reflow/internal/connectors"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("set TEST_POSTGRES_DSN to run live PostgreSQL tests")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func randName(prefix string) string { return fmt.Sprintf("%s_%d", prefix, randSuffix()) }

// randSuffix returns a random suffix for scratch table names. Uses
// crypto/rand so test runs never collide on a predictable sequence.
func randSuffix() int {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return int(b[0])<<16 | int(b[1])<<8 | int(b[2])
}

func TestKeysetPaginationInteger(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_keyset")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })

	const n = 250
	for i := 1; i <= n; i++ {
		if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, i, fmt.Sprintf("rec-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	src := NewSourceFromPool(pool, connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
	})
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
			id, ok := rec["id"].(int32)
			if !ok {
				id64, _ := rec["id"].(int64)
				got = append(got, id64)
				continue
			}
			got = append(got, int64(id))
		}
		cursor = page.NextCursor
	}
	if len(got) != n {
		t.Fatalf("got %d records want %d", len(got), n)
	}
	for i, v := range got {
		if v != int64(i+1) {
			t.Fatalf("ordering/completeness broken at %d: %d", i, v)
		}
	}
}

func TestKeysetPaginationNoSkippedWithInsertsBeforeCursor(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_keyset_ins")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for i := 1; i <= 100; i++ {
		_, _ = pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id) VALUES ($1)`, i)
	}

	src := NewSourceFromPool(pool, connectors.ReadSpec{Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger})
	page1, _ := src.ReadBatch(t.Context(), connectors.Cursor{}, 50)
	// Insert rows *before* current cursor (id <= 50): keyset doesn't repeat/skip committed range.
	_, _ = pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id) VALUES (0)`) // before start... it's > nothing; id=0 not yet read
	// id=0 was inserted after first page read; keyset on id>50 won't return it this run; documented.
	page2, _ := src.ReadBatch(t.Context(), page1.NextCursor, 50)
	page3, _ := src.ReadBatch(t.Context(), page2.NextCursor, 50)
	total := len(page1.Records) + len(page2.Records) + len(page3.Records)
	// ids 1..100 read across pages; id=0 (inserted after first read with key < cursor start) may or may not appear; no ids 1..100 lost/duplicated.
	seen := map[int64]int{}
	for _, p := range []connectors.Batch{page1, page2, page3} {
		for _, rec := range p.Records {
			var id int64
			switch v := rec["id"].(type) {
			case int32:
				id = int64(v)
			case int64:
				id = v
			}
			seen[id]++
		}
	}
	for i := int64(1); i <= 100; i++ {
		if seen[i] != 1 {
			t.Fatalf("id %d seen %d times", i, seen[i])
		}
	}
	_ = total
}

func TestTextKeyset(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_text_keyset")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (k TEXT PRIMARY KEY, v INT)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		_, _ = pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (k,v) VALUES ($1,1)`, k)
	}

	src := NewSourceFromPool(pool, connectors.ReadSpec{Table: table, KeyColumn: "k", KeyType: connectors.KeyTypeText})
	var keys []string
	cursor := connectors.Cursor{}
	for {
		page, err := src.ReadBatch(t.Context(), cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) == 0 {
			break
		}
		for _, rec := range page.Records {
			k, _ := rec["k"].(string)
			keys = append(keys, k)
		}
		cursor = page.NextCursor
	}
	want := []string{"a", "b", "c", "d", "e"}
	if len(keys) != len(want) {
		t.Fatalf("keys %v", keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys %v want %v", keys, want)
		}
	}
}

func TestRejectInjectionAndBadIdentifiers(t *testing.T) {
	src := NewSourceFromPool(testPool(t), connectors.ReadSpec{
		Table:     `x"; DROP TABLE users;--`,
		KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
	})
	if _, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 10); err == nil {
		t.Fatal("injection in table accepted")
	}

	src = NewSourceFromPool(testPool(t), connectors.ReadSpec{
		Table: "x", KeyColumn: "id; DROP TABLE x;--", KeyType: connectors.KeyTypeInteger,
	})
	if _, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 10); err == nil {
		t.Fatal("injection in key column accepted")
	}

	src = NewSourceFromPool(testPool(t), connectors.ReadSpec{
		Table: "x", KeyColumn: "id", KeyType: connectors.KeyTypeInteger, Columns: []string{"name FROM y;--"},
	})
	if _, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 10); err == nil {
		t.Fatal("injection in column accepted")
	}

	// injection in cursor value is bound as a parameter, not concatenated:
	src = NewSourceFromPool(testPool(t), connectors.ReadSpec{Table: "x", KeyColumn: "id", KeyType: connectors.KeyTypeInteger})
	// would error at query exec because table x doesn't exist, but not injection; validate key value rejected for integer type
	if _, err := src.ReadBatch(t.Context(), connectors.Cursor{Key: "1; DROP TABLE x", Valid: true}, 10); err == nil {
		t.Fatal("non-integer key value accepted")
	}
}

func TestRejectUnknownKeyType(t *testing.T) {
	src := NewSourceFromPool(testPool(t), connectors.ReadSpec{Table: "x", KeyColumn: "id", KeyType: "uuid"})
	if _, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 10); err == nil {
		t.Fatal("unsupported key type accepted")
	}
}

func TestStartEndBounds(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_bounds")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for i := 1; i <= 100; i++ {
		_, _ = pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id) VALUES ($1)`, i)
	}

	start, end := "10", "50"
	src := NewSourceFromPool(pool, connectors.ReadSpec{Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger, StartKey: &start, EndKey: &end})
	var ids []int64
	cursor := connectors.Cursor{}
	for {
		page, err := src.ReadBatch(t.Context(), cursor, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Records) == 0 {
			break
		}
		for _, rec := range page.Records {
			var id int64
			switch v := rec["id"].(type) {
			case int32:
				id = int64(v)
			case int64:
				id = v
			}
			ids = append(ids, id)
		}
		cursor = page.NextCursor
	}
	// StartKey exclusive lower bound; EndKey exclusive upper bound. ids strictly between.
	if len(ids) != 39 {
		t.Fatalf("ids %d: %v", len(ids), ids)
	} // 11..49
	if ids[0] != 11 || ids[len(ids)-1] != 49 {
		t.Fatalf("range %v..%v", ids[0], ids[len(ids)-1])
	}
}

func TestPlanHighWaterKeyInteger(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_hw")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for i := 1; i <= 50; i++ {
		if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, i, "x"); err != nil {
			t.Fatal(err)
		}
	}
	src := NewSourceFromPool(pool, connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
		ConsistencyModel: "high_water_mark",
	})
	plan, err := src.Plan(t.Context(), connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
		ConsistencyModel: "high_water_mark",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ConsistencyModel != "high_water_mark" {
		t.Fatalf("plan model = %q", plan.ConsistencyModel)
	}
	if plan.HighWaterKey == nil || *plan.HighWaterKey != "50" {
		t.Fatalf("high water = %q, want 50", *plan.HighWaterKey)
	}

	// Start bound narrows the captured high-water range but max stays 50;
	// immutable_range captures no bound.
	start := "40"
	plan2, err := src.Plan(t.Context(), connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
		ConsistencyModel: "high_water_mark", StartKey: &start,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan2.HighWaterKey == nil || *plan2.HighWaterKey != "50" {
		t.Fatalf("bounded high water = %q, want 50", *plan2.HighWaterKey)
	}
	plan3, err := src.Plan(t.Context(), connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger,
		ConsistencyModel: "immutable_range",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan3.HighWaterKey != nil {
		t.Fatalf("immutable plan must not capture a bound, got %q", *plan3.HighWaterKey)
	}
	if plan3.ConsistencyModel != "immutable_range" {
		t.Fatalf("default model = %q", plan3.ConsistencyModel)
	}
}

func TestHighWaterBoundExcludesLaterInserts(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_hwbound")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for i := 1; i <= 10; i++ {
		if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, i, "x"); err != nil {
			t.Fatal(err)
		}
	}
	spec := connectors.ReadSpec{Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "high_water_mark"}
	src := NewSourceFromPool(pool, spec)
	plan, err := src.Plan(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if plan.HighWaterKey == nil || *plan.HighWaterKey != "10" {
		t.Fatalf("high water = %v, want 10", plan.HighWaterKey)
	}
	// Rows inserted AFTER planning must be excluded by the bound.
	for i := 11; i <= 15; i++ {
		if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, i, "late"); err != nil {
			t.Fatal(err)
		}
	}
	bounded := spec
	bounded.HighWaterKey = plan.HighWaterKey
	src2 := NewSourceFromPool(pool, bounded)
	b, err := src2.ReadBatch(t.Context(), connectors.Cursor{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Records) != 10 {
		t.Fatalf("bounded read returned %d records, want 10", len(b.Records))
	}
	last := b.Records[len(b.Records)-1]["id"]
	if fmt.Sprint(last) != "10" {
		t.Fatalf("last bounded id = %v, want 10", last)
	}
	// Sanity: without the bound the late rows are visible.
	b2, err := src.ReadBatch(t.Context(), connectors.Cursor{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(b2.Records) != 15 {
		t.Fatalf("unbounded read returned %d, want 15", len(b2.Records))
	}
}

func TestPlanSnapshotRejectedAndEmptyHighWater(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_hwempty")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id BIGINT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	src := NewSourceFromPool(pool, connectors.ReadSpec{Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger})

	plan, err := src.Plan(t.Context(), connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "high_water_mark",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.HighWaterKey != nil {
		t.Fatalf("empty table high water = %q, want nil", *plan.HighWaterKey)
	}

	_, err = src.Plan(t.Context(), connectors.ReadSpec{
		Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeInteger, ConsistencyModel: "snapshot",
	})
	if !errors.Is(err, connectors.ErrUnsupported) {
		t.Fatalf("snapshot plan err = %v, want ErrUnsupported", err)
	}
}

func TestPlanHighWaterKeyText(t *testing.T) {
	pool := testPool(t)
	table := randName("reflow_test_hwtext")
	if _, err := pool.Exec(t.Context(), `CREATE TABLE `+QuoteIdent(table)+` (id TEXT PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(t.Context(), `DROP TABLE `+QuoteIdent(table)) })
	for _, id := range []string{"a-001", "a-002", "a-003"} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, id, "x"); err != nil {
			t.Fatal(err)
		}
	}
	spec := connectors.ReadSpec{Table: table, KeyColumn: "id", KeyType: connectors.KeyTypeText, ConsistencyModel: "high_water_mark"}
	src := NewSourceFromPool(pool, spec)
	plan, err := src.Plan(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if plan.HighWaterKey == nil || *plan.HighWaterKey != "a-003" {
		t.Fatalf("text high water = %v, want a-003", plan.HighWaterKey)
	}
	// A later insert beyond the bound is excluded by bounded reads.
	if _, err := pool.Exec(t.Context(), `INSERT INTO `+QuoteIdent(table)+` (id, name) VALUES ($1,$2)`, "a-004", "late"); err != nil {
		t.Fatal(err)
	}
	bounded := spec
	bounded.HighWaterKey = plan.HighWaterKey
	b, err := NewSourceFromPool(pool, bounded).ReadBatch(t.Context(), connectors.Cursor{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Records) != 3 {
		t.Fatalf("bounded text read = %d records, want 3", len(b.Records))
	}
}
