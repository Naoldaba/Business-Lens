// Package fileimport parses uploaded CSV and Excel (.xlsx) files into a typed,
// tabular dataset ready to be stored as a tenant-scoped queryable table
// (docs/implementation_plan.md Phase 2; spec §3.A). It infers a logical type
// per column so the catalog and later NL→SQL reason about the data the same way
// they do for a database source.
//
// Both parsers use only the standard library: CSV via encoding/csv and .xlsx
// via archive/zip + encoding/xml. This keeps the Go module free of a heavy
// spreadsheet dependency that could force a toolchain bump (see CLAUDE.md).
package fileimport

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/business-lens/business-lens/internal/connectors"
)

// MaxRows caps how many data rows a single import ingests, so one upload cannot
// exhaust memory or storage. Files beyond this are truncated with a flag.
const MaxRows = 50_000

// Column is an inferred column of an imported dataset.
type Column struct {
	Name     string `json:"name"`
	DataType string `json:"data_type"` // a connectors.Type* logical type
}

// Dataset is the parsed result of one file/sheet.
type Dataset struct {
	Name      string   `json:"name"`
	Columns   []Column `json:"columns"`
	Rows      [][]any  `json:"-"` // typed cell values, aligned to Columns
	Truncated bool     `json:"truncated"`
}

// ErrEmpty indicates a file with no header row.
var ErrEmpty = errors.New("fileimport: file has no header row")

// Parse dispatches on the file extension and returns a typed dataset. name is
// used to derive the dataset's display name.
func Parse(filename string, data []byte) (*Dataset, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".csv"), strings.HasSuffix(lower, ".tsv"), strings.HasSuffix(lower, ".txt"):
		delim := ','
		if strings.HasSuffix(lower, ".tsv") {
			delim = '\t'
		}
		return parseDelimited(filename, data, delim)
	case strings.HasSuffix(lower, ".xlsx"):
		return parseXLSX(filename, data)
	case strings.HasSuffix(lower, ".xls"):
		return nil, errors.New("fileimport: legacy .xls is not supported; re-save as .xlsx or .csv")
	default:
		return nil, fmt.Errorf("fileimport: unsupported file type %q (use .csv or .xlsx)", filename)
	}
}

func parseDelimited(filename string, data []byte, delim rune) (*Dataset, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = delim
	r.FieldsPerRecord = -1 // tolerate ragged rows
	r.LazyQuotes = true

	header, err := r.Read()
	if err == io.EOF {
		return nil, ErrEmpty
	}
	if err != nil {
		return nil, fmt.Errorf("fileimport: read header: %w", err)
	}

	var raw [][]string
	truncated := false
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("fileimport: read row: %w", err)
		}
		if len(raw) >= MaxRows {
			truncated = true
			break
		}
		raw = append(raw, rec)
	}

	return buildDataset(datasetName(filename), header, raw, truncated), nil
}

// buildDataset normalizes a header, infers each column's type from the raw
// string cells, and converts cells to typed values.
func buildDataset(name string, header []string, rawRows [][]string, truncated bool) *Dataset {
	names := dedupeHeaders(header)
	cols := make([]Column, len(names))

	for c := range names {
		colValues := make([]string, 0, len(rawRows))
		for _, row := range rawRows {
			if c < len(row) {
				colValues = append(colValues, row[c])
			} else {
				colValues = append(colValues, "")
			}
		}
		cols[c] = Column{Name: names[c], DataType: inferType(colValues)}
	}

	rows := make([][]any, len(rawRows))
	for i, row := range rawRows {
		typed := make([]any, len(names))
		for c := range names {
			cell := ""
			if c < len(row) {
				cell = row[c]
			}
			typed[c] = convert(cell, cols[c].DataType)
		}
		rows[i] = typed
	}

	return &Dataset{
		Name:      name,
		Columns:   cols,
		Rows:      rows,
		Truncated: truncated,
	}
}

// dedupeHeaders trims, fills blanks ("column_1"), and disambiguates duplicate
// header labels so every column has a unique, non-empty name.
func dedupeHeaders(header []string) []string {
	out := make([]string, len(header))
	seen := make(map[string]int, len(header))
	for i, h := range header {
		name := strings.TrimSpace(h)
		if name == "" {
			name = fmt.Sprintf("column_%d", i+1)
		}
		base := name
		for {
			if n, ok := seen[strings.ToLower(name)]; ok {
				seen[strings.ToLower(base)] = n + 1
				name = fmt.Sprintf("%s_%d", base, n+1)
			} else {
				break
			}
		}
		seen[strings.ToLower(name)] = 1
		out[i] = name
	}
	return out
}

func datasetName(filename string) string {
	base := filename
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	base = strings.TrimSpace(base)
	if base == "" {
		return "imported_data"
	}
	return base
}

// inferType picks the most specific logical type that fits every non-empty
// value in the column, falling back to text.
func inferType(values []string) string {
	var seen, isInt, isFloat, isBool, isDate, isTS int
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		seen++
		if _, err := strconv.ParseInt(v, 10, 64); err == nil {
			isInt++
		}
		if _, err := strconv.ParseFloat(v, 64); err == nil {
			isFloat++
		}
		if isBoolLiteral(v) {
			isBool++
		}
		if parseDate(v) {
			isDate++
		}
		if parseTimestamp(v) {
			isTS++
		}
	}
	if seen == 0 {
		return connectors.TypeText
	}
	switch {
	case isInt == seen:
		return connectors.TypeInteger
	case isFloat == seen:
		return connectors.TypeNumber
	case isBool == seen:
		return connectors.TypeBoolean
	case isDate == seen:
		return connectors.TypeDate
	case isTS == seen:
		return connectors.TypeTimestamp
	default:
		return connectors.TypeText
	}
}

// convert turns a raw cell into a typed value for JSON storage. An empty cell is
// stored as null. A value that does not fit the inferred type falls back to its
// string form, so no data is silently dropped (spec §10).
func convert(cell, logicalType string) any {
	s := strings.TrimSpace(cell)
	if s == "" {
		return nil
	}
	switch logicalType {
	case connectors.TypeInteger:
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	case connectors.TypeNumber:
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	case connectors.TypeBoolean:
		return boolValue(s)
	}
	return s
}

func isBoolLiteral(v string) bool {
	switch strings.ToLower(v) {
	case "true", "false", "t", "f", "yes", "no", "y", "n":
		return true
	}
	return false
}

func boolValue(v string) bool {
	switch strings.ToLower(v) {
	case "true", "t", "yes", "y", "1":
		return true
	}
	return false
}

var dateLayouts = []string{"2006-01-02", "2006/01/02", "01/02/2006", "02-01-2006"}

func parseDate(v string) bool {
	for _, l := range dateLayouts {
		if _, err := time.Parse(l, v); err == nil {
			return true
		}
	}
	return false
}

var tsLayouts = []string{
	time.RFC3339, time.RFC3339Nano,
	"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04",
}

func parseTimestamp(v string) bool {
	for _, l := range tsLayouts {
		if _, err := time.Parse(l, v); err == nil {
			return true
		}
	}
	return false
}
