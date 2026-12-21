package main

import (
	"bytes"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"maps"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	texttemplate "text/template"
)

// FieldType is the kind of value a template's field takes.
type FieldType int

// The kinds of field.
const (
	Text FieldType = iota
	URL
	Minutes
	List
)

// Template is a mail: its subject, and every field it reads, all required. Nothing else reaches the template.
type Template struct {
	Subject string
	Fields  map[string]FieldType
}

// Templates are the mails the service sends, by name (an .html and a .txt file in templates/). Only these can be sent:
// the name is never used as a path otherwise.
var Templates = map[string]Template{
	"welcome":                {Subject: "Welcome to GraphQL Blog", Fields: map[string]FieldType{"name": Text}},
	"password-changed":       {Subject: "Your password was changed", Fields: map[string]FieldType{"name": Text}},
	"password-reset":         {Subject: "Reset your password", Fields: map[string]FieldType{"name": Text, "resetUrl": URL, "expiresInMinutes": Minutes}},
	"email-changed":          {Subject: "Your email address was changed", Fields: map[string]FieldType{"name": Text}},
	"email-changed-previous": {Subject: "Your email address was changed", Fields: map[string]FieldType{"name": Text}},
	"profile-updated":        {Subject: "Your profile was updated", Fields: map[string]FieldType{"name": Text, "changes": List}},
	"new-comment":            {Subject: "New comment on your post", Fields: map[string]FieldType{"postAuthor": Text, "commentAuthor": Text, "comment": Text, "post": Text}},
}

//go:embed templates/*.html templates/*.txt
var templateFiles embed.FS

// Rendered is a mail, ready to send: HTML, and the same text without markup for mail clients that show no HTML (and
// for spam filters, which distrust HTML-only mail).
type Rendered struct {
	Subject string
	HTML    string
	Text    string
}

// Renderer renders the templates: the HTML in the layout, with every value escaped (html/template), so that names and
// comments typed by users cannot inject markup, and a plain text alternative.
type Renderer struct {
	html map[string]*htmltemplate.Template
	text map[string]*texttemplate.Template
}

func join(values []any, separator string) string {
	texts := make([]string, len(values))
	for i, value := range values {
		texts[i] = fmt.Sprint(value)
	}

	return strings.Join(texts, separator)
}

// line is a value on one line of plain text: a line break in a name or a title would otherwise start a paragraph of its
// own, which would read as the mail's own words.
func line(value any) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(fmt.Sprint(value))), " ")
}

// quote is text quoted on every line, as mail clients quote, so that no line of it reads as the mail's own words.
func quote(value any) string {
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(fmt.Sprint(value)), "\n")
	for i, text := range lines {
		lines[i] = strings.TrimRight("> "+text, " ")
	}

	return strings.Join(lines, "\n")
}

// NewRenderer parses every template once.
func NewRenderer() (*Renderer, error) {
	functions := map[string]any{"join": join, "line": line, "quote": quote}

	renderer := &Renderer{
		html: make(map[string]*htmltemplate.Template, len(Templates)),
		text: make(map[string]*texttemplate.Template, len(Templates)),
	}

	for name := range Templates {
		html, err := htmltemplate.New(name).Funcs(functions).ParseFS(templateFiles, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}

		text, err := texttemplate.New(name+".txt").Funcs(functions).ParseFS(templateFiles, "templates/"+name+".txt")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}

		renderer.html[name] = html
		renderer.text[name] = text
	}

	return renderer, nil
}

// Render renders a template with its context, and sets its subject.
func (r *Renderer) Render(name string, context map[string]any) (Rendered, error) {
	subject := Templates[name].Subject
	context["subject"] = subject

	var html, text bytes.Buffer

	if err := r.html[name].ExecuteTemplate(&html, "layout", context); err != nil {
		return Rendered{}, err
	}

	if err := r.text[name].Execute(&text, context); err != nil {
		return Rendered{}, err
	}

	return Rendered{Subject: subject, HTML: html.String(), Text: text.String()}, nil
}

func isText(value any) bool {
	text, ok := value.(string)

	return ok && strings.TrimSpace(text) != ""
}

var validators = map[FieldType]func(any) bool{
	Text: isText,
	URL: func(value any) bool {
		if !isText(value) {
			return false
		}

		// Only links to web pages: a javascript: or data: URL in an email is an attack
		parsed, err := url.Parse(value.(string))

		return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != ""
	},
	Minutes: func(value any) bool {
		number, ok := value.(float64)

		return ok && number > 0 && number == math.Trunc(number)
	},
	List: func(value any) bool {
		list, ok := value.([]any)
		if !ok || len(list) == 0 {
			return false
		}

		for _, item := range list {
			if !isText(item) {
				return false
			}
		}

		return true
	},
}

// Context is the context of a template: its fields, taken from the data, or the name of the first one missing or
// invalid. Fields the template does not declare are dropped.
func Context(definition Template, data map[string]any) (map[string]any, string) {
	context := make(map[string]any, len(definition.Fields)+1)

	for _, field := range slices.Sorted(maps.Keys(definition.Fields)) {
		value := data[field]
		if !validators[definition.Fields[field]](value) {
			return nil, field
		}

		context[field] = value
	}

	return context, ""
}

var singleAddress = regexp.MustCompile(`^[^\s@,;:<>()\[\]\\"]+@[^\s@,;:<>()\[\]\\"]+\.[^\s@,;:<>()\[\]\\"]+$`)

// IsSingleAddress is whether a recipient is one plain address. A list (commas, semicolons), a display name or a line
// break would let the caller send the mail to more people, or add headers.
func IsSingleAddress(to string) bool {
	return len(to) <= 254 && singleAddress.MatchString(to)
}
