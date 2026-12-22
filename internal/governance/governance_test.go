package governance

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name     string
		col      string
		dataType string
		want     Sensitivity
	}{
		{"email", "email", "text", SensPII},
		{"customer email", "customer_email", "text", SensPII},
		{"first name", "first_name", "text", SensPII},
		{"phone", "phone_number", "text", SensPII},
		{"salary", "salary", "number", SensSensitive},
		{"account number", "account_number", "text", SensSensitive},
		{"ssn", "ssn", "text", SensRestricted},
		{"card number", "credit_card", "text", SensRestricted},
		{"password", "password_hash", "text", SensRestricted},
		{"plain id", "order_id", "integer", SensNone},
		{"amount", "total_amount", "number", SensNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Classify(c.col, c.dataType)
			if got.Sensitivity != c.want {
				t.Fatalf("Classify(%q) = %q, want %q", c.col, got.Sensitivity, c.want)
			}
			// A classified column must carry a non-'none' masking default.
			if c.want != SensNone && got.Masking == MaskNone {
				t.Fatalf("Classify(%q) left masking none for %q", c.col, c.want)
			}
		})
	}
}

func TestMask(t *testing.T) {
	if got := Mask("john@example.com", MaskMask); got == "john@example.com" || got == "" {
		t.Fatalf("email not masked: %q", got)
	}
	if got := Mask("4111111111111111", MaskMask); got[len(got)-4:] != "1111" {
		t.Fatalf("masked value should keep last 4: %q", got)
	}
	if got := Mask("secret", MaskRedact); got != "••••••" {
		t.Fatalf("redact = %q", got)
	}
	if got := Mask("secret", MaskHash); len(got) < 8 || got[:7] != "sha256:" {
		t.Fatalf("hash = %q", got)
	}
	if got := Mask("", MaskRedact); got != "" {
		t.Fatalf("empty value must stay empty, got %q", got)
	}
	if got := Mask("keep", MaskNone); got != "keep" {
		t.Fatalf("MaskNone changed value: %q", got)
	}
}
