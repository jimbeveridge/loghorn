package duckstore

import "github.com/jimbeveridge/loghorn/internal/record"

// Version 4 adds the worktree's repo and branch ("vcs.repository.url.full",
// "vcs.ref.head.name") and _env, the record's environment, as columns, so the
// focus filters on columns instead of reading JSON. It is a column step: no
// row is rewritten through its record.

// v3ColumnList is the version 3 records columns, written out: never derived
// from columns, which moves on with each version.
const v3ColumnList = v2ColumnList + `, _ts`

// addEnvRows is the version 4 layout as a SELECT over version 3 rows.
func addEnvRows(old string) string {
	return "SELECT " + v3ColumnList + ", " + attrIdentitySQL(record.AttrRepo) + ` AS "vcs.repository.url.full", ` +
		attrIdentitySQL(record.AttrBranch) + ` AS "vcs.ref.head.name", ` + envSQL + " AS _env FROM (" + old + ")"
}

// addEnvAlter takes a version 3 records table to version 4 in place: the
// columns, then one UPDATE (one pass over the table) that fills them. It
// leaves _time and _ts alone.
func addEnvAlter(table string) []string {
	return []string{
		"ALTER TABLE " + table + ` ADD COLUMN "vcs.repository.url.full" VARCHAR`,
		"ALTER TABLE " + table + ` ADD COLUMN "vcs.ref.head.name" VARCHAR`,
		"ALTER TABLE " + table + " ADD COLUMN _env VARCHAR",
		"UPDATE " + table + ` SET "vcs.repository.url.full" = ` + attrIdentitySQL(record.AttrRepo) +
			`, "vcs.ref.head.name" = ` + attrIdentitySQL(record.AttrBranch) + ", _env = " + envSQL,
	}
}
