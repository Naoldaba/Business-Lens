// Package governance implements Phase 14 data-governance primitives
// (docs/implementation_plan.md Phase 14; spec §4): sensitive-data detection and
// masking. Classification is a deterministic heuristic over a column's name and
// logical type — no model call, no data leaves the Go plane — so it runs at
// discovery time for every source. Masking transforms a value before it crosses
// the tenant boundary (a sample row, answer evidence) when org policy enables it.
//
// These are defaults an admin can override per column (sensitivity_source =
// 'manual'); the heuristic only ever sets the initial, auto classification.
package governance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Sensitivity is a column's data-sensitivity class.
type Sensitivity string

const (
	SensNone       Sensitivity = "none"
	SensPII        Sensitivity = "pii"        // directly identifies a person
	SensSensitive  Sensitivity = "sensitive"  // financial / health / secret
	SensRestricted Sensitivity = "restricted" // highest — credentials, card data
)

// Masking is how a classified value is transformed before leaving the Go plane.
type Masking string

const (
	MaskNone   Masking = "none"
	MaskMask   Masking = "mask"   // partial reveal, e.g. jo****@x.com / ****1234
	MaskHash   Masking = "hash"   // stable one-way token
	MaskRedact Masking = "redact" // fully hidden
)

// Classification is the auto-detected sensitivity + default masking for a column.
type Classification struct {
	Sensitivity Sensitivity
	Masking     Masking
	Reason      string
}

var (
	reEmail = regexp.MustCompile(`(?i)\bemail|e_mail\b`)
	// Name-keyword → classification. Checked against a normalized column name.
	piiKeywords = []string{
		"email", "e_mail", "phone", "mobile", "cell", "fax",
		"first_name", "last_name", "full_name", "firstname", "lastname", "fullname",
		"address", "street", "city", "zip", "postal", "postcode",
		"dob", "birth", "birthdate", "date_of_birth", "gender", "nationality",
		"username", "user_name", "contact",
	}
	sensitiveKeywords = []string{
		"salary", "income", "revenue", "compensation", "wage", "payroll",
		"balance", "account_no", "account_number", "iban", "routing",
		"tax", "vat", "ein", "diagnosis", "medical", "health", "insurance",
	}
	restrictedKeywords = []string{
		"ssn", "social_security", "national_id", "passport", "license",
		"card", "card_number", "cardnumber", "cvv", "pan", "credit_card",
		"password", "passwd", "secret", "token", "api_key", "apikey", "private_key",
	}
)

// Classify returns the auto classification for a column by its name and logical
// data type. Order matters: the most severe match wins.
func Classify(name, dataType string) Classification {
	n := normalize(name)

	if matchesAny(n, restrictedKeywords) {
		return Classification{SensRestricted, MaskRedact, "name matches a restricted keyword"}
	}
	if matchesAny(n, sensitiveKeywords) {
		return Classification{SensSensitive, MaskMask, "name matches a sensitive keyword"}
	}
	if reEmail.MatchString(n) {
		return Classification{SensPII, MaskMask, "looks like an email column"}
	}
	if matchesAny(n, piiKeywords) {
		return Classification{SensPII, MaskMask, "name matches a personal-data keyword"}
	}
	return Classification{SensNone, MaskNone, ""}
}

// DefaultMasking is the sensible masking for a sensitivity class, used when an
// admin changes a column's sensitivity without naming a masking strategy.
func DefaultMasking(s Sensitivity) Masking {
	switch s {
	case SensRestricted:
		return MaskRedact
	case SensSensitive, SensPII:
		return MaskMask
	default:
		return MaskNone
	}
}

// Mask applies a masking strategy to a value's string form. A nil/empty value is
// returned unchanged (there is nothing to hide, and we never invent data).
func Mask(value string, m Masking) string {
	if m == MaskNone || value == "" {
		return value
	}
	switch m {
	case MaskRedact:
		return "••••••"
	case MaskHash:
		sum := sha256.Sum256([]byte(value))
		return "sha256:" + hex.EncodeToString(sum[:])[:12]
	case MaskMask:
		return partialMask(value)
	}
	return value
}

// partialMask reveals a little of the value so it is recognizable without
// exposing it: emails keep the first char and domain; other values keep the last
// few characters.
func partialMask(v string) string {
	if at := strings.IndexByte(v, '@'); at > 0 {
		local, domain := v[:at], v[at:]
		if len(local) <= 1 {
			return "•" + domain
		}
		return local[:1] + strings.Repeat("•", max(2, len(local)-1)) + domain
	}
	if len(v) <= 4 {
		return strings.Repeat("•", len(v))
	}
	return strings.Repeat("•", len(v)-4) + v[len(v)-4:]
}

func normalize(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, " ", "_")
	n = strings.ReplaceAll(n, "-", "_")
	return n
}

func matchesAny(normalized string, keywords []string) bool {
	for _, k := range keywords {
		if normalized == k || strings.Contains(normalized, k) {
			return true
		}
	}
	return false
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Label is a human-readable description of a sensitivity class.
func Label(s Sensitivity) string {
	switch s {
	case SensPII:
		return "Personal data (PII)"
	case SensSensitive:
		return "Sensitive"
	case SensRestricted:
		return "Restricted"
	default:
		return "Not sensitive"
	}
}

// String form helpers so callers can pass/receive plain strings.
func (s Sensitivity) String() string { return string(s) }
func (m Masking) String() string     { return string(m) }

// Describe returns a short sentence for audit/metadata.
func Describe(c Classification) string {
	if c.Sensitivity == SensNone {
		return ""
	}
	return fmt.Sprintf("%s (%s); default masking: %s", Label(c.Sensitivity), c.Reason, c.Masking)
}
