package email

import "testing"

func TestRenderAllTemplates(t *testing.T) {
	p := Payload{
		Name: "Ada", Email: "ada@acme.test", OrgName: "Acme",
		Role: "analyst", Link: "https://app.test/x?token=abc123",
		ExpiresText: "This link expires in 1 hour.",
	}
	for _, name := range []string{TemplateInvitation, TemplatePasswordReset, TemplateVerification} {
		r, err := Render(name, p)
		if err != nil {
			t.Fatalf("Render(%s): %v", name, err)
		}
		if r.Subject == "" {
			t.Errorf("%s: empty subject", name)
		}
		if !contains(r.HTML, p.Link) {
			t.Errorf("%s: HTML missing link", name)
		}
		if !contains(r.Text, p.Link) {
			t.Errorf("%s: text missing link", name)
		}
		if !contains(r.HTML, "<!DOCTYPE html>") {
			t.Errorf("%s: HTML missing doctype (layout not applied)", name)
		}
	}
}

func TestRenderEscapesData(t *testing.T) {
	// A hostile org name must not inject markup.
	r, err := Render(TemplateInvitation, Payload{OrgName: "<script>evil</script>", Role: "viewer", Link: "https://app.test/x"})
	if err != nil {
		t.Fatal(err)
	}
	if contains(r.HTML, "<script>evil</script>") {
		t.Errorf("org name not escaped in HTML")
	}
}

func TestRenderUnknownTemplate(t *testing.T) {
	if _, err := Render("nope", Payload{}); err == nil {
		t.Fatal("expected error for unknown template")
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || indexOf(haystack, needle) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
