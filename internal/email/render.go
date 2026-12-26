// Package email renders and sends Business Lens's account-lifecycle emails
// (invitation, password reset, email confirmation). Templates are branded,
// inline-CSS HTML with a plain-text alternative; the sender is SMTP in
// production and a logger in dev (docs/implementation_plan.md Phase 15).
//
// Rendering is pure (no I/O), so it is unit-testable without a mail server, and
// the transactional outbox (internal/store/email.go) stores only the template
// name + payload — the drainer renders at send time.
package email

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"strings"
)

//go:embed templates/*.html
var templateFS embed.FS

// Known template names (must match the DB CHECK in 00015_email_outbox.sql).
const (
	TemplateInvitation    = "invitation"
	TemplatePasswordReset = "password_reset"
	TemplateVerification  = "email_verification"
	TemplateReportReady   = "report_ready" // Phase 16: scheduled report delivery
	TemplateAlertFired    = "alert_fired"  // Phase 17: alert notifications
)

// meta holds the per-template copy that lives in Go rather than the HTML: the
// subject line, the inbox preheader, and the call-to-action button label.
type meta struct {
	subject   func(Payload) string
	preheader string
	button    string
}

var templateMeta = map[string]meta{
	TemplateInvitation: {
		subject:   func(p Payload) string { return "You're invited to " + orDefault(p.OrgName, "a workspace") + " on Business Lens" },
		preheader: "Accept your invitation and set up your account.",
		button:    "Accept invitation",
	},
	TemplatePasswordReset: {
		subject:   func(Payload) string { return "Reset your Business Lens password" },
		preheader: "Choose a new password for your account.",
		button:    "Reset password",
	},
	TemplateVerification: {
		subject:   func(Payload) string { return "Confirm your email for Business Lens" },
		preheader: "Confirm your email to finish setting up your account.",
		button:    "Confirm email",
	},
	TemplateReportReady: {
		subject:   func(p Payload) string { return orDefault(p.Title, "Your report is ready") },
		preheader: "A scheduled report has been generated.",
		button:    "View report",
	},
	TemplateAlertFired: {
		subject:   func(p Payload) string { return "Alert: " + orDefault(p.Title, "a KPI threshold was crossed") },
		preheader: "A KPI alert you subscribe to has breached its threshold.",
		button:    "View alert",
	},
}

const footerNote = "This is an automated message from Business Lens. If you weren't expecting it, you can ignore it safely."

// Payload is the typed view of an outbox row's JSON payload. Every field is
// optional; templates guard on emptiness.
type Payload struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	OrgName     string `json:"org_name"`
	Role        string `json:"role"`
	Link        string `json:"link"`
	ExpiresText string `json:"expires_text"`
	// Title/Body are used by the report_ready and alert_fired templates (Phases
	// 16 & 17): Title is the heading/subject, Body is the notification detail.
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

// Rendered is a ready-to-send email.
type Rendered struct {
	Subject string
	HTML    string
	Text    string
}

// templates is parsed once at package init: one *template.Template per email
// type (layout + that type's content), so the colliding "content" blocks never
// share a set.
var templates = func() map[string]*template.Template {
	layout, err := templateFS.ReadFile("templates/layout.html")
	if err != nil {
		panic(fmt.Sprintf("email: read layout: %v", err))
	}
	out := map[string]*template.Template{}
	for name := range templateMeta {
		content, err := templateFS.ReadFile("templates/" + name + ".html")
		if err != nil {
			panic(fmt.Sprintf("email: read template %s: %v", name, err))
		}
		t := template.Must(template.New(name).Parse(string(layout)))
		template.Must(t.Parse(string(content)))
		out[name] = t
	}
	return out
}()

// templateData is what the HTML templates see. It merges the payload with the
// per-template copy.
type templateData struct {
	Payload
	Subject     string
	Preheader   string
	ButtonLabel string
	FooterNote  string
}

// Render builds the subject, HTML body, and plain-text alternative for one
// email. It errors on an unknown template name.
func Render(name string, p Payload) (Rendered, error) {
	m, ok := templateMeta[name]
	if !ok {
		return Rendered{}, fmt.Errorf("email: unknown template %q", name)
	}
	subject := m.subject(p)
	data := templateData{
		Payload:     p,
		Subject:     subject,
		Preheader:   m.preheader,
		ButtonLabel: m.button,
		FooterNote:  footerNote,
	}
	var buf bytes.Buffer
	if err := templates[name].ExecuteTemplate(&buf, "layout", data); err != nil {
		return Rendered{}, fmt.Errorf("email: render %s: %w", name, err)
	}
	return Rendered{Subject: subject, HTML: buf.String(), Text: plainText(m, p)}, nil
}

// Subject returns the subject line for a template without rendering the body —
// used by the transactional enqueue to populate the outbox row. Unknown names
// yield a safe generic subject rather than an error.
func Subject(name string, p Payload) string {
	if m, ok := templateMeta[name]; ok {
		return m.subject(p)
	}
	return "A message from Business Lens"
}

// plainText is the text/plain alternative — the same information without markup,
// for clients that prefer or require it.
func plainText(m meta, p Payload) string {
	var b strings.Builder
	b.WriteString(m.subject(p))
	b.WriteString("\n\n")
	if p.Name != "" {
		fmt.Fprintf(&b, "Hi %s,\n\n", p.Name)
	}
	if p.Body != "" {
		fmt.Fprintf(&b, "%s\n\n", p.Body)
	}
	fmt.Fprintf(&b, "%s\n\n%s\n", m.button, p.Link)
	if p.ExpiresText != "" {
		fmt.Fprintf(&b, "\n%s\n", p.ExpiresText)
	}
	b.WriteString("\n")
	b.WriteString(footerNote)
	b.WriteString("\n\nBusiness Lens — governed business intelligence.\n")
	return b.String()
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
