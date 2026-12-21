package connectors

import "strings"

// Logical types used across every connector so the catalog, semantic layer, and
// NL→SQL reason about a single, source-independent vocabulary.
const (
	TypeText      = "text"
	TypeInteger   = "integer"
	TypeNumber    = "number" // non-integer numeric / decimal / float
	TypeBoolean   = "boolean"
	TypeDate      = "date"
	TypeTimestamp = "timestamp"
	TypeJSON      = "json"
	TypeUUID      = "uuid"
	TypeUnknown   = "unknown"
)

// NormalizePostgresType maps a PostgreSQL data type (information_schema.data_type
// or a pg_catalog type name) to a logical type.
func NormalizePostgresType(pgType string) string {
	t := strings.ToLower(strings.TrimSpace(pgType))
	// Strip array/precision decoration, e.g. "numeric(10,2)" or "character varying".
	if i := strings.IndexByte(t, '('); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	t = strings.TrimSuffix(t, "[]")

	switch t {
	case "boolean", "bool":
		return TypeBoolean
	case "smallint", "integer", "int", "int2", "int4", "int8", "bigint", "serial", "bigserial":
		return TypeInteger
	case "numeric", "decimal", "real", "double precision", "float", "float4", "float8", "money":
		return TypeNumber
	case "date":
		return TypeDate
	case "timestamp", "timestamp without time zone", "timestamp with time zone",
		"timestamptz", "time", "time without time zone", "time with time zone":
		return TypeTimestamp
	case "json", "jsonb":
		return TypeJSON
	case "uuid":
		return TypeUUID
	case "text", "character varying", "varchar", "character", "char", "bpchar", "name", "citext":
		return TypeText
	default:
		return TypeText
	}
}
