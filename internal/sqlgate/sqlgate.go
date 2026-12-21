// Package sqlgate is the Go data plane's SQL safety gate (docs/implementation_plan.md
// Phase 4; spec §4 "Safe SQL only"). Every piece of generated SQL passes through
// Check before it is allowed near a data source: it must be a single, read-only
// SELECT/WITH statement, free of data-definition, data-modification, and unsafe
// utility constructs, and (optionally) restricted to an allow-list of tables.
//
// This gate is a conservative, allow-what-we-understand validator, not a full
// SQL parser. It is one of two independent guarantees: the connector also forces
// read-only transactions at the driver level (internal/connectors), so a write
// cannot execute even if a construct slipped past this gate. For the imported-file
// path — where queries run against the application's own database — the table
// allow-list is the primary isolation guard and is always required.
package sqlgate

import (
	"fmt"
	"strings"
)

// Options controls a Check.
type Options struct {
	// MaxRows is the row cap enforced by appending a LIMIT when the statement has
	// none. Zero means DefaultMaxRows.
	MaxRows int
	// AllowedTables is the set of table identifiers the statement may read from.
	// Entries may be bare ("orders") or schema-qualified ("public.orders");
	// comparison is case-insensitive. CTE names defined in the statement are
	// always allowed in addition to these.
	AllowedTables []string
	// RequireAllowedTables, when true, rejects any FROM/JOIN target that is not a
	// CTE or in AllowedTables. Required for the file path (queries hit the app DB).
	RequireAllowedTables bool
}

// DefaultMaxRows bounds a statement with no explicit LIMIT.
const DefaultMaxRows = 500

// Rejection is returned when SQL is not allowed, carrying a user-facing reason.
type Rejection struct{ Reason string }

func (e *Rejection) Error() string { return e.Reason }

func reject(format string, a ...any) error { return &Rejection{Reason: fmt.Sprintf(format, a...)} }

// Checked is the accepted, possibly LIMIT-augmented SQL plus the table
// references it was found to read from.
type Checked struct {
	SQL    string
	Tables []string
}

// forbidden keywords: any of these appearing as a bare token rejects the
// statement. The list covers DDL, DML, transaction/role/utility statements, and
// a few unsafe server-side functions.
var forbidden = map[string]bool{
	"insert": true, "update": true, "delete": true, "merge": true, "upsert": true,
	"drop": true, "create": true, "alter": true, "truncate": true, "rename": true,
	"grant": true, "revoke": true, "comment": true,
	"call": true, "do": true, "copy": true, "execute": true, "prepare": true,
	"vacuum": true, "analyze": true, "reindex": true, "cluster": true, "refresh": true,
	"lock": true, "set": true, "reset": true, "show": true, "listen": true, "notify": true,
	"begin": true, "commit": true, "rollback": true, "savepoint": true,
	// SELECT ... INTO creates a table; forbid INTO entirely (BI queries never need it).
	"into": true,
	// Unsafe server-side functions (file/process/session access, blocking).
	"pg_sleep": true, "pg_read_file": true, "pg_read_binary_file": true,
	"pg_ls_dir": true, "pg_stat_file": true, "lo_import": true, "lo_export": true,
	"dblink": true, "dblink_exec": true, "set_config": true, "current_setting": true,
	"pg_terminate_backend": true, "pg_cancel_backend": true,
}

// Check validates sql and returns the accepted statement (with a LIMIT ensured).
// A non-nil error of type *Rejection means the SQL was refused with a reason;
// any other error is internal.
func Check(sql string, opts Options) (Checked, error) {
	stripped, err := stripComments(sql)
	if err != nil {
		return Checked{}, err
	}
	stripped = strings.TrimSpace(stripped)
	if stripped == "" {
		return Checked{}, reject("the query is empty")
	}

	toks, err := tokenize(stripped)
	if err != nil {
		return Checked{}, err
	}

	// Single statement only: a semicolon may appear only as the final token.
	for i, t := range toks {
		if t.kind == tPunct && t.text == ";" && i != len(toks)-1 {
			return Checked{}, reject("only a single statement is allowed")
		}
	}

	// Must start with SELECT or WITH.
	first := firstWord(toks)
	if first != "select" && first != "with" {
		return Checked{}, reject("only read-only SELECT queries are allowed (statement starts with %q)", first)
	}

	cteNames := collectCTENames(toks)

	// Forbidden-keyword scan over bare word tokens.
	for _, t := range toks {
		if t.kind != tWord {
			continue
		}
		if forbidden[strings.ToLower(t.text)] {
			return Checked{}, reject("the query uses a disallowed keyword or function: %s", strings.ToUpper(t.text))
		}
	}

	// Table references: validate FROM/JOIN targets.
	tables, err := tableRefs(toks)
	if err != nil {
		return Checked{}, err
	}
	allowed := map[string]bool{}
	for _, a := range opts.AllowedTables {
		allowed[strings.ToLower(a)] = true
	}
	var seen []string
	for _, tbl := range tables {
		low := strings.ToLower(tbl)
		bare := low
		if i := strings.LastIndexByte(low, '.'); i >= 0 {
			bare = low[i+1:]
		}
		isCTE := cteNames[bare]
		isAllowed := allowed[low] || allowed[bare]
		if opts.RequireAllowedTables && !isCTE && !isAllowed {
			return Checked{}, reject("the query reads from an unknown table %q; only cataloged tables may be queried", tbl)
		}
		if !isCTE {
			seen = append(seen, tbl)
		}
	}

	out := ensureLimit(stripped, toks, opts.MaxRows)
	return Checked{SQL: out, Tables: seen}, nil
}

// --- Tokenizer -----------------------------------------------------------

type tokenKind int

const (
	tWord   tokenKind = iota // identifier or keyword
	tPunct                   // single punctuation char: ( ) , ; . etc.
	tString                  // 'literal'
	tQuoted                  // "quoted identifier"
	tNumber                  // 123 / 1.5
)

type token struct {
	kind tokenKind
	text string
}

func tokenize(s string) ([]token, error) {
	var toks []token
	runes := []rune(s)
	i := 0
	for i < len(runes) {
		c := runes[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '\'':
			j := i + 1
			for j < len(runes) {
				if runes[j] == '\'' {
					if j+1 < len(runes) && runes[j+1] == '\'' { // escaped ''
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= len(runes) {
				return nil, reject("unterminated string literal")
			}
			toks = append(toks, token{tString, string(runes[i : j+1])})
			i = j + 1
		case c == '"':
			j := i + 1
			for j < len(runes) && runes[j] != '"' {
				j++
			}
			if j >= len(runes) {
				return nil, reject("unterminated quoted identifier")
			}
			toks = append(toks, token{tQuoted, string(runes[i : j+1])})
			i = j + 1
		case isWordStart(c):
			j := i + 1
			for j < len(runes) && isWordPart(runes[j]) {
				j++
			}
			toks = append(toks, token{tWord, string(runes[i:j])})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(runes) && (runes[j] >= '0' && runes[j] <= '9' || runes[j] == '.') {
				j++
			}
			toks = append(toks, token{tNumber, string(runes[i:j])})
			i = j
		default:
			toks = append(toks, token{tPunct, string(c)})
			i++
		}
	}
	return toks, nil
}

func isWordStart(c rune) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
func isWordPart(c rune) bool {
	return isWordStart(c) || c >= '0' && c <= '9' || c == '$'
}

func firstWord(toks []token) string {
	for _, t := range toks {
		if t.kind == tWord {
			return strings.ToLower(t.text)
		}
	}
	return ""
}

// --- Comment stripping ---------------------------------------------------

// stripComments removes -- line comments and /* */ block comments without
// touching string literals or quoted identifiers.
func stripComments(s string) (string, error) {
	var b strings.Builder
	runes := []rune(s)
	i := 0
	for i < len(runes) {
		c := runes[i]
		switch {
		case c == '\'':
			b.WriteRune(c)
			i++
			for i < len(runes) {
				b.WriteRune(runes[i])
				if runes[i] == '\'' {
					if i+1 < len(runes) && runes[i+1] == '\'' {
						b.WriteRune(runes[i+1])
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case c == '"':
			b.WriteRune(c)
			i++
			for i < len(runes) {
				b.WriteRune(runes[i])
				if runes[i] == '"' {
					i++
					break
				}
				i++
			}
		case c == '-' && i+1 < len(runes) && runes[i+1] == '-':
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(runes) && runes[i+1] == '*':
			i += 2
			closed := false
			for i+1 < len(runes) {
				if runes[i] == '*' && runes[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", reject("unterminated block comment")
			}
			b.WriteRune(' ')
		default:
			b.WriteRune(c)
			i++
		}
	}
	return b.String(), nil
}

// --- CTE names and table references -------------------------------------

// collectCTENames finds names defined by WITH ... AS ( ... ). It records every
// `word AS (` occurrence once a WITH keyword has been seen, which is inclusive
// enough to never reject a legitimate CTE self-reference.
func collectCTENames(toks []token) map[string]bool {
	names := map[string]bool{}
	sawWith := false
	for i, t := range toks {
		if t.kind == tWord && strings.ToLower(t.text) == "with" {
			sawWith = true
			continue
		}
		if !sawWith || t.kind != tWord {
			continue
		}
		// pattern: word AS (
		next := nextSignificant(toks, i)
		if next < 0 || toks[next].kind != tWord || strings.ToLower(toks[next].text) != "as" {
			continue
		}
		after := nextSignificant(toks, next)
		if after >= 0 && toks[after].kind == tPunct && toks[after].text == "(" {
			names[strings.ToLower(t.text)] = true
		}
	}
	return names
}

// tableRefs collects the identifier that follows each FROM/JOIN keyword. A
// subquery (FROM ( ... )) is skipped — its inner FROM is scanned in turn.
func tableRefs(toks []token) ([]string, error) {
	var refs []string
	for i, t := range toks {
		if t.kind != tWord {
			continue
		}
		kw := strings.ToLower(t.text)
		if kw != "from" && kw != "join" {
			continue
		}
		j := nextSignificant(toks, i)
		if j < 0 {
			continue
		}
		if toks[j].kind == tPunct && toks[j].text == "(" {
			continue // derived table / subquery
		}
		ref, ok := readQualifiedName(toks, j)
		if !ok {
			continue
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// readQualifiedName reads an identifier possibly of the form a.b.c starting at
// index j, returning the dotted name and whether one was read.
func readQualifiedName(toks []token, j int) (string, bool) {
	part := func(t token) (string, bool) {
		switch t.kind {
		case tWord:
			return t.text, true
		case tQuoted:
			return strings.Trim(t.text, `"`), true
		default:
			return "", false
		}
	}
	first, ok := part(toks[j])
	if !ok {
		return "", false
	}
	name := first
	k := j
	for {
		dot := nextSignificant(toks, k)
		if dot < 0 || toks[dot].kind != tPunct || toks[dot].text != "." {
			break
		}
		idIdx := nextSignificant(toks, dot)
		if idIdx < 0 {
			break
		}
		seg, ok := part(toks[idIdx])
		if !ok {
			break
		}
		name += "." + seg
		k = idIdx
	}
	return name, true
}

func nextSignificant(toks []token, i int) int {
	if i+1 < len(toks) {
		return i + 1
	}
	return -1
}

// --- LIMIT enforcement ---------------------------------------------------

// ensureLimit appends a LIMIT when the statement has no top-level LIMIT. The
// connector independently caps rows at execution, so this is a belt-and-braces
// bound that also makes the final SQL self-descriptive.
func ensureLimit(sql string, toks []token, maxRows int) string {
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	for _, t := range toks {
		if t.kind == tWord && strings.ToLower(t.text) == "limit" {
			return sql
		}
	}
	trimmed := strings.TrimRight(strings.TrimSpace(sql), ";")
	return fmt.Sprintf("%s\nLIMIT %d", trimmed, maxRows)
}
