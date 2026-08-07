// Package prioritymerge generates PostgreSQL "staging → merge" statements that
// resolve, per field, WHICH source may overwrite a value — a priority contest
// with optional per-field hard locks and write provenance.
//
// It is a pure, storage- and domain-agnostic abstraction: no database driver,
// no knowledge of any concrete catalog or import. A caller describes a target
// table (its conflict key and which columns are priority-managed) and asks for
// the SQL; the whole decision then runs set-based inside a single
// INSERT … ON CONFLICT DO UPDATE. A bulk COPY into a staging table followed by
// one merge therefore never has to ask "may I write this product?" row by row —
// the database decides for the whole batch at once.
//
// Priority is a property of the importing SOURCE (passed to MergeSQL), not of
// the field: the same table is written by many sources, each with its own
// priority. A field may still OVERRIDE that per-field — a fixed level, or a SQL
// expression for target-dependent rules (a conditional boost that depends on
// data already on the row).
//
// Model, per managed field <f> (columns beyond the value itself are added by
// ProvenanceDDL):
//
//	<f>          the value column (already on the table)
//	<f>_src      smallint  — id of the source that last wrote the field
//	<f>_prio     smallint  — priority it was written with (write-time)
//	<f>_at       timestamptz — when it was written
//	<f>_locked   boolean   — hard veto: no import overwrites while true (opt-in)
//	prov_hist    jsonb     — bounded ring of previous writers (opt-in, shared)
//
// A write wins when the field is not locked, the incoming value is present
// (SQL NULL means "the source did not provide it" and never clobbers), and the
// incoming priority beats the stored one. Direction decides whether a lower or
// a higher number is stronger.
//
// The package generates SQL text only; running it (COPY into staging, execute
// the merge) is the caller's job.
package prioritymerge

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Direction selects which numeric priority is stronger.
type Direction int

const (
	// StrongerLower means a lower number wins (0 is strongest). This is the
	// default and matches priority maps written as "0 = highest trust".
	StrongerLower Direction = iota
	// StrongerHigher means a higher number wins.
	StrongerHigher
)

// Tie decides what happens when the incoming and stored priorities are equal.
type Tie int

const (
	// TieSameSource lets only the same source refresh its own field on a tie.
	// Deterministic: a different source at equal priority cannot flap the
	// value. This is the default.
	TieSameSource Tie = iota
	// TieIncomingWins lets any equal-priority write overwrite (last writer wins).
	TieIncomingWins
	// TieKeepStored keeps the stored value on a tie.
	TieKeepStored
)

// Source is the importer running one merge: its registry id (stored into
// <f>_src) and its priority for this run.
type Source struct {
	ID       int
	Priority int
}

// Priority overrides a field's effective priority away from the source
// priority. Exactly one of Const / Expr is meaningful; the zero Priority is not
// used (a field with no override omits *Priority entirely).
type Priority struct {
	// Const is a fixed effective priority for the field, regardless of source.
	Const *int
	// Expr is a SQL scalar for the UPDATE path yielding the effective incoming
	// priority. It may reference the source priority via {base}, the incoming
	// row via {in}.col and the stored row via {cur}.col. On INSERT the source
	// priority (or Const) is used — an override that depends on the stored row
	// only matters when there is a stored row to contest.
	Expr string
}

// Fixed returns a per-field override to a constant priority.
func Fixed(v int) *Priority { return &Priority{Const: &v} }

// ExprPriority returns a per-field override computed by a SQL expression.
func ExprPriority(sql string) *Priority { return &Priority{Expr: sql} }

// Field is one priority-managed column of a table.
type Field struct {
	// Column is the value column, e.g. "name". Required.
	Column string
	// Priority, when non-nil, overrides the source priority for this field.
	// nil = use the source priority passed to MergeSQL.
	Priority *Priority
	// Lockable adds a hard-veto column (<Column>_locked): while true no import
	// overwrites the field regardless of priority. Locking/unlocking is the
	// application's job; the merge only honours the flag.
	Lockable bool
	// HistoryN keeps the last N previous writers of this field in the shared
	// prov_hist ring (metadata only: src, prio, at). 0 disables history.
	HistoryN int

	// Column-name overrides; empty means the default derived from Column.
	SrcColumn, PrioColumn, AtColumn, LockColumn string
}

func (f Field) src() string {
	if f.SrcColumn != "" {
		return f.SrcColumn
	}
	return f.Column + "_src"
}

func (f Field) prio() string {
	if f.PrioColumn != "" {
		return f.PrioColumn
	}
	return f.Column + "_prio"
}

func (f Field) at() string {
	if f.AtColumn != "" {
		return f.AtColumn
	}
	return f.Column + "_at"
}

func (f Field) lock() string {
	if f.LockColumn != "" {
		return f.LockColumn
	}
	return f.Column + "_locked"
}

// Table describes a priority-managed target table.
type Table struct {
	// Name is the target table. Required.
	Name string
	// Staging is the staging table the batch was COPYed into. Required.
	Staging string
	// ConflictKey is the unique business key the merge conflicts on. Required.
	ConflictKey []string
	// Managed lists the priority-managed fields. Required, non-empty.
	Managed []Field
	// Extra are auxiliary, non-managed columns that MUST exist on the target.
	// They are inserted from staging and refreshed on conflict, which is what
	// makes their incoming value visible to an override Expr via EXCLUDED — a
	// plain ON CONFLICT DO UPDATE cannot reference the staging rows, only the
	// target and EXCLUDED (the row that would have been inserted). Use them for
	// decision inputs that are not themselves priority-managed, e.g. a
	// precomputed "is_german" flag read by a boost expression. Included in
	// DataColumns so the caller COPYs them into staging.
	Extra []string
	// InsertOnly maps a column to a SQL expression set only on INSERT and left
	// untouched on conflict, e.g. {"created_at": "now()"}.
	InsertOnly map[string]string
	// Touch maps a column to a SQL expression always set on conflict (and on
	// insert), e.g. {"updated_at": "now()"}.
	Touch map[string]string
	// HistColumn is the shared jsonb history column; default "prov_hist".
	HistColumn string
	// Direction and Tie tune the comparison; zero values are the documented
	// defaults (StrongerLower, TieSameSource).
	Direction Direction
	Tie       Tie
	// TargetAlias and StagingAlias default to "p" and "s".
	TargetAlias, StagingAlias string
}

func (t Table) targetAlias() string {
	if t.TargetAlias != "" {
		return t.TargetAlias
	}
	return "p"
}

func (t Table) stagingAlias() string {
	if t.StagingAlias != "" {
		return t.StagingAlias
	}
	return "s"
}

func (t Table) histCol() string {
	if t.HistColumn != "" {
		return t.HistColumn
	}
	return "prov_hist"
}

func (t Table) op() string {
	if t.Direction == StrongerHigher {
		return ">"
	}
	return "<"
}

func (t Table) hasHistory() bool {
	for _, f := range t.Managed {
		if f.HistoryN > 0 {
			return true
		}
	}
	return false
}

func (t Table) validate() error {
	switch {
	case t.Name == "":
		return errors.New("prioritymerge: Table.Name is empty")
	case t.Staging == "":
		return errors.New("prioritymerge: Table.Staging is empty")
	case len(t.ConflictKey) == 0:
		return errors.New("prioritymerge: Table.ConflictKey is empty")
	case len(t.Managed) == 0:
		return errors.New("prioritymerge: Table.Managed is empty")
	}
	for i, f := range t.Managed {
		if f.Column == "" {
			return fmt.Errorf("prioritymerge: Managed[%d].Column is empty", i)
		}
	}
	return nil
}

// effInsert is the priority stored on a fresh INSERT: a field's fixed override
// if any, otherwise the source priority. A target-dependent Expr is never used
// here — there is no stored row yet.
func (t Table) effInsert(f Field, src Source) string {
	if f.Priority != nil && f.Priority.Const != nil {
		return strconv.Itoa(*f.Priority.Const)
	}
	return strconv.Itoa(src.Priority)
}

// effUpdate is the effective incoming priority in the UPDATE path, safe to embed
// in a larger expression.
func (t Table) effUpdate(f Field, src Source) string {
	if f.Priority == nil {
		return strconv.Itoa(src.Priority)
	}
	if f.Priority.Const != nil {
		return strconv.Itoa(*f.Priority.Const)
	}
	e := f.Priority.Expr
	e = strings.ReplaceAll(e, "{base}", strconv.Itoa(src.Priority))
	e = strings.ReplaceAll(e, "{in}", "EXCLUDED")
	e = strings.ReplaceAll(e, "{cur}", t.targetAlias())
	return "(" + e + ")"
}

// predicate is the boolean "may the incoming write overwrite this field?".
func (t Table) predicate(f Field, src Source) string {
	p := t.targetAlias()
	eff := t.effUpdate(f, src)
	var b strings.Builder
	fmt.Fprintf(&b, "EXCLUDED.%s IS NOT NULL", f.Column)
	if f.Lockable {
		fmt.Fprintf(&b, " AND NOT COALESCE(%s.%s, false)", p, f.lock())
	}
	fmt.Fprintf(&b, " AND (%s.%s IS NULL OR %s %s %s.%s", p, f.prio(), eff, t.op(), p, f.prio())
	switch t.Tie {
	case TieSameSource:
		fmt.Fprintf(&b, " OR (%s = %s.%s AND %d = %s.%s)", eff, p, f.prio(), src.ID, p, f.src())
	case TieIncomingWins:
		fmt.Fprintf(&b, " OR %s = %s.%s", eff, p, f.prio())
	case TieKeepStored:
		// no tie branch
	}
	b.WriteString(")")
	return b.String()
}

// DataColumns are the columns a batch COPYs into the staging table: the
// conflict key, every managed value column and any Extra inputs. Provenance
// columns are never staged — they are derived in the merge.
func (t Table) DataColumns() []string {
	cols := make([]string, 0, len(t.ConflictKey)+len(t.Managed)+len(t.Extra))
	cols = append(cols, t.ConflictKey...)
	for _, f := range t.Managed {
		cols = append(cols, f.Column)
	}
	cols = append(cols, t.Extra...)
	return cols
}

// MergeSQL returns the INSERT … SELECT … ON CONFLICT DO UPDATE that merges the
// staging rows into the target, applying the per-field priority/lock decision
// for the given importing source.
func (t Table) MergeSQL(src Source) (string, error) {
	if err := t.validate(); err != nil {
		return "", err
	}
	p, s := t.targetAlias(), t.stagingAlias()

	// INSERT column list and matching SELECT projection, in lockstep.
	var cols, sel []string
	add := func(col, expr string) { cols = append(cols, col); sel = append(sel, expr) }

	for _, k := range t.ConflictKey {
		add(k, fmt.Sprintf("%s.%s", s, k))
	}
	for _, f := range t.Managed {
		add(f.Column, fmt.Sprintf("%s.%s", s, f.Column))
		add(f.src(), fmt.Sprintf("CASE WHEN %s.%s IS NOT NULL THEN %d END", s, f.Column, src.ID))
		add(f.prio(), fmt.Sprintf("CASE WHEN %s.%s IS NOT NULL THEN %s END", s, f.Column, t.effInsert(f, src)))
		add(f.at(), fmt.Sprintf("CASE WHEN %s.%s IS NOT NULL THEN now() END", s, f.Column))
	}
	for _, col := range t.Extra {
		add(col, fmt.Sprintf("%s.%s", s, col))
	}
	for _, col := range sortedKeys(t.InsertOnly) {
		add(col, t.InsertOnly[col])
	}
	for _, col := range sortedKeys(t.Touch) {
		add(col, t.Touch[col])
	}

	// ON CONFLICT DO UPDATE assignments.
	var set []string
	for _, f := range t.Managed {
		pred := t.predicate(f, src)
		eff := t.effUpdate(f, src)
		set = append(set,
			fmt.Sprintf("%s = CASE WHEN %s THEN EXCLUDED.%s ELSE %s.%s END", f.Column, pred, f.Column, p, f.Column),
			fmt.Sprintf("%s = CASE WHEN %s THEN %d ELSE %s.%s END", f.src(), pred, src.ID, p, f.src()),
			fmt.Sprintf("%s = CASE WHEN %s THEN %s ELSE %s.%s END", f.prio(), pred, eff, p, f.prio()),
			fmt.Sprintf("%s = CASE WHEN %s THEN now() ELSE %s.%s END", f.at(), pred, p, f.at()),
		)
	}
	for _, col := range t.Extra {
		set = append(set, fmt.Sprintf("%s = EXCLUDED.%s", col, col))
	}
	if t.hasHistory() {
		set = append(set, fmt.Sprintf("%s = %s", t.histCol(), t.historyExpr(src)))
	}
	for _, col := range sortedKeys(t.Touch) {
		set = append(set, fmt.Sprintf("%s = %s", col, t.Touch[col]))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "INSERT INTO %s AS %s (%s)\n", t.Name, p, strings.Join(cols, ", "))
	fmt.Fprintf(&b, "SELECT %s\n", strings.Join(sel, ", "))
	fmt.Fprintf(&b, "FROM %s %s\n", t.Staging, s)
	fmt.Fprintf(&b, "ON CONFLICT (%s) DO UPDATE SET\n  %s", strings.Join(t.ConflictKey, ", "), strings.Join(set, ",\n  "))
	return b.String(), nil
}

// historyExpr builds the single prov_hist assignment covering every field with
// HistoryN > 0. Each field, when overwritten, prepends the OUTGOING provenance
// to its own ring and truncates to N; untouched fields keep their ring.
func (t Table) historyExpr(src Source) string {
	p := t.targetAlias()
	acc := fmt.Sprintf("%s.%s", p, t.histCol())
	for _, f := range t.Managed {
		if f.HistoryN <= 0 {
			continue
		}
		pred := t.predicate(f, src)
		cur := fmt.Sprintf("jsonb_build_object('src', %s.%s, 'prio', %s.%s, 'at', %s.%s)",
			p, f.src(), p, f.prio(), p, f.at())
		var newArr string
		if f.HistoryN == 1 {
			newArr = fmt.Sprintf("jsonb_build_array(%s)", cur)
		} else {
			prepended := fmt.Sprintf("(jsonb_build_array(%s) || COALESCE(%s.%s->'%s', '[]'::jsonb))",
				cur, p, t.histCol(), f.Column)
			newArr = fmt.Sprintf("(SELECT COALESCE(jsonb_agg(e ORDER BY ord), '[]'::jsonb) "+
				"FROM jsonb_array_elements(%s) WITH ORDINALITY AS h(e, ord) WHERE ord <= %d)",
				prepended, f.HistoryN)
		}
		acc = fmt.Sprintf("CASE WHEN %s THEN jsonb_set(%s, '{%s}', %s) ELSE %s END",
			pred, acc, f.Column, newArr, acc)
	}
	return acc
}

// ProvenanceDDL returns the ALTER TABLE statements that add the provenance
// columns this table needs: <f>_src, <f>_prio, <f>_at for every managed field,
// <f>_locked for lockable fields, and one shared history column when any field
// keeps history. Foreign keys / indexes are left to the caller.
func (t Table) ProvenanceDDL() []string {
	var out []string
	for _, f := range t.Managed {
		out = append(out,
			fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s smallint;", t.Name, f.src()),
			fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s smallint;", t.Name, f.prio()),
			fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s timestamptz;", t.Name, f.at()),
		)
		if f.Lockable {
			out = append(out, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s boolean NOT NULL DEFAULT false;", t.Name, f.lock()))
		}
	}
	if t.hasHistory() {
		out = append(out, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s jsonb NOT NULL DEFAULT '{}'::jsonb;", t.Name, t.histCol()))
	}
	return out
}

// StagingDDL returns a CREATE TEMP TABLE for the staging table, one column per
// DataColumns entry, typed from colType (keyed by column name). It errors if a
// data column has no type. The staging table carries data only — never
// provenance — so a batch COPYs straight into it. Callers TRUNCATE it before
// each batch.
func (t Table) StagingDDL(colType map[string]string) (string, error) {
	if err := t.validate(); err != nil {
		return "", err
	}
	var defs []string
	for _, c := range t.DataColumns() {
		ty, ok := colType[c]
		if !ok {
			return "", fmt.Errorf("prioritymerge: no type for staging column %q", c)
		}
		defs = append(defs, fmt.Sprintf("%s %s", c, ty))
	}
	return fmt.Sprintf("CREATE TEMP TABLE %s (%s) ON COMMIT PRESERVE ROWS;", t.Staging, strings.Join(defs, ", ")), nil
}

// sortedKeys returns m's keys in deterministic order, so generated SQL is
// stable across runs (and golden tests).
func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
