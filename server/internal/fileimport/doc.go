// Package fileimport reads an uploaded issue file (a generic CSV, a Jira CSV
// export or a Jira JSON export) into plain rows (LAUN-320,
// docs/internal/decisions-T102-file-import.md).
//
// It has no database and no tracker import: it only parses, bounds and cleans
// text. The file is untrusted. It is read as a stream, capped in size by the
// caller and here in rows, columns and cell length; it must be UTF-8 without a
// NUL byte; a cell that starts with = + - or @ is kept as typed (the importer
// stores text and never executes it). No error text quotes the file.
package fileimport
