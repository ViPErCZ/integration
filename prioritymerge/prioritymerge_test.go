package prioritymerge

import (
	"strings"
	"testing"
)

// productTable is a small, representative table reused across tests: a
// source-agnostic "code" key, a lockable "name" (priority = source priority),
// and a "publisher" whose priority is target-dependent (a KNV-style boost).
func productTable() Table {
	return Table{
		Name:        "product",
		Staging:     "stg_product",
		ConflictKey: []string{"code"},
		Managed: []Field{
			{Column: "name", Lockable: true},
			{Column: "publisher", Priority: ExprPriority(
				"CASE WHEN {in}.is_german AND NOT COALESCE({cur}.publisher = ANY($1::uuid[]), false) THEN 20 ELSE {base} END")},
		},
		Extra:      []string{"is_german"},
		InsertOnly: map[string]string{"created_at": "now()"},
		Touch:      map[string]string{"updated_at": "now()"},
	}
}

func TestDataColumns(t *testing.T) {
	got := strings.Join(productTable().DataColumns(), ",")
	want := "code,name,publisher,is_german"
	if got != want {
		t.Fatalf("DataColumns = %q, want %q", got, want)
	}
}

func TestMergeSQL_Golden(t *testing.T) {
	tbl := Table{
		Name:        "product",
		Staging:     "stg_product",
		ConflictKey: []string{"code"},
		Managed:     []Field{{Column: "name"}},
		Touch:       map[string]string{"updated_at": "now()"},
	}
	got, err := tbl.MergeSQL(Source{ID: 3, Priority: 30})
	if err != nil {
		t.Fatal(err)
	}
	want := `INSERT INTO product AS p (code, name, name_src, name_prio, name_at, updated_at)
SELECT s.code, s.name, CASE WHEN s.name IS NOT NULL THEN 3 END, CASE WHEN s.name IS NOT NULL THEN 30 END, CASE WHEN s.name IS NOT NULL THEN now() END, now()
FROM stg_product s
ON CONFLICT (code) DO UPDATE SET
  name = CASE WHEN EXCLUDED.name IS NOT NULL AND (p.name_prio IS NULL OR 30 < p.name_prio OR (30 = p.name_prio AND 3 = p.name_src)) THEN EXCLUDED.name ELSE p.name END,
  name_src = CASE WHEN EXCLUDED.name IS NOT NULL AND (p.name_prio IS NULL OR 30 < p.name_prio OR (30 = p.name_prio AND 3 = p.name_src)) THEN 3 ELSE p.name_src END,
  name_prio = CASE WHEN EXCLUDED.name IS NOT NULL AND (p.name_prio IS NULL OR 30 < p.name_prio OR (30 = p.name_prio AND 3 = p.name_src)) THEN 30 ELSE p.name_prio END,
  name_at = CASE WHEN EXCLUDED.name IS NOT NULL AND (p.name_prio IS NULL OR 30 < p.name_prio OR (30 = p.name_prio AND 3 = p.name_src)) THEN now() ELSE p.name_at END,
  updated_at = now()`
	if got != want {
		t.Fatalf("golden mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestMergeSQL_LockVeto(t *testing.T) {
	got, err := productTable().MergeSQL(Source{ID: 2, Priority: 20})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "AND NOT COALESCE(p.name_locked, false)") {
		t.Errorf("expected lock veto for name, missing in:\n%s", got)
	}
	if strings.Contains(got, "publisher_locked") {
		t.Errorf("publisher is not lockable but a lock clause was generated:\n%s", got)
	}
}

func TestMergeSQL_SourcePriority(t *testing.T) {
	// A field with no override uses the SOURCE priority — the same table, two
	// sources, two different priorities in the SQL.
	nielsen, _ := productTable().MergeSQL(Source{ID: 3, Priority: 30})
	if !strings.Contains(nielsen, "CASE WHEN s.name IS NOT NULL THEN 30 END") {
		t.Errorf("Nielsen should stamp priority 30:\n%s", nielsen)
	}
	gardners, _ := productTable().MergeSQL(Source{ID: 5, Priority: 50})
	if !strings.Contains(gardners, "CASE WHEN s.name IS NOT NULL THEN 50 END") {
		t.Errorf("Gardners should stamp priority 50:\n%s", gardners)
	}
}

func TestMergeSQL_OverrideExprSubstitution(t *testing.T) {
	got, err := productTable().MergeSQL(Source{ID: 6, Priority: 60})
	if err != nil {
		t.Fatal(err)
	}
	// {in}/{cur}/{base} resolve to EXCLUDED / target alias / source priority,
	// parenthesised where compared.
	wantEff := "(CASE WHEN EXCLUDED.is_german AND NOT COALESCE(p.publisher = ANY($1::uuid[]), false) THEN 20 ELSE 60 END)"
	if !strings.Contains(got, wantEff+" < p.publisher_prio") {
		t.Errorf("override expr not substituted/used in comparison:\n%s", got)
	}
	// Fresh INSERT stores the source base priority (60), never the override.
	if !strings.Contains(got, "CASE WHEN s.publisher IS NOT NULL THEN 60 END") {
		t.Errorf("insert projection should store base priority 60:\n%s", got)
	}
	// The Extra column is inserted from staging and refreshed on conflict, so
	// its incoming value is visible to the override via EXCLUDED.
	if !strings.Contains(got, "s.is_german") {
		t.Errorf("Extra column must be projected from staging:\n%s", got)
	}
	if !strings.Contains(got, "is_german = EXCLUDED.is_german") {
		t.Errorf("Extra column must be refreshed on conflict:\n%s", got)
	}
}

func TestMergeSQL_FixedOverride(t *testing.T) {
	tbl := Table{Name: "t", Staging: "stg", ConflictKey: []string{"id"},
		Managed: []Field{{Column: "v", Priority: Fixed(0)}}}
	got, _ := tbl.MergeSQL(Source{ID: 9, Priority: 50})
	// Fixed override ignores the source priority everywhere.
	if !strings.Contains(got, "CASE WHEN s.v IS NOT NULL THEN 0 END") || !strings.Contains(got, "0 < p.v_prio") {
		t.Errorf("Fixed(0) should pin priority to 0:\n%s", got)
	}
}

func TestMergeSQL_NullNeverClobbers(t *testing.T) {
	got, _ := productTable().MergeSQL(Source{ID: 1, Priority: 10})
	if !strings.Contains(got, "EXCLUDED.name IS NOT NULL") || !strings.Contains(got, "EXCLUDED.publisher IS NOT NULL") {
		t.Errorf("every field must guard on incoming NOT NULL:\n%s", got)
	}
}

func TestMergeSQL_Direction(t *testing.T) {
	tbl := Table{
		Name: "t", Staging: "stg", ConflictKey: []string{"id"},
		Managed:   []Field{{Column: "v"}},
		Direction: StrongerHigher,
	}
	got, _ := tbl.MergeSQL(Source{ID: 1, Priority: 5})
	if !strings.Contains(got, "5 > p.v_prio") {
		t.Errorf("StrongerHigher should compare with '>':\n%s", got)
	}
}

func TestMergeSQL_TiePolicies(t *testing.T) {
	base := Table{Name: "t", Staging: "stg", ConflictKey: []string{"id"},
		Managed: []Field{{Column: "v"}}}
	src := Source{ID: 7, Priority: 5}

	sameSrc, _ := base.MergeSQL(src)
	if !strings.Contains(sameSrc, "OR (5 = p.v_prio AND 7 = p.v_src)") {
		t.Errorf("TieSameSource clause missing:\n%s", sameSrc)
	}

	base.Tie = TieIncomingWins
	incoming, _ := base.MergeSQL(src)
	if !strings.Contains(incoming, "OR 5 = p.v_prio") || strings.Contains(incoming, "v_src)") {
		t.Errorf("TieIncomingWins clause wrong:\n%s", incoming)
	}

	base.Tie = TieKeepStored
	keep, _ := base.MergeSQL(src)
	if strings.Contains(keep, "5 = p.v_prio") {
		t.Errorf("TieKeepStored must not add a tie branch:\n%s", keep)
	}
}

func TestMergeSQL_History(t *testing.T) {
	tbl := Table{Name: "t", Staging: "stg", ConflictKey: []string{"id"},
		Managed: []Field{
			{Column: "a", HistoryN: 1},
			{Column: "b", HistoryN: 2},
			{Column: "c"}, // no history
		}}
	got, _ := tbl.MergeSQL(Source{ID: 1, Priority: 5})
	if !strings.Contains(got, "prov_hist = CASE WHEN") {
		t.Fatalf("history assignment missing:\n%s", got)
	}
	if !strings.Contains(got, "jsonb_set(p.prov_hist, '{a}', jsonb_build_array(") {
		t.Errorf("N=1 ring should be a plain single-element array:\n%s", got)
	}
	if !strings.Contains(got, "WHERE ord <= 2") {
		t.Errorf("N=2 ring should truncate to 2:\n%s", got)
	}
	if strings.Contains(got, "'{c}'") {
		t.Errorf("field c has no history and must not touch prov_hist:\n%s", got)
	}
}

func TestProvenanceDDL(t *testing.T) {
	ddl := strings.Join(productTable().ProvenanceDDL(), "\n")
	for _, want := range []string{
		"ADD COLUMN name_src smallint;",
		"ADD COLUMN name_prio smallint;",
		"ADD COLUMN name_at timestamptz;",
		"ADD COLUMN name_locked boolean NOT NULL DEFAULT false;",
		"ADD COLUMN publisher_src smallint;",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("ProvenanceDDL missing %q in:\n%s", want, ddl)
		}
	}
	if strings.Contains(ddl, "publisher_locked") {
		t.Errorf("publisher must not get a lock column:\n%s", ddl)
	}
	if strings.Contains(ddl, "prov_hist") {
		t.Errorf("no history configured, prov_hist column must not be added:\n%s", ddl)
	}
}

func TestStagingDDL(t *testing.T) {
	types := map[string]string{"code": "text", "name": "text", "publisher": "uuid", "is_german": "boolean"}
	got, err := productTable().StagingDDL(types)
	if err != nil {
		t.Fatal(err)
	}
	want := "CREATE TEMP TABLE stg_product (code text, name text, publisher uuid, is_german boolean) ON COMMIT PRESERVE ROWS;"
	if got != want {
		t.Fatalf("StagingDDL = %q, want %q", got, want)
	}
	if _, err := productTable().StagingDDL(map[string]string{"code": "text"}); err == nil {
		t.Error("StagingDDL should error on a missing column type")
	}
}

func TestMergeSQL_Validation(t *testing.T) {
	if _, err := (Table{}).MergeSQL(Source{ID: 1, Priority: 1}); err == nil {
		t.Error("empty table should fail validation")
	}
}
