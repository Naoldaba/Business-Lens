package connectors

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ColumnProfile is a light statistical profile of a column computed from a
// bounded sample of rows. It is explicitly sample-based so the catalog can label
// it as such and never present a profiled number as an exact fact (spec §10,
// "never invent data").
type ColumnProfile struct {
	SampledRows   int      `json:"sampled_rows"`
	NullCount     int64    `json:"null_count"`
	DistinctCount int64    `json:"distinct_count"`
	SampleValues  []string `json:"sample_values"`
	QualityFlags  []string `json:"quality_flags"`
}

// Column-level quality flags.
const (
	FlagAllNull  = "all_null"
	FlagHighNull = "high_null"  // >50% of sampled values are null
	FlagConstant = "constant"   // a single distinct non-null value
	FlagUnique   = "unique_key" // every sampled value distinct (candidate key)
)

const maxSampleValues = 5

// ProfileSample profiles every column of a sampled result set. maxValues of
// each column's distinct values are retained as examples.
func ProfileSample(res QueryResult) map[string]ColumnProfile {
	profiles := make(map[string]ColumnProfile, len(res.Columns))
	n := len(res.Rows)

	for colIdx, colName := range res.Columns {
		var nulls int64
		seen := make(map[string]struct{})
		var examples []string

		for _, row := range res.Rows {
			if colIdx >= len(row) {
				continue
			}
			v := row[colIdx]
			if v == nil {
				nulls++
				continue
			}
			s := stringify(v)
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				if len(examples) < maxSampleValues {
					examples = append(examples, s)
				}
			}
		}

		p := ColumnProfile{
			SampledRows:   n,
			NullCount:     nulls,
			DistinctCount: int64(len(seen)),
			SampleValues:  examples,
			QualityFlags:  []string{},
		}
		nonNull := int64(n) - nulls
		switch {
		case n > 0 && nulls == int64(n):
			p.QualityFlags = append(p.QualityFlags, FlagAllNull)
		case n > 0 && float64(nulls)/float64(n) > 0.5:
			p.QualityFlags = append(p.QualityFlags, FlagHighNull)
		}
		if len(seen) == 1 && nonNull > 0 {
			p.QualityFlags = append(p.QualityFlags, FlagConstant)
		}
		if nonNull > 1 && int64(len(seen)) == nonNull {
			p.QualityFlags = append(p.QualityFlags, FlagUnique)
		}
		profiles[colName] = p
	}
	return profiles
}

// stringify renders a sampled value as a short, display-safe string.
func stringify(v any) string {
	switch t := v.(type) {
	case string:
		return truncate(t, 120)
	case []byte:
		return truncate(string(t), 120)
	case fmt.Stringer:
		return truncate(t.String(), 120)
	default:
		// Driver types such as pgtype.Numeric/Date marshal to a JSON scalar
		// (a number, or a quoted date); %v would print their internal struct
		// (e.g. "{5100 -2 false finite true}"). Prefer the JSON form.
		if m, ok := v.(json.Marshaler); ok {
			if b, err := m.MarshalJSON(); err == nil {
				return truncate(strings.Trim(string(b), `"`), 120)
			}
		}
		return truncate(fmt.Sprintf("%v", v), 120)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
